// 阅读器纯函数状态模块（可被 node --test 独立验证，不依赖 React）

export const READER_ACTIONS = {
  LOAD_START: 'LOAD_START',
  LOAD_READY: 'LOAD_READY',
  LOAD_ERROR: 'LOAD_ERROR',
  CHAPTER_START: 'CHAPTER_START',
  CHAPTER_SUCCESS: 'CHAPTER_SUCCESS',
  CHAPTER_ERROR: 'CHAPTER_ERROR',
  SET_CFI: 'SET_CFI',
  SET_MODE: 'SET_MODE',
  SET_ANNOTATIONS: 'SET_ANNOTATIONS',
  ADD_ANNOTATION: 'ADD_ANNOTATION',
  REMOVE_ANNOTATION: 'REMOVE_ANNOTATION',
  SET_DRAWER_OPEN: 'SET_DRAWER_OPEN',
  OPEN_DRAWER_WITH_SELECTION: 'OPEN_DRAWER_WITH_SELECTION',
  SET_SELECTION: 'SET_SELECTION',
  SET_BUSY: 'SET_BUSY',
  SET_AI_MESSAGES: 'SET_AI_MESSAGES',
}

export const initialReaderState = Object.freeze({
  status: 'loading', // loading | ready | error
  error: '',
  book: null,
  manifest: null,
  chapters: [],
  format: '',
  chapterId: '',
  chapter: null,
  cfi: '',
  percent: 0,
  mode: 'paged', // paged | scroll
  annotations: [],
  busy: false,
  selection: null, // { text, anchor, citation, x, y }
  drawerOpen: false,
  aiMessages: [],
})

function clampPercent(value) {
  const n = Number(value)
  if (!Number.isFinite(n)) return 0
  return Math.min(1, Math.max(0, n))
}

export function readerReducer(state = initialReaderState, action) {
  if (!action || typeof action.type !== 'string') return state
  switch (action.type) {
    case READER_ACTIONS.LOAD_START:
      return { ...state, status: 'loading', error: '' }

    case READER_ACTIONS.LOAD_READY: {
      const chapters = Array.isArray(action.chapters)
        ? action.chapters
        : (action.manifest && action.manifest.chapters) || []
      const chapter = action.chapter || null
      const percent = action.progress ? clampPercent(action.progress.percent) : state.percent
      return {
        ...state,
        status: 'ready',
        error: '',
        book: action.book || state.book,
        manifest: action.manifest || null,
        chapters,
        format: action.format || (action.manifest && action.manifest.format) || state.format,
        chapterId: chapter ? String(chapter.chapter_id || action.chapterId || '') : String(action.chapterId || state.chapterId || ''),
        chapter,
        cfi: action.cfi || (chapter && chapter.cfi_base) || state.cfi,
        percent,
        annotations: Array.isArray(action.annotations) ? action.annotations : state.annotations,
        busy: false,
        selection: null,
        error: '',
      }
    }

    case READER_ACTIONS.LOAD_ERROR:
      return { ...state, status: 'error', error: String(action.error || '加载失败'), busy: false }

    case READER_ACTIONS.CHAPTER_START:
      return {
        ...state,
        chapterId: String(action.chapterId || state.chapterId),
        busy: true,
        selection: null,
      }

    case READER_ACTIONS.CHAPTER_SUCCESS: {
      const chapter = action.chapter || null
      return {
        ...state,
        chapter,
        chapterId: chapter ? String(chapter.chapter_id || state.chapterId) : state.chapterId,
        cfi: (chapter && chapter.cfi_base) || state.cfi,
        percent: action.percent != null ? clampPercent(action.percent) : state.percent,
        busy: false,
        selection: null,
      }
    }

    case READER_ACTIONS.CHAPTER_ERROR:
      return { ...state, busy: false, error: String(action.error || '章节加载失败') }

    case READER_ACTIONS.SET_CFI:
      return {
        ...state,
        cfi: action.cfi != null ? String(action.cfi) : state.cfi,
        percent: action.percent != null ? clampPercent(action.percent) : state.percent,
      }

    case READER_ACTIONS.SET_MODE: {
      const mode = action.mode === 'scroll' ? 'scroll' : 'paged'
      return { ...state, mode }
    }

    case READER_ACTIONS.SET_ANNOTATIONS:
      return { ...state, annotations: Array.isArray(action.annotations) ? action.annotations : [] }

    case READER_ACTIONS.ADD_ANNOTATION:
      if (!action.annotation) return state
      return { ...state, annotations: [...state.annotations, action.annotation] }

    case READER_ACTIONS.REMOVE_ANNOTATION:
      return { ...state, annotations: state.annotations.filter(a => a.id !== action.id) }

    case READER_ACTIONS.SET_DRAWER_OPEN:
      return { ...state, drawerOpen: !!action.open }

    case READER_ACTIONS.OPEN_DRAWER_WITH_SELECTION:
      return {
        ...state,
        drawerOpen: true,
        selection: action.selection ? { ...action.selection } : state.selection,
      }

    case READER_ACTIONS.SET_SELECTION:
      return { ...state, selection: action.selection ? { ...action.selection } : null }

    case READER_ACTIONS.SET_BUSY:
      return { ...state, busy: !!action.busy }

    case READER_ACTIONS.SET_AI_MESSAGES:
      return { ...state, aiMessages: Array.isArray(action.messages) ? action.messages : [] }

    default:
      return state
  }
}

