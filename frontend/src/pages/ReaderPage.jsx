import { useCallback, useEffect, useLayoutEffect, useMemo, useReducer, useRef, useState } from 'react'
import { useNavigate, useParams, useSearchParams } from 'react-router-dom'
import {
  getLibraryBook,
  getLibraryManifest,
  getLibraryChapter,
  getLibraryProgress,
  saveLibraryProgress,
  listLibraryAnnotations,
  createLibraryAnnotation,
  deleteLibraryAnnotation,
  createNote,
  createCanvas,
  updateCanvas,
  sendMessage,
} from '../api.js'
import MarkdownEngine from '../markdown/MarkdownEngine.jsx'
import { PixelIcon, PixelMazeMark } from '../components/PixelIcon.jsx'
import { useFeedback } from '../components/PixelFeedback.jsx'
import {
  READER_ACTIONS,
  initialReaderState,
  readerReducer,
  buildCalibreUri,
  makeAnchorFromOffset,
  extractAnchorOffset,
  resolveAnchorChapter,
  resolveTocChapterId,
  resolveContentLink,
  computeOverallPercent,
} from './library/readerReducer.js'
import { FONT_OPTIONS, THEME_OPTIONS, READER_FONT_STACKS } from './library/libraryUtils.js'

const SETTINGS_KEY = 'ariadne_reader_settings_v1'
const PAGE_GAP = 36
const DEFAULT_SETTINGS = { font: 'sans', theme: 'paper', fontSize: 17, lineHeight: 1.8 }
const COLORS = [
  { value: 'yellow', label: '黄' },
  { value: 'green', label: '绿' },
  { value: 'blue', label: '蓝' },
  { value: 'pink', label: '粉' },
  { value: 'purple', label: '紫' },
]

function loadSettings() {
  try {
    const raw = JSON.parse(localStorage.getItem(SETTINGS_KEY) || 'null')
    if (raw && typeof raw === 'object') {
      return {
        font: ['sans', 'serif', 'pixel'].includes(raw.font) ? raw.font : DEFAULT_SETTINGS.font,
        theme: ['paper', 'sepia', 'night'].includes(raw.theme) ? raw.theme : DEFAULT_SETTINGS.theme,
        fontSize: Math.min(24, Math.max(14, Number(raw.fontSize) || DEFAULT_SETTINGS.fontSize)),
        lineHeight: Math.min(2.4, Math.max(1.4, Number(raw.lineHeight) || DEFAULT_SETTINGS.lineHeight)),
      }
    }
  } catch {
    // ignore
  }
  return DEFAULT_SETTINGS
}

function applyHighlightMarks(root, annotations) {
  if (!root || !annotations || !annotations.length) return
  const list = [...annotations]
    .filter(a => a && String(a.text_excerpt || '').trim())
    .sort((a, b) => String(b.text_excerpt).length - String(a.text_excerpt).length)
  for (const ann of list) {
    const excerpt = String(ann.text_excerpt || '').trim()
    if (!excerpt) continue
    const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT, {
      acceptNode(node) {
        if (node.parentElement && node.parentElement.closest('mark.reader-hl')) return NodeFilter.FILTER_REJECT
        return NodeFilter.FILTER_ACCEPT
      },
    })
    let node = walker.nextNode()
    while (node) {
      const text = node.nodeValue || ''
      const idx = text.indexOf(excerpt)
      if (idx >= 0) {
        const before = text.slice(0, idx)
        const after = text.slice(idx + excerpt.length)
        const mark = document.createElement('mark')
        mark.className = `reader-hl reader-hl-${ann.color || 'yellow'}`
        mark.dataset.annotationId = String(ann.id)
        if (ann.note) mark.title = String(ann.note)
        mark.textContent = text.slice(idx, idx + excerpt.length)
        const parent = node.parentNode
        if (parent) {
          if (before) parent.insertBefore(document.createTextNode(before), node)
          parent.insertBefore(mark, node)
          if (after) parent.insertBefore(document.createTextNode(after), node)
          parent.removeChild(node)
        }
        break
      }
      node = walker.nextNode()
    }
  }
}

function TocTree({ nodes, chapters, currentId, onSelect }) {
  if (!Array.isArray(nodes) || nodes.length === 0) return null
  return (
    <ul className="reader-toc-list">
      {nodes.map((node, idx) => {
        const chapterId = resolveTocChapterId(node.href, chapters)
        const children = node.children || []
        return (
          <li key={`${node.id || node.title || 'toc'}-${idx}`} className="reader-toc-node">
            <button
              type="button"
              className={`reader-toc-item${chapterId && String(chapterId) === String(currentId) ? ' active' : ''}`}
              disabled={!chapterId}
              onClick={() => chapterId && onSelect(chapterId)}
              title={node.title || '未命名章节'}
            >
              {node.title || '未命名章节'}
            </button>
            {children.length > 0 && (
              <TocTree nodes={children} chapters={chapters} currentId={currentId} onSelect={onSelect} />
            )}
          </li>
        )
      })}
    </ul>
  )
}

