import { useEffect, useMemo, useRef, useState } from 'react'
import { useNavigate } from 'react-router-dom'
import {
  getLibraryStatus,
  listLibraryBooks,
  getLibraryBook,
  importLibraryBook,
  updateLibraryBook,
  deleteLibraryBook,
  scrapeLibraryCandidates,
  ingestLibraryRag,
  fetchLibraryCover,
  getLibraryOpdsUrl,
} from '../api.js'
import { PixelIcon, PixelMazeMark } from '../components/PixelIcon.jsx'
import { useFeedback } from '../components/PixelFeedback.jsx'
import MacPatternBackground from '../components/MacPatternBackground.jsx'
import {
  DSL_HINTS,
  FORMAT_OPTIONS,
  composeLibraryQuery,
  collectFilterOptions,
  splitListInput,
  importStatusMessage,
  formFromBookDetail,
  buildPatchFromForm,
  candidateToFormPatch,
} from './library/libraryUtils.js'

function BookCover({ bookId, alt = '' }) {
  const [src, setSrc] = useState('')
  const [visible, setVisible] = useState(false)
  const boxRef = useRef(null)
  useEffect(() => {
    const el = boxRef.current
    if (!el) return
    if (typeof IntersectionObserver === 'undefined') {
      setVisible(true)
      return
    }
    const io = new IntersectionObserver((entries) => {
      if (entries.some(entry => entry.isIntersecting)) {
        setVisible(true)
        io.disconnect()
      }
    }, { rootMargin: '240px' })
    io.observe(el)
    return () => io.disconnect()
  }, [])
  useEffect(() => {
    if (!visible) return
    let alive = true
    fetchLibraryCover(bookId, 'thumb')
      .then((u) => { if (alive) setSrc(u || '') })
      .catch(() => { if (alive) setSrc('') })
    return () => { alive = false }
  }, [bookId, visible])
  return (
    <div ref={boxRef} className="library-cover-box">
      {src
        ? <img className="library-cover-img" src={src} alt={alt} loading="lazy" />
        : (
          <div className="library-cover-fallback" aria-hidden="true">
            <PixelMazeMark size={38} />
          </div>
        )}
    </div>
  )
}

function TagList({ tags = [] }) {
  if (!tags.length) return null
  const shown = tags.slice(0, 3)
  return (
    <div className="library-tags">
      {shown.map(tag => <span key={tag} className="library-tag">{tag}</span>)}
      {tags.length > shown.length && <span className="library-tag more">+{tags.length - shown.length}</span>}
    </div>
  )
}