// ============================================================
// calibre:// URI 与锚点纯函数
// ============================================================

export function parseCalibreUri(uri) {
  if (typeof uri !== 'string') return null
  const raw = uri.trim()
  const m = /^calibre:\/\/(\d+)(?:#(.*))?$/i.exec(raw)
  if (!m) return null
  const bookId = Number.parseInt(m[1], 10)
  if (!Number.isSafeInteger(bookId) || bookId <= 0) return null
  return { bookId, anchor: m[2] || '' }
}

export function buildCalibreUri(bookId, anchor = '') {
  const id = Number(bookId)
  if (!Number.isSafeInteger(id) || id <= 0) return ''
  const a = String(anchor || '')
  return a ? `calibre://${id}#${a}` : `calibre://${id}`
}

export function buildReaderPath(bookId, anchor = '') {
  const id = Number(bookId)
  if (!Number.isSafeInteger(id) || id <= 0) return '/library'
  const a = String(anchor || '')
  if (!a) return `/library/read/${id}`
  return `/library/read/${id}?anchor=${encodeURIComponent(a)}`
}

export function makeAnchorFromOffset(format, chapterId, cfiBase, offset) {
  const fmt = String(format || '').toUpperCase()
  const off = Math.max(0, Math.floor(Number(offset) || 0))
  const base = String(cfiBase || '').trim()
  if (fmt === 'EPUB' && base.startsWith('epubcfi(') && base.endsWith(')')) {
    return `${base.slice(0, -1)}/2/1:${off})`
  }
  return `ariadne:${chapterId}:${off}`
}

export function extractAnchorOffset(anchor) {
  const a = String(anchor || '').trim()
  if (!a) return 0
  const ariadne = /^ariadne:.*:(\d+)$/.exec(a)
  if (ariadne) return Number.parseInt(ariadne[1], 10) || 0
  const cfi = /:(\d+)\)?$/.exec(a)
  if (cfi) return Number.parseInt(cfi[1], 10) || 0
  return 0
}

export function resolveAnchorChapter(anchor, chapters) {
  const a = String(anchor || '').trim()
  if (!a || !Array.isArray(chapters) || chapters.length === 0) return ''
  const ids = new Set(chapters.map(c => String(c.id)))
  const ariadne = /^ariadne:([^:]+):/.exec(a)
  if (ariadne && ids.has(ariadne[1])) return ariadne[1]
  const bracket = /\[([^\]]+)\]/.exec(a)
  if (bracket && ids.has(bracket[1])) return bracket[1]
  for (const ch of chapters) {
    const base = String(ch.cfi_base || '')
    if (base && a.startsWith(base)) return String(ch.id)
  }
  return ''
}

export function resolveTocChapterId(href, chapters) {
  const target = String(href || '').split('#')[0].trim()
  if (!target || !Array.isArray(chapters)) return ''
  for (const ch of chapters) {
    if (String(ch.href || '').split('#')[0].trim() === target) return String(ch.id)
  }
  return ''
}

function safeDecode(value) {
  try { return decodeURIComponent(value) } catch { return value }
}

// 解析正文内的 EPUB 相对链接，避免浏览器把 xhtml 相对路径当作 SPA 路由跳转
export function resolveContentLink(href, currentHref, chapters) {
  const raw = String(href || '').trim()
  if (!raw) return { kind: 'none' }
  if (/^[a-zA-Z][a-zA-Z0-9+.-]*:/.test(raw)) {
    if (/^https?:/i.test(raw) || /^mailto:/i.test(raw)) return { kind: 'external', url: raw }
    return { kind: 'none' }
  }
  if (raw.startsWith('#')) {
    return { kind: 'fragment', anchor: safeDecode(raw.slice(1)) }
  }
  let target = safeDecode(raw.split('#')[0])
  let anchor = safeDecode(raw.split('#').slice(1).join('#'))
  try {
    const base = `https://reader.local/${String(currentHref || '').replace(/^\/+/, '')}`
    const url = new URL(raw, base)
    target = safeDecode(url.pathname.replace(/^\/+/, ''))
    anchor = safeDecode(url.hash.replace(/^#/, ''))
  } catch {
    // 保留手工拆分结果
  }
  const clean = s => String(s || '').replace(/^\.?\//, '').split('#')[0].trim()
  const current = clean(currentHref)
  const resolved = clean(target)
  if (!resolved) return anchor ? { kind: 'fragment', anchor } : { kind: 'none' }
  if (current && resolved === current) return { kind: 'fragment', anchor }
  const list = Array.isArray(chapters) ? chapters : []
  const byPath = list.find(ch => clean(ch.href) === resolved)
  const byBase = byPath ? null : list.find(ch => {
    const chPath = clean(ch.href)
    return chPath.split('/').pop() === resolved.split('/').pop()
  })
  const found = byPath || byBase
  if (found) return { kind: 'chapter', chapterId: String(found.id), anchor }
  return { kind: 'none', target: resolved, anchor }
}

export function computeOverallPercent(chapterCount, chapterIndex, withinChapter) {
  const count = Math.max(1, Number(chapterCount) || 1)
  const idx = Math.min(count - 1, Math.max(0, Number(chapterIndex) || 0))
  const within = clampPercent(withinChapter)
  return clampPercent((idx + within) / count)
}