function SelectionMenu({ selection, note, color, onNoteChange, onColorChange, onHighlight, onAskAI, onSaveNote, onSendCanvas, onClose, saving }) {
  const left = Math.min((typeof window !== 'undefined' ? window.innerWidth : 1024) - 24, Math.max(24, selection.x || 120))
  const top = Math.max(70, (selection.y || 120) - 8)
  return (
    <div className="reader-selection-menu" style={{ left, top }} role="menu" aria-label="划词操作">
      <div className="reader-selection-quote" title={selection.text}>
        “{selection.text.length > 48 ? `${selection.text.slice(0, 48)}…` : selection.text}”
      </div>
      <div className="reader-selection-colors" role="group" aria-label="高亮颜色">
        {COLORS.map(c => (
          <button
            key={c.value}
            type="button"
            className={`reader-color-dot reader-color-${c.value}${color === c.value ? ' active' : ''}`}
            onClick={() => onColorChange(c.value)}
            aria-label={`${c.label}色高亮`}
            title={`${c.label}色`}
          />
        ))}
        <input
          className="reader-selection-note"
          value={note}
          onChange={e => onNoteChange(e.target.value)}
          placeholder="批注（可选）"
          aria-label="批注内容"
        />
      </div>
      <div className="reader-selection-actions">
        <button type="button" className="pixel-btn small primary" onClick={onHighlight} disabled={saving}>
          {saving ? '保存中…' : '高亮/批注'}
        </button>
        <button type="button" className="pixel-btn small" onClick={onAskAI}>
          <PixelIcon name="spark" size={11} /> 问 AI
        </button>
        <button type="button" className="pixel-btn small" onClick={onSaveNote}>存为笔记</button>
        <button type="button" className="pixel-btn small" onClick={onSendCanvas}>发送卡片</button>
        <button type="button" className="pixel-btn small" onClick={onClose} aria-label="关闭划词菜单">✕</button>
      </div>
    </div>
  )
}