function MetadataModal({ state, scrapeState, saving, onChange, onClose, onSave, onScrape, onFill }) {
  const form = state.form || {}
  const detail = state.detail || {}
  const set = (field) => (e) => onChange(field, e.target.value)
  return (
    <div className="library-modal-backdrop" onClick={() => { if (!saving) onClose() }}>
      <div className="library-modal" role="dialog" aria-modal="true" aria-label="编辑元数据" onClick={e => e.stopPropagation()}>
        <div className="library-modal-head">
          <div>
            <h2>编辑元数据</h2>
            <div className="library-modal-sub">#{detail.id} · {detail.path || ''}</div>
          </div>
          <button type="button" className="pixel-icon-btn" onClick={onClose} disabled={saving} aria-label="关闭">✕</button>
        </div>

        {state.loading ? (
          <div className="library-modal-loading">加载书目详情中…</div>
        ) : (
          <form className="library-modal-body" onSubmit={onSave}>
            <div className="library-form-grid">
              <label className="library-field wide">
                <span>书名 *</span>
                <input value={form.title || ''} onChange={set('title')} required />
              </label>
              <label className="library-field">
                <span>作者（逗号分隔）</span>
                <input value={form.authors || ''} onChange={set('authors')} placeholder="Author A, Author B" />
              </label>
              <label className="library-field">
                <span>标签（逗号分隔）</span>
                <input value={form.tags || ''} onChange={set('tags')} placeholder="科幻, 小说" />
              </label>
              <label className="library-field">
                <span>系列</span>
                <input value={form.seriesName || ''} onChange={set('seriesName')} placeholder="系列名称" />
              </label>
              <label className="library-field">
                <span>系列序号</span>
                <input type="number" step="0.1" value={form.seriesIndex || ''} onChange={set('seriesIndex')} />
              </label>
              <label className="library-field">
                <span>出版社</span>
                <input value={form.publisher || ''} onChange={set('publisher')} />
              </label>
              <label className="library-field">
                <span>出版日期</span>
                <input type="date" value={form.pubdate || ''} onChange={set('pubdate')} />
              </label>
              <label className="library-field">
                <span>语言</span>
                <input value={form.language || ''} onChange={set('language')} placeholder="zh / en" />
              </label>
              <label className="library-field">
                <span>ISBN</span>
                <input value={form.isbn || ''} onChange={set('isbn')} placeholder="978..." />
              </label>
              <label className="library-field">
                <span>评分 (0-5)</span>
                <select value={form.rating || '0'} onChange={set('rating')}>
                  {[0, 1, 2, 3, 4, 5].map(n => <option key={n} value={String(n)}>{n} ★</option>)}
                </select>
              </label>
              <label className="library-field wide">
                <span>简介</span>
                <textarea rows={4} value={form.comments || ''} onChange={set('comments')} />
              </label>
            </div>

            <div className="library-scrape-box">
              <div className="library-scrape-head">
                <div>
                  <strong>在线元数据刮削</strong>
                  <span className="library-scrape-note"> OpenLibrary / Google Books</span>
                </div>
                <button type="button" className="pixel-btn small" onClick={onScrape} disabled={scrapeState.loading}>
                  {scrapeState.loading ? '刮削中…' : '获取候选'}
                </button>
              </div>
              {scrapeState.candidates.length > 0 && (
                <div className="library-candidates">
                  {scrapeState.candidates.map((cand, idx) => (
                    <div className="library-candidate" key={`${cand.provider || 'p'}-${idx}`}>
                      <div className="library-candidate-main">
                        <div className="library-candidate-title">{cand.title || '（无标题）'}</div>
                        <div className="library-candidate-meta">
                          {(cand.authors || []).join(' / ') || '未知作者'}
                          {cand.isbn ? ` · ISBN ${cand.isbn}` : ''}
                          {cand.pubdate ? ` · ${String(cand.pubdate).slice(0, 10)}` : ''}
                        </div>
                        <div className="library-candidate-provider">{cand.provider || 'provider'}</div>
                      </div>
                      <button type="button" className="pixel-btn small" onClick={() => onFill(cand)}>一键回填</button>
                    </div>
                  ))}
                </div>
              )}
              {scrapeState.errors.length > 0 && (
                <div className="library-scrape-errors">
                  {scrapeState.errors.map((err, idx) => (
                    <div key={`${err.provider || 'err'}-${idx}`}>⚠ {err.provider ? `${err.provider}: ` : ''}{err.message}</div>
                  ))}
                </div>
              )}
            </div>

            {(detail.format_files || []).length > 0 && (
              <div className="library-format-files">
                {detail.format_files.map(ff => (
                  <span key={ff.format} className="library-format-chip">
                    {ff.format} · {(Number(ff.size || 0) / 1024).toFixed(1)} KB
                  </span>
                ))}
              </div>
            )}

            <div className="library-modal-actions">
              <button type="button" className="pixel-btn" onClick={onClose} disabled={saving}>取消</button>
              <button type="submit" className="pixel-btn primary" disabled={saving}>{saving ? '保存中…' : '保存修改'}</button>
            </div>
          </form>
        )}
      </div>
    </div>
  )
}