export default function ReaderPage() {
  const navigate = useNavigate()
  const params = useParams()
  const [, setSearchParams] = useSearchParams()
  const { showToast } = useFeedback()
  const bookId = Number(params.bookId)

  const [state, dispatch] = useReducer(readerReducer, initialReaderState)
  const stateRef = useRef(state)
  useEffect(() => { stateRef.current = state }, [state])

  const [settings, setSettings] = useState(loadSettings)
  useEffect(() => {
    try { localStorage.setItem(SETTINGS_KEY, JSON.stringify(settings)) } catch { /* ignore */ }
  }, [settings])

  const [tocOpen, setTocOpen] = useState(true)
  const [sidebarTab, setSidebarTab] = useState('toc')
  const [pageIndex, setPageIndex] = useState(0)
  const [pageCount, setPageCount] = useState(1)
  const [pageWidth, setPageWidth] = useState(0)
  const [selNote, setSelNote] = useState('')
  const [selColor, setSelColor] = useState('yellow')
  const [savingAnnotation, setSavingAnnotation] = useState(false)
  const [aiInput, setAiInput] = useState('')
  const [aiSending, setAiSending] = useState(false)

  const contentRef = useRef(null)
  const pageViewportRef = useRef(null)
  const scrollViewportRef = useRef(null)
  const pageInfoRef = useRef({ pageIndex: 0, pageCount: 1 })
  const scrollWithinRef = useRef(0)
  const pendingOffsetRef = useRef(0)
  const pendingAnchorRef = useRef('')
  const progressRef = useRef({ timer: null, lastAt: 0, pending: null, lastKey: '' })
  const aiAbortRef = useRef(null)
  const aiConvIdRef = useRef(null)
  const aiMessagesEndRef = useRef(null)

  useEffect(() => {
    pageInfoRef.current = { pageIndex, pageCount }
  }, [pageIndex, pageCount])

  const chapters = state.chapters || []
  const chapterIndex = useMemo(
    () => chapters.findIndex(c => String(c.id) === String(state.chapterId)),
    [chapters, state.chapterId],
  )
  const chapterAnnotations = useMemo(() => {
    if (!state.chapter) return []
    const cfiBase = state.chapter.cfi_base || ''
    return (state.annotations || []).filter(a => {
      if (a.format && state.format && String(a.format).toUpperCase() !== String(state.format).toUpperCase()) return false
      return (a.chapter_id && String(a.chapter_id) === String(state.chapterId))
        || (cfiBase && String(a.cfi || '').startsWith(cfiBase))
    })
  }, [state.annotations, state.chapter, state.chapterId, state.format])
  const chapterAnnotationsKey = useMemo(
    () => chapterAnnotations.map(a => `${a.id}:${a.color}:${a.text_excerpt}:${a.note}`).join('|'),
    [chapterAnnotations],
  )

  const prevChapterId = useMemo(() => {
    if (state.chapter && state.chapter.prev_chapter_id) return String(state.chapter.prev_chapter_id)
    return chapterIndex > 0 ? String(chapters[chapterIndex - 1].id) : ''
  }, [state.chapter, chapterIndex, chapters])
  const nextChapterId = useMemo(() => {
    if (state.chapter && state.chapter.next_chapter_id) return String(state.chapter.next_chapter_id)
    return chapterIndex >= 0 && chapterIndex + 1 < chapters.length ? String(chapters[chapterIndex + 1].id) : ''
  }, [state.chapter, chapterIndex, chapters])

  // ---------- 进度上报（≥1s 节流 / 翻页、切章立即） ----------

  const buildProgressPayload = useCallback((overrides = {}) => {
    const st = stateRef.current
    const ch = overrides.chapter || st.chapter
    if (!ch) return null
    const chaptersOpt = st.chapters || []
    const cid = String(overrides.chapterId || ch.chapter_id || st.chapterId || '')
    const idx = chaptersOpt.findIndex(c => String(c.id) === cid)
    const mode = overrides.mode || st.mode
    const pIndex = overrides.pageIndex != null ? overrides.pageIndex : pageInfoRef.current.pageIndex
    const pCount = overrides.pageCount != null ? overrides.pageCount : pageInfoRef.current.pageCount
    let within = 0
    if (mode === 'paged' && pCount > 1) within = Math.min(1, (pIndex + 1) / pCount)
    else if (mode === 'scroll') within = overrides.scrollWithin != null ? overrides.scrollWithin : scrollWithinRef.current
    const percent = computeOverallPercent(chaptersOpt.length, idx >= 0 ? idx : 0, within)
    const textLen = (ch.text || '').length
    const ratio = mode === 'paged' && pCount > 1 ? pIndex / pCount : within
    const offset = Math.floor(textLen * Math.min(1, Math.max(0, ratio)))
    const cfi = makeAnchorFromOffset(st.format, cid, ch.cfi_base, offset)
    return {
      format: st.format || '',
      cfi,
      percent,
      chapter_id: cid,
      chapter_title: ch.title || '',
    }
  }, [])

  const scheduleProgress = useCallback((force = false, overrides = {}) => {
    if (!Number.isFinite(bookId) || bookId <= 0) return
    const payload = buildProgressPayload(overrides)
    if (!payload) return
    const key = `${payload.chapter_id}|${payload.cfi}|${payload.percent.toFixed(3)}`
    const now = Date.now()
    const pr = progressRef.current
    const send = (p, k) => {
      pr.lastAt = Date.now()
      pr.lastKey = k
      pr.pending = null
      saveLibraryProgress(bookId, p).catch(() => {})
    }
    if (force || now - pr.lastAt >= 1000) {
      if (pr.timer) { clearTimeout(pr.timer); pr.timer = null }
      send(payload, key)
      return
    }
    if (key === pr.lastKey) return
    pr.pending = { payload, key }
    if (!pr.timer) {
      const delay = Math.max(120, 1000 - (now - pr.lastAt))
      pr.timer = setTimeout(() => {
        pr.timer = null
        const pending = pr.pending
        if (!pending) return
        progressRef.current.lastAt = Date.now()
        progressRef.current.lastKey = pending.key
        progressRef.current.pending = null
        saveLibraryProgress(bookId, pending.payload).catch(() => {})
      }, delay)
    }
  }, [bookId, buildProgressPayload])

  useEffect(() => () => {
    if (progressRef.current.timer) clearTimeout(progressRef.current.timer)
  }, [])

  // ---------- 加载书籍 / manifest / 章节 ----------

  useEffect(() => {
    let cancelled = false
    if (!Number.isFinite(bookId) || bookId <= 0) {
      dispatch({ type: READER_ACTIONS.LOAD_ERROR, error: '无效的书籍 ID' })
      return
    }
    dispatch({ type: READER_ACTIONS.LOAD_START })
    async function load() {
      try {
        const [bookRes, manifestRes] = await Promise.all([
          getLibraryBook(bookId),
          getLibraryManifest(bookId),
        ])
        if (cancelled) return
        const book = bookRes.book || null
        const manifest = manifestRes || {}
        const format = manifest.format || (book && book.formats && book.formats[0]) || ''
        const chapterList = manifest.chapters || []
        const [annotationsRes, progress] = await Promise.all([
          listLibraryAnnotations(bookId, format).catch(() => ({ items: [] })),
          getLibraryProgress(bookId, format).catch(() => null),
        ])
        if (cancelled) return
        const paramsNow = new URLSearchParams(window.location.search)
        const anchor = paramsNow.get('anchor') || ''
        const urlChapter = paramsNow.get('chapter') || ''
        let targetChapterId = ''
        if (anchor) {
          targetChapterId = resolveAnchorChapter(anchor, chapterList)
          pendingOffsetRef.current = extractAnchorOffset(anchor)
        }
        if (!targetChapterId && urlChapter) targetChapterId = urlChapter
        if (!targetChapterId && progress && progress.chapter_id) targetChapterId = progress.chapter_id
        if (!targetChapterId && chapterList.length) targetChapterId = String(chapterList[0].id)
        if (!targetChapterId) throw new Error('该书没有可读章节')
        const chapterDoc = await getLibraryChapter(bookId, targetChapterId, format)
        if (cancelled) return
        dispatch({
          type: READER_ACTIONS.LOAD_READY,
          book,
          manifest,
          chapters: chapterList,
          format,
          chapter: chapterDoc,
          chapterId: targetChapterId,
          annotations: annotationsRes.items || [],
          progress,
        })
        const idx = chapterList.findIndex(c => String(c.id) === String(targetChapterId))
        const sameChapterProgress = progress && String(progress.chapter_id) === String(targetChapterId)
        const pct = sameChapterProgress
          ? Number(progress.percent || 0)
          : computeOverallPercent(chapterList.length, idx >= 0 ? idx : 0, 0)
        dispatch({ type: READER_ACTIONS.SET_CFI, cfi: chapterDoc.cfi_base || '', percent: pct })
        if (anchor || urlChapter) {
          setSearchParams(prev => {
            const next = new URLSearchParams(prev)
            next.delete('anchor')
            next.delete('chapter')
            return next
          }, { replace: true })
        }
      } catch (err) {
        if (!cancelled) dispatch({ type: READER_ACTIONS.LOAD_ERROR, error: err.message || '加载失败' })
      }
    }
    load()
    return () => { cancelled = true }
  }, [bookId, setSearchParams])

  const loadChapter = useCallback(async (chapterId) => {
    if (!chapterId) return
    const currentFormat = stateRef.current.format
    dispatch({ type: READER_ACTIONS.CHAPTER_START, chapterId })
    setPageIndex(0)
    setPageCount(1)
    pageInfoRef.current = { pageIndex: 0, pageCount: 1 }
    scrollWithinRef.current = 0
    try {
      const doc = await getLibraryChapter(bookId, chapterId, currentFormat)
      dispatch({ type: READER_ACTIONS.CHAPTER_SUCCESS, chapter: doc })
      const list = stateRef.current.chapters || []
      const idx = list.findIndex(c => String(c.id) === String(chapterId))
      const pct = computeOverallPercent(list.length, idx >= 0 ? idx : 0, 0)
      dispatch({ type: READER_ACTIONS.SET_CFI, cfi: doc.cfi_base || '', percent: pct })
      scheduleProgress(true, { chapter: doc, chapterId, mode: stateRef.current.mode, pageIndex: 0, pageCount: 1 })
    } catch (err) {
      dispatch({ type: READER_ACTIONS.CHAPTER_ERROR, error: err.message || '章节加载失败' })
      showToast(`加载章节失败：${err.message}`, 'error')
    }
  }, [bookId, scheduleProgress, showToast])

  // ---------- 主题 / 字体设置 ----------

  function updateSettings(patch) {
    setSettings(prev => ({ ...prev, ...patch }))
  }
  function changeFontSize(delta) {
    setSettings(prev => ({ ...prev, fontSize: Math.min(24, Math.max(14, prev.fontSize + delta)) }))
  }
  function changeLineHeight(delta) {
    setSettings(prev => ({ ...prev, lineHeight: Math.min(2.4, Math.max(1.4, Math.round((prev.lineHeight + delta) * 10) / 10)) }))
  }

  // ---------- 内容渲染 / 高亮 / 分页测量 ----------

  useEffect(() => {
    if (state.status !== 'ready' || !state.chapter) return
    const el = contentRef.current
    if (!el) return
    el.innerHTML = state.chapter.content || ''
    applyHighlightMarks(el, chapterAnnotations)
    if (state.mode === 'paged') {
      const viewport = pageViewportRef.current
      const measured = pageWidth || (viewport ? Math.floor(viewport.clientWidth) : 0)
      if (measured && measured !== pageWidth) {
        setPageWidth(measured)
        return
      }
      const w = measured
      if (w > 0) {
        const totalWidth = Math.max(el.scrollWidth, el.offsetWidth, w)
        const pages = Math.max(1, Math.round((totalWidth + PAGE_GAP) / (w + PAGE_GAP)))
        setPageCount(pages)
        setPageIndex(prev => Math.min(prev, pages - 1))
        if (pendingOffsetRef.current > 0) {
          const len = Math.max(1, (state.chapter.text || '').length)
          const targetPage = Math.min(pages - 1, Math.floor((pendingOffsetRef.current / len) * pages))
          pendingOffsetRef.current = 0
          if (targetPage > 0) {
            pageInfoRef.current = { pageIndex: targetPage, pageCount: pages }
            setPageIndex(targetPage)
          }
        }
        if (pendingAnchorRef.current) {
          const anchor = pendingAnchorRef.current
          pendingAnchorRef.current = ''
          let target = null
          try { target = el.querySelector(`#${window.CSS && window.CSS.escape ? window.CSS.escape(anchor) : anchor}`) } catch { target = null }
          if (target) {
            const targetPage = Math.min(pages - 1, Math.max(0, Math.round((target.offsetLeft || 0) / (w + PAGE_GAP))))
            if (targetPage > 0) {
              pageInfoRef.current = { pageIndex: targetPage, pageCount: pages }
              setPageIndex(targetPage)
            }
          }
        }
      }
    } else {
      if (pendingOffsetRef.current > 0 && scrollViewportRef.current) {
        const elScroll = scrollViewportRef.current
        const len = Math.max(1, (state.chapter.text || '').length)
        const ratio = Math.min(1, pendingOffsetRef.current / len)
        const top = Math.max(0, (elScroll.scrollHeight - elScroll.clientHeight) * ratio)
        pendingOffsetRef.current = 0
        requestAnimationFrame(() => { elScroll.scrollTop = top })
      }
      if (pendingAnchorRef.current) {
        const anchor = pendingAnchorRef.current
        pendingAnchorRef.current = ''
        let target = null
        try { target = el.querySelector(`#${window.CSS && window.CSS.escape ? window.CSS.escape(anchor) : anchor}`) } catch { target = null }
        if (target) requestAnimationFrame(() => target.scrollIntoView({ block: 'start' }))
      }
    }
  }, [state.status, state.chapter, state.mode, pageWidth, state.format, settings.font, settings.fontSize, settings.lineHeight, chapterAnnotationsKey])

  useLayoutEffect(() => {
    if (state.status !== 'ready' || state.mode !== 'paged') return
    const viewport = pageViewportRef.current
    if (!viewport) return
    const measure = () => {
      const width = Math.floor(viewport.clientWidth)
      if (width > 0) setPageWidth(prev => (prev === width ? prev : width))
    }
    measure()
    if (typeof ResizeObserver === 'undefined') return
    const ro = new ResizeObserver(measure)
    ro.observe(viewport)
    return () => ro.disconnect()
  }, [state.status, state.mode, state.chapter, state.drawerOpen, tocOpen])

  // ---------- 翻页 / 滚动 ----------

  const goToPage = useCallback((nextPage) => {
    const clamped = Math.min(Math.max(0, nextPage), Math.max(0, pageInfoRef.current.pageCount - 1))
    if (clamped === pageInfoRef.current.pageIndex) return
    pageInfoRef.current = { ...pageInfoRef.current, pageIndex: clamped }
    setPageIndex(clamped)
    scheduleProgress(true, { pageIndex: clamped, pageCount: pageInfoRef.current.pageCount })
  }, [scheduleProgress])

  const flipPage = useCallback((delta) => {
    goToPage(pageInfoRef.current.pageIndex + delta)
  }, [goToPage])

  function handleScroll() {
    const el = scrollViewportRef.current
    if (!el) return
    const maxScroll = Math.max(1, el.scrollHeight - el.clientHeight)
    const ratio = Math.min(1, Math.max(0, el.scrollTop / maxScroll))
    scrollWithinRef.current = ratio
    scheduleProgress(false, { mode: 'scroll', scrollWithin: ratio })
  }

  useEffect(() => {
    function onKey(e) {
      const tag = (e.target && e.target.tagName || '').toLowerCase()
      const typing = tag === 'input' || tag === 'textarea' || tag === 'select' || e.target?.isContentEditable
      if (e.key === 'Escape') {
        if (stateRef.current.selection) dispatch({ type: READER_ACTIONS.SET_SELECTION, selection: null })
        return
      }
      if (typing || stateRef.current.status !== 'ready') return
      if (stateRef.current.mode === 'paged') {
        if (e.key === 'ArrowRight' || e.key === 'PageDown') {
          e.preventDefault()
          flipPage(1)
        } else if (e.key === 'ArrowLeft' || e.key === 'PageUp') {
          e.preventDefault()
          flipPage(-1)
        }
      }
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [flipPage])

  // ---------- 划词与批注 ----------

  function jumpToAnchorElement(anchor) {
    if (!anchor) return
    const root = contentRef.current
    if (!root) return
    let target = null
    try { target = root.querySelector(`#${window.CSS && window.CSS.escape ? window.CSS.escape(anchor) : anchor}`) } catch { target = null }
    if (!target) return
    if (stateRef.current.mode === 'scroll') {
      target.scrollIntoView({ block: 'start', behavior: 'smooth' })
      return
    }
    const w = pageWidth || pageInfoRef.current.pageWidth || 0
    if (w > 0) {
      const page = Math.min(
        Math.max(0, pageInfoRef.current.pageCount - 1),
        Math.max(0, Math.round((target.offsetLeft || 0) / (w + PAGE_GAP))),
      )
      goToPage(page)
    }
  }

  function handleContentClick(e) {
    const anchorEl = e.target && e.target.closest ? e.target.closest('a[href]') : null
    if (!anchorEl) return
    const href = anchorEl.getAttribute('href') || ''
    if (!href) return
    const link = resolveContentLink(href, stateRef.current.chapter?.href || '', stateRef.current.chapters || [])
    if (link.kind === 'external') {
      e.preventDefault()
      window.open(link.url, '_blank', 'noopener,noreferrer')
      return
    }
    e.preventDefault()
    if (link.kind === 'fragment') {
      jumpToAnchorElement(link.anchor)
      return
    }
    if (link.kind === 'chapter') {
      if (link.anchor) pendingAnchorRef.current = link.anchor
      if (String(link.chapterId) === String(stateRef.current.chapterId)) {
        jumpToAnchorElement(link.anchor)
        pendingAnchorRef.current = ''
      } else {
        loadChapter(link.chapterId)
      }
    }
  }

  function handleSelectionEnd() {
    const selection = window.getSelection()
    if (!selection || selection.isCollapsed) return
    const text = selection.toString().trim()
    if (!text || text.length > 4000) return
    const root = contentRef.current
    const anchorNode = selection.anchorNode
    const focusNode = selection.focusNode
    if (!root || !anchorNode || !focusNode) return
    if (!root.contains(anchorNode) || !root.contains(focusNode)) return
    const ch = stateRef.current.chapter
    if (!ch) return
    const range = selection.getRangeAt(0)
    const rect = range.getBoundingClientRect()
    const rawText = ch.text || ''
    const offset = Math.max(0, rawText.indexOf(text))
    const anchor = makeAnchorFromOffset(stateRef.current.format, ch.chapter_id, ch.cfi_base, offset)
    const citation = buildCalibreUri(bookId, anchor)
    const sel = {
      text,
      anchor,
      citation,
      chapterId: ch.chapter_id,
      chapterTitle: ch.title || '',
      x: rect.left + rect.width / 2,
      y: rect.top,
    }
    dispatch({ type: READER_ACTIONS.SET_SELECTION, selection: sel })
    setSelColor('yellow')
    setSelNote('')
  }

  function clearSelection() {
    dispatch({ type: READER_ACTIONS.SET_SELECTION, selection: null })
    if (window.getSelection) {
      const sel = window.getSelection()
      if (sel && sel.removeAllRanges) sel.removeAllRanges()
    }
  }

  async function saveAnnotation() {
    const sel = state.selection
    if (!sel || savingAnnotation) return
    setSavingAnnotation(true)
    try {
      const ann = await createLibraryAnnotation(bookId, {
        format: state.format,
        cfi: sel.anchor,
        text_excerpt: sel.text,
        note: selNote,
        color: selColor,
        chapter_id: sel.chapterId,
        chapter_title: sel.chapterTitle,
      })
      dispatch({ type: READER_ACTIONS.ADD_ANNOTATION, annotation: ann })
      clearSelection()
      showToast('已保存高亮批注')
    } catch (err) {
      showToast(`保存批注失败：${err.message}`, 'error')
    } finally {
      setSavingAnnotation(false)
    }
  }

  async function removeAnnotation(ann) {
    try {
      await deleteLibraryAnnotation(ann.id)
      dispatch({ type: READER_ACTIONS.REMOVE_ANNOTATION, id: ann.id })
      showToast('已删除批注')
    } catch (err) {
      showToast(`删除批注失败：${err.message}`, 'error')
    }
  }

  async function saveExcerptToNote() {
    const sel = state.selection
    if (!sel) return
    const bookTitle = state.book?.title || `书 #${bookId}`
    const title = `书摘 · ${bookTitle}${sel.chapterTitle ? ` · ${sel.chapterTitle}` : ''}`
    const content = `> ${sel.text.replace(/\n/g, '\n> ')}\n\n引用：${sel.citation}`
    try {
      await createNote({ title, content, tags: ['library', '书摘'], source_refs: [sel.citation] })
      showToast('已保存到个人笔记')
      clearSelection()
    } catch (err) {
      showToast(`保存笔记失败：${err.message}`, 'error')
    }
  }

  async function sendExcerptToCanvas() {
    const sel = state.selection
    if (!sel) return
    const bookTitle = state.book?.title || `书 #${bookId}`
    try {
      const canvas = await createCanvas(`读书卡片 · ${bookTitle}`)
      if (!canvas || !canvas.id) throw new Error('创建画布失败')
      const card = {
        id: `node_${Math.random().toString(36).slice(2, 10)}`,
        type: 'markdown',
        x: 200,
        y: 200,
        width: 350,
        height: 250,
        data: {
          title: `${bookTitle}${sel.chapterTitle ? ` · ${sel.chapterTitle}` : ''}`,
          content: `> ${sel.text.replace(/\n/g, '\n> ')}\n\n引用：${sel.citation}`,
        },
      }
      await updateCanvas(canvas.id, { ...canvas, nodes: [...(canvas.nodes || []), card] })
      showToast('已发送知识卡片到画布')
      clearSelection()
    } catch (err) {
      showToast(`发送卡片失败：${err.message}`, 'error')
    }
  }

  // ---------- AI 伴读抽屉 ----------

  function buildAiPrompt(question, selection, st) {
    const bookTitle = st.book?.title || `书 #${bookId}`
    const chapterTitle = st.chapter?.title || st.chapterId || ''
    let context
    if (selection && selection.text) {
      context = `我在阅读《${bookTitle}》${chapterTitle ? `（${chapterTitle}）` : ''}。\n\n选中的原文：\n> ${selection.text}\n\n引用位置：${selection.citation}\n\n`
    } else {
      const excerpt = String(st.chapter?.text || '').slice(0, 1200)
      const citation = buildCalibreUri(bookId, st.chapter?.cfi_base || makeAnchorFromOffset(st.format, st.chapterId, '', 0))
      context = `我在阅读《${bookTitle}》${chapterTitle ? `（${chapterTitle}）` : ''}。\n\n章节摘录：\n> ${excerpt}\n\n引用位置：${citation}\n\n`
    }
    return `${context}我的问题：${question}`
  }

  async function askAi(question, selectionOverride) {
    const q = String(question || '').trim()
    if (!q || aiSending) return
    const st = stateRef.current
    const selection = selectionOverride !== undefined ? selectionOverride : st.selection
    const prompt = buildAiPrompt(q, selection, st)
    const userMsg = { role: 'user', content: q, citation: selection?.citation || '' }
    const startMessages = [...(st.aiMessages || []), userMsg, { role: 'assistant', content: '' }]
    const assistantIndex = startMessages.length - 1
    dispatch({ type: READER_ACTIONS.SET_AI_MESSAGES, messages: startMessages })
    setAiInput('')
    setAiSending(true)
    const ctrl = new AbortController()
    aiAbortRef.current = ctrl
    let acc = ''
    try {
      const result = await sendMessage(prompt, aiConvIdRef.current, (token) => {
        acc += token
        const next = startMessages.map((m, i) => (i === assistantIndex ? { ...m, content: acc } : m))
        dispatch({ type: READER_ACTIONS.SET_AI_MESSAGES, messages: next })
      }, ctrl.signal)
      if (result.conversationId) aiConvIdRef.current = result.conversationId
      if (!acc && result.answer) {
        const next = startMessages.map((m, i) => (i === assistantIndex ? { ...m, content: result.answer } : m))
        dispatch({ type: READER_ACTIONS.SET_AI_MESSAGES, messages: next })
      }
    } catch (err) {
      if (err.name !== 'AbortError') {
        const next = startMessages.map((m, i) => (
          i === assistantIndex ? { ...m, content: `请求失败：${err.message}` } : m
        ))
        dispatch({ type: READER_ACTIONS.SET_AI_MESSAGES, messages: next })
        showToast(`AI 请求失败：${err.message}`, 'error')
      }
    } finally {
      setAiSending(false)
      aiAbortRef.current = null
    }
  }

  function askAiWithSelection(sel) {
    dispatch({ type: READER_ACTIONS.OPEN_DRAWER_WITH_SELECTION, selection: sel })
    askAi('请解释这段文字的含义，并结合上下文说明它在当前章节中的作用。', sel)
  }

  function sendAiInput(e) {
    e.preventDefault()
    const q = aiInput.trim()
    if (!q || aiSending) return
    askAi(q)
  }

  useEffect(() => {
    if (aiMessagesEndRef.current) {
      aiMessagesEndRef.current.scrollTop = aiMessagesEndRef.current.scrollHeight
    }
  }, [state.aiMessages, state.drawerOpen])

  useEffect(() => () => {
    if (aiAbortRef.current) aiAbortRef.current.abort()
  }, [])

  function handleTocSelect(chapterId) {
    if (String(chapterId) === String(state.chapterId)) {
      if (window.innerWidth < 900) setTocOpen(false)
      return
    }
    loadChapter(chapterId)
    if (window.innerWidth < 900) setTocOpen(false)
  }

  const themeClass = `reader-theme-${settings.theme}`
  const fontFamily = READER_FONT_STACKS[settings.font] || READER_FONT_STACKS.sans
  const percentage = Math.round((Number(state.percent) || 0) * 100)

  if (state.status === 'loading') {
    return (
      <div className={`reader-page ${themeClass}`}>
        <div className="reader-loading" role="status">
          <div className="page-loading-bar" aria-hidden="true" />
          <span>正在打开书籍…</span>
        </div>
      </div>
    )
  }

  if (state.status === 'error') {
    return (
      <div className={`reader-page ${themeClass}`}>
        <div className="reader-loading reader-error" role="alert">
          <PixelMazeMark size={48} />
          <div>{state.error || '书籍加载失败'}</div>
          <div className="reader-error-actions">
            <button type="button" className="pixel-btn" onClick={() => navigate('/library')}>返回书库</button>
          </div>
        </div>
      </div>
    )
  }

  return (
    <div
      className={`reader-page ${themeClass}`}
      style={{
        '--reader-font-family': fontFamily,
        '--reader-font-size': `${settings.fontSize}px`,
        '--reader-line-height': String(settings.lineHeight),
      }}
    >
      <header className="reader-toolbar">
        <div className="reader-toolbar-left">
          <button type="button" className="pixel-btn small" onClick={() => navigate('/library')} title="返回书库">
            <PixelIcon name="book" size={12} /> 书库
          </button>
          <button type="button" className="pixel-btn small" onClick={() => setTocOpen(o => !o)} title="切换目录侧栏">
            {tocOpen ? '收起目录' : '目录'}
          </button>
          <div className="reader-book-meta">
            <strong className="reader-book-title" title={state.book?.title || ''}>{state.book?.title || '阅读器'}</strong>
            <span className="reader-chapter-label">{state.chapter?.title || ''}{state.format ? ` · ${state.format}` : ''}</span>
          </div>
        </div>
        <div className="reader-toolbar-right">
          <span className="reader-percent" title="全书阅读进度">{percentage}%</span>
          <div className="reader-mode-toggle" role="group" aria-label="阅读模式">
            <button type="button" className={`pixel-btn small${state.mode === 'paged' ? ' active' : ''}`} onClick={() => dispatch({ type: READER_ACTIONS.SET_MODE, mode: 'paged' })}>分页</button>
            <button type="button" className={`pixel-btn small${state.mode === 'scroll' ? ' active' : ''}`} onClick={() => dispatch({ type: READER_ACTIONS.SET_MODE, mode: 'scroll' })}>滚动</button>
          </div>
          <label className="reader-select">
            <span>字体</span>
            <select value={settings.font} onChange={e => updateSettings({ font: e.target.value })} aria-label="正文字体">
              {FONT_OPTIONS.map(o => <option key={o.value} value={o.value}>{o.label}</option>)}
            </select>
          </label>
          <label className="reader-select">
            <span>主题</span>
            <select value={settings.theme} onChange={e => updateSettings({ theme: e.target.value })} aria-label="阅读主题">
              {THEME_OPTIONS.map(o => <option key={o.value} value={o.value}>{o.label}</option>)}
            </select>
          </label>
          <div className="reader-stepper" role="group" aria-label="字号">
            <button type="button" className="pixel-btn small" onClick={() => changeFontSize(-1)} title="减小字号">A-</button>
            <button type="button" className="pixel-btn small" onClick={() => changeFontSize(1)} title="增大字号">A+</button>
          </div>
          <div className="reader-stepper" role="group" aria-label="行距">
            <button type="button" className="pixel-btn small" onClick={() => changeLineHeight(-0.1)} title="减小行距">行-</button>
            <button type="button" className="pixel-btn small" onClick={() => changeLineHeight(0.1)} title="增大行距">行+</button>
          </div>
          <button
            type="button"
            className={`pixel-btn small reader-ai-toggle${state.drawerOpen ? ' active' : ''}`}
            onClick={() => dispatch({ type: READER_ACTIONS.SET_DRAWER_OPEN, open: !state.drawerOpen })}
          >
            <PixelIcon name="spark" size={12} /> AI 伴读
          </button>
        </div>
      </header>

      <div className="reader-body">
        {tocOpen && (
          <aside className="reader-sidebar" aria-label="目录与批注">
            <div className="reader-sidebar-tabs">
              <button
                type="button"
                className={`reader-sidebar-tab${sidebarTab === 'toc' ? ' active' : ''}`}
                onClick={() => setSidebarTab('toc')}
              >目录</button>
              <button
                type="button"
                className={`reader-sidebar-tab${sidebarTab === 'annotations' ? ' active' : ''}`}
                onClick={() => setSidebarTab('annotations')}
              >批注 ({chapterAnnotations.length})</button>
            </div>
            <div className="reader-sidebar-scroll">
              {sidebarTab === 'toc' && (
                (state.manifest?.toc || []).length > 0 ? (
                  <TocTree
                    nodes={state.manifest.toc}
                    chapters={chapters}
                    currentId={state.chapterId}
                    onSelect={handleTocSelect}
                  />
                ) : (
                  <ul className="reader-toc-list">
                    {chapters.map(ch => (
                      <li key={ch.id} className="reader-toc-node">
                        <button
                          type="button"
                          className={`reader-toc-item${String(ch.id) === String(state.chapterId) ? ' active' : ''}`}
                          onClick={() => handleTocSelect(ch.id)}
                        >{ch.title || ch.id}</button>
                      </li>
                    ))}
                  </ul>
                )
              )}
              {sidebarTab === 'annotations' && (
                <div className="reader-annotation-list">
                  {chapterAnnotations.length === 0 ? (
                    <div className="reader-sidebar-empty">本章还没有高亮或批注。划词后即可添加。</div>
                  ) : chapterAnnotations.map(ann => (
                    <div className={`reader-annotation-item color-${ann.color || 'yellow'}`} key={ann.id}>
                      <div className="reader-annotation-head">
                        <span className={`reader-color-dot reader-color-${ann.color || 'yellow'}`} aria-hidden="true" />
                        <span className="reader-annotation-excerpt">{ann.text_excerpt}</span>
                      </div>
                      {ann.note && <div className="reader-annotation-note">{ann.note}</div>}
                      <div className="reader-annotation-foot">
                        <button type="button" className="pixel-btn small danger" onClick={() => removeAnnotation(ann)}>
                          <PixelIcon name="trash" size={10} /> 删除
                        </button>
                      </div>
                    </div>
                  ))}
                </div>
              )}
            </div>
          </aside>
        )}

        <main className="reader-main">
          {state.busy && <div className="reader-busy-strip" role="status">章节加载中…</div>}
          {state.mode === 'paged' ? (
            <>
              <div
                className="reader-page-viewport"
                ref={pageViewportRef}
                onClick={handleContentClick}
                onMouseUp={handleSelectionEnd}
                onKeyUp={handleSelectionEnd}
              >
                <div
                  ref={contentRef}
                  className="reader-content reader-columns"
                  style={{
                    width: pageWidth ? `${pageWidth}px` : '100%',
                    columnWidth: pageWidth ? `${pageWidth}px` : 'auto',
                    columnGap: `${PAGE_GAP}px`,
                    transform: `translateX(-${pageIndex * ((pageWidth || 0) + PAGE_GAP)}px)`,
                  }}
                />
              </div>
              <div className="reader-paged-nav">
                <button type="button" className="pixel-btn small" disabled={pageIndex <= 0} onClick={() => goToPage(pageIndex - 1)}>← 上一页</button>
                <span className="reader-page-indicator">{pageIndex + 1} / {pageCount}</span>
                <button type="button" className="pixel-btn small" disabled={pageIndex + 1 >= pageCount} onClick={() => goToPage(pageIndex + 1)}>下一页 →</button>
              </div>
            </>
          ) : (
            <div
              className="reader-scroll-viewport"
              ref={scrollViewportRef}
              onScroll={handleScroll}
              onClick={handleContentClick}
              onMouseUp={handleSelectionEnd}
              onKeyUp={handleSelectionEnd}
            >
              <div ref={contentRef} className="reader-content reader-scroll-content" />
            </div>
          )}
          <div className="reader-chapter-nav">
            <button type="button" className="pixel-btn small" disabled={!prevChapterId || state.busy} onClick={() => loadChapter(prevChapterId)}>← 上一章</button>
            <span className="reader-chapter-position">
              {chapterIndex >= 0 ? `第 ${chapterIndex + 1} / ${chapters.length} 章` : state.chapter?.title || ''}
            </span>
            <button type="button" className="pixel-btn small" disabled={!nextChapterId || state.busy} onClick={() => loadChapter(nextChapterId)}>下一章 →</button>
          </div>
        </main>

        {state.drawerOpen && (
          <aside className="reader-ai-drawer" aria-label="AI 伴读">
            <div className="reader-ai-head">
              <div className="reader-ai-title"><PixelIcon name="spark" size={14} /> AI 伴读</div>
              <button
                type="button"
                className="pixel-icon-btn"
                onClick={() => dispatch({ type: READER_ACTIONS.SET_DRAWER_OPEN, open: false })}
                aria-label="收起 AI 伴读"
              >✕</button>
            </div>
            {state.selection && (
              <div className="reader-ai-context">
                <div className="reader-ai-context-quote">“{state.selection.text.slice(0, 180)}{state.selection.text.length > 180 ? '…' : ''}”</div>
                <div className="reader-ai-context-cite">{state.selection.citation}</div>
              </div>
            )}
            <div className="reader-ai-messages" ref={aiMessagesEndRef}>
              {state.aiMessages.length === 0 && (
                <div className="reader-ai-empty">
                  <PixelMazeMark size={34} />
                  <div>选中正文后点击“问 AI”，或直接输入问题。</div>
                </div>
              )}
              {state.aiMessages.map((msg, idx) => (
                <div key={idx} className={`reader-ai-msg ${msg.role}`}>
                  <div className="reader-ai-msg-role">{msg.role === 'user' ? '你' : 'AI 伴读'}</div>
                  {msg.role === 'assistant'
                    ? <MarkdownEngine content={msg.content || (aiSending && idx === state.aiMessages.length - 1 ? '…' : '')} variant="chat" />
                    : <div className="reader-ai-user-text">{msg.content}</div>}
                  {msg.citation && <div className="reader-ai-msg-cite">{msg.citation}</div>}
                </div>
              ))}
            </div>
            <form className="reader-ai-composer" onSubmit={sendAiInput}>
              <textarea
                className="reader-ai-input"
                value={aiInput}
                onChange={e => setAiInput(e.target.value)}
                placeholder={state.selection ? '针对选中文字提问…' : '问 AI 关于本章内容…'}
                rows={2}
                onKeyDown={e => {
                  if (e.key === 'Enter' && !e.shiftKey) {
                    e.preventDefault()
                    sendAiInput(e)
                  }
                }}
              />
              <button type="submit" className="pixel-btn primary" disabled={aiSending || !aiInput.trim()}>
                {aiSending ? '思考中…' : '发送'}
              </button>
            </form>
          </aside>
        )}
      </div>

      {state.selection && (
        <SelectionMenu
          selection={state.selection}
          note={selNote}
          color={selColor}
          onNoteChange={setSelNote}
          onColorChange={setSelColor}
          onHighlight={saveAnnotation}
          onAskAI={() => askAiWithSelection(state.selection)}
          onSaveNote={saveExcerptToNote}
          onSendCanvas={sendExcerptToCanvas}
          onClose={clearSelection}
          saving={savingAnnotation}
        />
      )}
    </div>
  )
}