function OpdsModal({ url, onClose, onCopy }) {
  return (
    <div className="library-modal-backdrop" onClick={onClose}>
      <div className="library-modal small" role="dialog" aria-modal="true" aria-label="OPDS 订阅" onClick={e => e.stopPropagation()}>
        <div className="library-modal-head">
          <h2>OPDS 1.2 订阅地址</h2>
          <button type="button" className="pixel-icon-btn" onClick={onClose} aria-label="关闭">✕</button>
        </div>
        <div className="library-modal-body">
          <p className="library-opds-desc">在支持 OPDS 的阅读器中添加以下地址即可浏览书库：</p>
          <div className="library-opds-row">
            <input className="library-opds-input" value={url} readOnly onFocus={e => e.target.select()} />
            <button type="button" className="pixel-btn primary" onClick={onCopy}>复制</button>
          </div>
          <p className="library-opds-hint">
            书库接口需要登录态；若阅读器支持自定义请求头，请附加：
            <code>X-User-Id: {localStorage.getItem('user_id') || 'admin'}</code>
          </p>
        </div>
      </div>
    </div>
  )
}

export default function LibraryPage() {
  const navigate = useNavigate()
  const { showToast, confirm } = useFeedback()
  const [books, setBooks] = useState([])
  const [total, setTotal] = useState(0)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const [status, setStatus] = useState(null)
  const [queryInput, setQueryInput] = useState('')
  const [query, setQuery] = useState('')
  const [filters, setFilters] = useState({ author: '', tag: '', series: '', format: '' })
  const [filterOptions, setFilterOptions] = useState({ authors: [], tags: [], series: [], formats: [] })
  const [view, setView] = useState(() => localStorage.getItem('library_view') || 'grid')
  const [page, setPage] = useState(0)
  const [pageSize, setPageSize] = useState(24)
  const [sort, setSort] = useState('title')
  const [order, setOrder] = useState('asc')
  const [refreshKey, setRefreshKey] = useState(0)
  const [uploads, setUploads] = useState([])
  const [dragOver, setDragOver] = useState(false)
  const [busyIds, setBusyIds] = useState({})
  const [editState, setEditState] = useState(null)
  const [editSaving, setEditSaving] = useState(false)
  const [scrapeState, setScrapeState] = useState({ loading: false, candidates: [], errors: [] })
  const [showOpds, setShowOpds] = useState(false)
  const fileInputRef = useRef(null)
  const dragDepth = useRef(0)
  const secondaryTimersRef = useRef([])
  const opdsUrl = useMemo(() => getLibraryOpdsUrl(), [])

  const composedQuery = useMemo(() => composeLibraryQuery(query, filters), [query, filters])

  useEffect(() => {
    localStorage.setItem('library_view', view)
  }, [view])

  useEffect(() => {
    let cancelled = false
    const timers = secondaryTimersRef.current
    const clearTimers = () => {
      while (timers.length) clearTimeout(timers.pop())
    }
    clearTimers()
    setLoading(true)
    listLibraryBooks({
      q: composedQuery,
      limit: pageSize,
      offset: page * pageSize,
      sort,
      order,
    })
      .then((data) => {
        if (cancelled) return
        const items = data.items || []
        const totalCount = Number(data.total || 0)
        setBooks(items)
        setTotal(totalCount)
        setError('')
        clearTimers()
        // 非关键首屏请求延后；全量书籍在一页内时直接本地派生筛选项，省去 500 条请求
        if (!composedQuery && page === 0 && totalCount <= items.length) {
          setFilterOptions(collectFilterOptions(items))
        } else {
          timers.push(setTimeout(() => {
            if (cancelled) return
            listLibraryBooks({ limit: 500, offset: 0, sort: 'title', order: 'asc' })
              .then((res) => { if (!cancelled) setFilterOptions(collectFilterOptions(res.items || [])) })
              .catch(() => {})
          }, 300))
        }
        timers.push(setTimeout(() => {
          if (cancelled) return
          getLibraryStatus().then((s) => { if (!cancelled) setStatus(s) }).catch(() => {})
        }, 450))
      })
      .catch((err) => {
        if (cancelled) return
        setBooks([])
        setTotal(0)
        setError(err.message || '加载失败')
      })
      .finally(() => { if (!cancelled) setLoading(false) })
    return () => {
      cancelled = true
      clearTimers()
    }
  }, [composedQuery, page, pageSize, sort, order, refreshKey])

  function applySearch(raw = queryInput) {
    setQuery(String(raw || '').trim())
    setPage(0)
  }

  function handleSearchSubmit(e) {
    e.preventDefault()
    applySearch(queryInput)
  }

  function clearAll() {
    setQueryInput('')
    setQuery('')
    setFilters({ author: '', tag: '', series: '', format: '' })
    setPage(0)
  }

  function updateFilter(key, value) {
    setFilters(prev => ({ ...prev, [key]: value }))
    setPage(0)
  }

  async function handleFiles(fileList) {
    const files = Array.from(fileList || []).filter(Boolean)
    if (!files.length) return
    for (const file of files) {
      if (file.size === 0) {
        showToast(`跳过空文件：${file.name}`, 'warn')
        continue
      }
      const uploadId = `up_${Date.now()}_${Math.random().toString(36).slice(2, 7)}`
      setUploads(prev => [...prev, { id: uploadId, name: file.name, percent: 0, status: 'uploading', message: '' }])
      try {
        const result = await importLibraryBook(file, null, (pct) => {
          setUploads(prev => prev.map(u => (u.id === uploadId ? { ...u, percent: pct } : u)))
        })
        const message = importStatusMessage(result)
        setUploads(prev => prev.map(u => (u.id === uploadId ? { ...u, percent: 100, status: result.status, message } : u)))
        showToast(message, result.status === 'duplicate' ? 'warn' : 'info')
        setRefreshKey(k => k + 1)
      } catch (err) {
        setUploads(prev => prev.map(u => (u.id === uploadId ? { ...u, status: 'error', message: err.message || '导入失败' } : u)))
        showToast(`导入失败：${err.message}`, 'error')
      }
    }
  }

  function handleFileInput(e) {
    const files = e.target.files
    handleFiles(files)
    e.target.value = ''
  }

  function handleDragEnter(e) {
    e.preventDefault()
    e.stopPropagation()
    dragDepth.current += 1
    setDragOver(true)
  }

  function handleDragOver(e) {
    e.preventDefault()
    e.stopPropagation()
    if (e.dataTransfer) e.dataTransfer.dropEffect = 'copy'
  }

  function handleDragLeave(e) {
    e.preventDefault()
    e.stopPropagation()
    dragDepth.current = Math.max(0, dragDepth.current - 1)
    if (dragDepth.current === 0) setDragOver(false)
  }

  function handleDrop(e) {
    e.preventDefault()
    e.stopPropagation()
    dragDepth.current = 0
    setDragOver(false)
    if (e.dataTransfer && e.dataTransfer.files && e.dataTransfer.files.length) {
      handleFiles(e.dataTransfer.files)
    }
  }

  function openReader(bookId) {
    navigate(`/library/read/${bookId}`)
  }

  async function handleDelete(book) {
    if (!(await confirm(`确定删除《${book.title || '未命名'}》及其全部格式文件？`))) return
    try {
      await deleteLibraryBook(book.id, true)
      showToast(`已删除《${book.title || '未命名'}》`)
      setRefreshKey(k => k + 1)
    } catch (err) {
      showToast(`删除失败：${err.message}`, 'error')
    }
  }

  async function handleIngest(book) {
    setBusyIds(prev => ({ ...prev, [book.id]: true }))
    try {
      const res = await ingestLibraryRag(book.id, {})
      showToast(res.chunks_added > 0 ? `已入库 ${res.chunks_added} 个切片` : '内容已是最新，无需重复入库')
      setRefreshKey(k => k + 1)
    } catch (err) {
      showToast(`AI 入库失败：${err.message}`, 'error')
    } finally {
      setBusyIds(prev => {
        const next = { ...prev }
        delete next[book.id]
        return next
      })
    }
  }

  async function openEdit(book) {
    setEditState({ loading: true, detail: book, form: formFromBookDetail(book) })
    setScrapeState({ loading: false, candidates: [], errors: [] })
    try {
      const data = await getLibraryBook(book.id)
      const detail = data.book || book
      setEditState({ loading: false, detail, form: formFromBookDetail(detail) })
    } catch (err) {
      showToast(`读取详情失败：${err.message}`, 'error')
      setEditState(null)
    }
  }

  function updateEditForm(field, value) {
    setEditState(prev => (prev ? { ...prev, form: { ...prev.form, [field]: value } } : prev))
  }

  async function runScrape() {
    if (!editState || !editState.detail) return
    const form = editState.form || {}
    const payload = {
      book_id: editState.detail.id,
      isbn: form.isbn || undefined,
      title: form.title || undefined,
      authors: splitListInput(form.authors),
    }
    setScrapeState({ loading: true, candidates: [], errors: [] })
    try {
      const res = await scrapeLibraryCandidates(payload)
      const candidates = res.candidates || []
      const errors = res.provider_errors || []
      setScrapeState({ loading: false, candidates, errors })
      if (!candidates.length) showToast('未找到候选元数据', 'warn')
    } catch (err) {
      setScrapeState({ loading: false, candidates: [], errors: [{ provider: '', code: err.code || 'E_IO', message: err.message }] })
      showToast(`刮削失败：${err.message}`, 'error')
    }
  }

  function fillFromCandidate(cand) {
    const patch = candidateToFormPatch(cand)
    setEditState(prev => (prev ? { ...prev, form: { ...prev.form, ...patch } } : prev))
    showToast('已回填候选元数据，请确认后保存')
  }

  async function saveEdit(e) {
    e.preventDefault()
    if (!editState || !editState.detail) return
    const patch = buildPatchFromForm(editState.form)
    if (!patch.title) {
      showToast('书名不能为空', 'warn')
      return
    }
    setEditSaving(true)
    try {
      const res = await updateLibraryBook(editState.detail.id, patch, true)
      const changed = (res.changed_fields || []).length
      showToast(changed ? `已保存（${changed} 项修改）` : '元数据未变化')
      setEditState(null)
      setRefreshKey(k => k + 1)
    } catch (err) {
      showToast(`保存失败：${err.message}`, 'error')
    } finally {
      setEditSaving(false)
    }
  }

  async function copyOpds() {
    try {
      await navigator.clipboard.writeText(opdsUrl)
      showToast('已复制 OPDS 地址')
    } catch {
      showToast('复制失败，请手动选择地址复制', 'warn')
    }
  }

  const totalPages = Math.max(1, Math.ceil(total / pageSize))
  const hasFilter = Object.values(filters).some(Boolean)
  const formatChoices = filterOptions.formats.length ? filterOptions.formats : FORMAT_OPTIONS

  return (
    <div
      className={`library-page${dragOver ? ' drag-over' : ''}`}
      onDragEnter={handleDragEnter}
      onDragOver={handleDragOver}
      onDragLeave={handleDragLeave}
      onDrop={handleDrop}
    >
      <div className="library-pattern-layer" aria-hidden="true">
        <MacPatternBackground />
      </div>
      <header className="library-header">
        <div className="library-title-block">
          <h1 className="library-title"><PixelIcon name="book" size={18} /> Ariadne Library</h1>
          <div className="library-subtitle">
            {status
              ? `共 ${status.books ?? total} 本 · ${status.formats ?? 0} 个格式 · 引擎 ${status.engine_version || '-'}`
              : '内置 Calibre 级电子书库与 AI 伴读'}
          </div>
        </div>
        <div className="library-header-actions">
          <div className="library-view-toggle" role="group" aria-label="视图切换">
            <button type="button" className={`pixel-btn small${view === 'grid' ? ' active' : ''}`} onClick={() => setView('grid')} title="网格视图">
              <PixelIcon name="grid" size={12} /> 网格
            </button>
            <button type="button" className={`pixel-btn small${view === 'list' ? ' active' : ''}`} onClick={() => setView('list')} title="列表视图">
              <PixelIcon name="list" size={12} /> 列表
            </button>
          </div>
          <button type="button" className="pixel-btn primary" onClick={() => fileInputRef.current?.click()}>
            <PixelIcon name="upload" size={13} /> 上传书籍
          </button>
          <input
            ref={fileInputRef}
            type="file"
            multiple
            accept=".epub,.pdf,.txt,.md,.mobi,.azw3,.cbz"
            onChange={handleFileInput}
            style={{ display: 'none' }}
          />
          <button type="button" className="pixel-btn" onClick={() => setShowOpds(true)}>OPDS 订阅</button>
          <button type="button" className="pixel-btn" onClick={() => setRefreshKey(k => k + 1)}>刷新</button>
        </div>
      </header>

      <section className="library-search-panel" aria-label="搜索与筛选">
        <form className="library-search-row" onSubmit={handleSearchSubmit}>
          <div className="library-search-input-wrap">
            <PixelIcon name="search" size={14} />
            <label className="sr-only" htmlFor="library-dsl-search">搜索书库</label>
            <input
              id="library-dsl-search"
              className="library-search-input"
              value={queryInput}
              onChange={e => setQueryInput(e.target.value)}
              placeholder="搜索书名/作者/标签，或输入 DSL：author:刘慈欣 and tag:科幻"
              autoComplete="off"
              spellCheck={false}
            />
          </div>
          <button type="submit" className="pixel-btn primary">搜索</button>
          {(query || queryInput || hasFilter) && (
            <button type="button" className="pixel-btn" onClick={clearAll}>清空</button>
          )}
        </form>

        <div className="library-hints" aria-label="常用语法示例">
          <span className="library-hints-label">语法示例：</span>
          {DSL_HINTS.map(hint => (
            <button
              key={hint}
              type="button"
              className="library-hint-chip"
              onClick={() => { setQueryInput(hint); applySearch(hint) }}
              title={`使用示例：${hint}`}
            >
              {hint}
            </button>
          ))}
        </div>

        <div className="library-filters">
          <label className="library-filter">
            <span>作者</span>
            <select value={filters.author} onChange={e => updateFilter('author', e.target.value)}>
              <option value="">全部作者</option>
              {filterOptions.authors.map(a => <option key={a} value={a}>{a}</option>)}
            </select>
          </label>
          <label className="library-filter">
            <span>标签</span>
            <select value={filters.tag} onChange={e => updateFilter('tag', e.target.value)}>
              <option value="">全部标签</option>
              {filterOptions.tags.map(t => <option key={t} value={t}>{t}</option>)}
            </select>
          </label>
          <label className="library-filter">
            <span>系列</span>
            <select value={filters.series} onChange={e => updateFilter('series', e.target.value)}>
              <option value="">全部系列</option>
              {filterOptions.series.map(s => <option key={s} value={s}>{s}</option>)}
            </select>
          </label>
          <label className="library-filter">
            <span>格式</span>
            <select value={filters.format} onChange={e => updateFilter('format', e.target.value)}>
              <option value="">全部格式</option>
              {formatChoices.map(f => <option key={f} value={f}>{f}</option>)}
            </select>
          </label>
          <label className="library-filter">
            <span>排序</span>
            <select value={`${sort}:${order}`} onChange={e => {
              const [s, o] = e.target.value.split(':')
              setSort(s); setOrder(o); setPage(0)
            }}>
              <option value="title:asc">书名 A→Z</option>
              <option value="title:desc">书名 Z→A</option>
              <option value="authors:asc">作者</option>
              <option value="timestamp:desc">最近入库</option>
              <option value="pubdate:desc">出版日期</option>
              <option value="rating:desc">评分最高</option>
            </select>
          </label>
        </div>
      </section>

      {uploads.length > 0 && (
        <section className="library-upload-panel" aria-label="上传任务">
          <div className="library-upload-head">
            <strong>导入任务</strong>
            <button type="button" className="pixel-icon-btn" onClick={() => setUploads([])} aria-label="关闭导入任务">✕</button>
          </div>
          {uploads.map(u => (
            <div className="library-upload-item" key={u.id}>
              <div className="library-upload-row">
                <span className="library-upload-name">{u.name}</span>
                <span className={`library-upload-status ${u.status}`}>
                  {u.status === 'uploading' ? `${u.percent}%` : (u.message || u.status)}
                </span>
              </div>
              <div className="library-progress-track">
                <div
                  className={`library-progress-bar ${u.status}`}
                  style={{ width: `${u.status === 'uploading' ? u.percent : 100}%` }}
                />
              </div>
            </div>
          ))}
        </section>
      )}

      <main className="library-content">
        {loading && books.length === 0 && (
          <div className="library-state" role="status">
            <div className="page-loading-bar" aria-hidden="true" />
            <span>正在读取书库…</span>
          </div>
        )}
        {!loading && error && (
          <div className="library-state library-error" role="alert">
            <PixelMazeMark size={44} />
            <div>{error}</div>
            <button type="button" className="pixel-btn" onClick={() => setRefreshKey(k => k + 1)}>重试</button>
          </div>
        )}
        {!loading && !error && books.length === 0 && (
          <div className="library-state library-empty">
            <PixelMazeMark size={52} />
            <div className="library-empty-title">{composedQuery ? '没有找到匹配的书籍' : '书库还是空的'}</div>
            <div className="library-empty-sub">{composedQuery ? '试试更宽泛的关键词，或清空筛选条件。' : '拖拽 EPUB / PDF / TXT / MD / MOBI / AZW3 / CBZ 到页面即可导入。'}</div>
            <div className="library-empty-actions">
              {composedQuery && <button type="button" className="pixel-btn" onClick={clearAll}>清空筛选</button>}
              <button type="button" className="pixel-btn primary" onClick={() => fileInputRef.current?.click()}>
                <PixelIcon name="upload" size={13} /> 选择文件
              </button>
            </div>
          </div>
        )}

        {books.length > 0 && view === 'grid' && (
          <div className="library-grid">
            {books.map(book => (
              <article className="library-card" key={book.id}>
                <button type="button" className="library-card-cover-btn" onClick={() => openReader(book.id)} aria-label={`阅读《${book.title}》`}>
                  <BookCover bookId={book.id} size="thumb" alt={book.title} />
                </button>
                <div className="library-card-body">
                  <h3 className="library-card-title" title={book.title}>
                    <button type="button" className="library-title-link" onClick={() => openReader(book.id)}>{book.title}</button>
                  </h3>
                  <div className="library-card-authors">{(book.authors || []).length ? book.authors.join(' / ') : '未知作者'}</div>
                  <div className="library-card-meta">
                    {book.series ? `${book.series.name} #${book.series.index}` : ''}
                    {book.pubdate ? `${book.series ? ' · ' : ''}${String(book.pubdate).slice(0, 4)}` : ''}
                  </div>
                  <TagList tags={book.tags || []} />
                  <div className="library-card-bottom">
                    <span className="library-format-list">
                      {(book.formats || []).map(f => <span key={f} className="library-format-badge">{f}</span>)}
                    </span>
                    <span className="library-rating">{book.rating ? `${'★'.repeat(book.rating)}${'☆'.repeat(5 - book.rating)}` : ''}</span>
                  </div>
                  <div className="library-card-actions">
                    <button type="button" className="pixel-btn small primary" onClick={() => openReader(book.id)}>阅读</button>
                    <button type="button" className="pixel-btn small" onClick={() => openEdit(book)}>
                      <PixelIcon name="edit" size={11} /> 编辑
                    </button>
                    <button type="button" className="pixel-btn small" onClick={() => handleIngest(book)} disabled={!!busyIds[book.id]}>
                      {busyIds[book.id] ? '入库中…' : 'AI 入库'}
                    </button>
                    <button type="button" className="pixel-btn small danger" onClick={() => handleDelete(book)}>
                      <PixelIcon name="trash" size={11} /> 删除
                    </button>
                  </div>
                </div>
              </article>
            ))}
          </div>
        )}

        {books.length > 0 && view === 'list' && (
          <div className="library-list-wrap">
            <table className="library-table">
              <thead>
                <tr>
                  <th>封面</th>
                  <th>书名 / 作者</th>
                  <th>系列 / 标签</th>
                  <th>格式</th>
                  <th>评分</th>
                  <th>操作</th>
                </tr>
              </thead>
              <tbody>
                {books.map(book => (
                  <tr key={book.id}>
                    <td className="library-td-cover">
                      <button type="button" className="library-list-cover-btn" onClick={() => openReader(book.id)} aria-label={`阅读《${book.title}》`}>
                        <BookCover bookId={book.id} size="thumb" alt={book.title} />
                      </button>
                    </td>
                    <td>
                      <button type="button" className="library-title-link" onClick={() => openReader(book.id)}>{book.title}</button>
                      <div className="library-list-authors">{(book.authors || []).join(' / ') || '未知作者'}</div>
                    </td>
                    <td>
                      <div>{book.series ? `${book.series.name} #${book.series.index}` : '—'}</div>
                      <TagList tags={book.tags || []} />
                    </td>
                    <td>
                      {(book.formats || []).map(f => <span key={f} className="library-format-badge">{f}</span>)}
                    </td>
                    <td className="library-rating">{book.rating ? `${book.rating} ★` : '—'}</td>
                    <td>
                      <div className="library-row-actions">
                        <button type="button" className="pixel-btn small primary" onClick={() => openReader(book.id)}>阅读</button>
                        <button type="button" className="pixel-btn small" onClick={() => openEdit(book)} title="编辑元数据"><PixelIcon name="edit" size={11} /></button>
                        <button type="button" className="pixel-btn small" onClick={() => handleIngest(book)} disabled={!!busyIds[book.id]} title="AI 入库">
                          {busyIds[book.id] ? '…' : 'AI'}
                        </button>
                        <button type="button" className="pixel-btn small danger" onClick={() => handleDelete(book)} title="删除"><PixelIcon name="trash" size={11} /></button>
                      </div>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </main>

      <footer className="library-footer">
        <div className="library-footer-info">
          共 {total} 本{composedQuery ? ` · 查询：${composedQuery}` : ''}
        </div>
        <div className="library-pagination">
          <label className="library-page-size">
            每页
            <select value={pageSize} onChange={e => { setPageSize(Number(e.target.value)); setPage(0) }}>
              {[12, 24, 48].map(n => <option key={n} value={n}>{n}</option>)}
            </select>
          </label>
          <button type="button" className="pixel-btn small" disabled={page <= 0} onClick={() => setPage(p => Math.max(0, p - 1))}>上一页</button>
          <span className="library-page-indicator">{page + 1} / {totalPages}</span>
          <button type="button" className="pixel-btn small" disabled={page + 1 >= totalPages} onClick={() => setPage(p => p + 1)}>下一页</button>
        </div>
      </footer>

      {dragOver && (
        <div className="library-drop-overlay" aria-hidden="true">
          <div className="library-drop-card">
            <PixelIcon name="upload" size={28} />
            <div className="library-drop-title">松开鼠标导入电子书</div>
            <div className="library-drop-sub">EPUB · PDF · TXT · MD · MOBI · AZW3 · CBZ</div>
          </div>
        </div>
      )}

      {editState && (
        <MetadataModal
          state={editState}
          scrapeState={scrapeState}
          saving={editSaving}
          onChange={updateEditForm}
          onClose={() => { if (!editSaving) setEditState(null) }}
          onSave={saveEdit}
          onScrape={runScrape}
          onFill={fillFromCandidate}
        />
      )}

      {showOpds && (
        <OpdsModal url={opdsUrl} onClose={() => setShowOpds(false)} onCopy={copyOpds} />
      )}
    </div>
  )
}
