import { useEffect, useRef, useState } from 'react'
import { useNavigate, useParams } from 'react-router-dom'
import { listNotes, searchNotes, listNoteTags, getNote, getNoteRelations, createNote, updateNote, deleteNote, reindexNotes } from '../api.js'
import { uploadImage } from '../imageManager'
import MarkdownEngine from '../markdown/MarkdownEngine.jsx'
import VersionPanel from '../components/VersionPanel.jsx'
import { useFeedback } from '../components/PixelFeedback.jsx'

const s = {
  page: { height: '100%', display: 'flex', flexDirection: 'column', background: '#eaf6f0' },
  header: { padding: '12px 20px', background: '#fff', borderBottom: '4px solid #0f3d2a', display: 'flex', alignItems: 'center', gap: 10, flexWrap: 'wrap' },
  title: { fontSize: 18, fontWeight: 700, color: '#0f3d2a', marginRight: 6 },
  body: { flex: 1, display: 'flex', minHeight: 0 },
  sidebar: { width: 300, minWidth: 240, borderRight: '4px solid #0f3d2a', background: '#f4f9f4', display: 'flex', flexDirection: 'column' },
  sidebarTop: { padding: 12, borderBottom: '3px solid #bce1ce', display: 'flex', flexDirection: 'column', gap: 8 },
  search: { padding: '8px 10px', border: '3px solid #bce1ce', borderRadius: 6, outline: 'none', fontSize: 13, color: '#0f3d2a', background: '#fff' },
  list: { flex: 1, overflowY: 'auto', padding: 8 },
  noteItem: { padding: '9px 10px', marginBottom: 7, border: '3px solid #bce1ce', borderRadius: 6, background: '#fff', cursor: 'pointer' },
  noteItemActive: { borderColor: '#0f3d2a', boxShadow: '3px 3px 0px #0f3d2a', background: '#d1fae5' },
  noteTitle: { fontSize: 13, fontWeight: 600, color: '#0f3d2a', overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' },
  noteMeta: { fontSize: 10.5, color: '#666', marginTop: 3, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' },
  preview: { fontSize: 11.5, color: '#555', marginTop: 5, lineHeight: 1.45, display: '-webkit-box', WebkitLineClamp: 2, WebkitBoxOrient: 'vertical', overflow: 'hidden' },
  editor: { flex: 1, display: 'flex', flexDirection: 'column', minWidth: 0, padding: '16px 24px', overflowY: 'auto' },
  editorHead: { display: 'flex', gap: 8, alignItems: 'center', marginBottom: 10, flexWrap: 'wrap' },
  titleInput: { flex: 1, minWidth: 220, padding: '10px 12px', border: '3px solid #bce1ce', borderRadius: 6, fontSize: 17, fontWeight: 600, color: '#0f3d2a', outline: 'none' },
  metaRow: { display: 'flex', gap: 8, marginBottom: 8, flexWrap: 'wrap' },
  folderInput: { width: 240, padding: '8px 10px', border: '3px solid #bce1ce', borderRadius: 6, fontSize: 12.5, color: '#0f3d2a', outline: 'none' },
  tagsInput: { flex: 1, minWidth: 240, padding: '8px 10px', border: '3px solid #bce1ce', borderRadius: 6, fontSize: 12.5, color: '#0f3d2a', outline: 'none' },
  tagBar: { display: 'flex', flexWrap: 'wrap', gap: 5, maxHeight: 88, overflowY: 'auto' },
  tagChip: { padding: '2px 7px', fontSize: 10.5, border: '2px solid #bce1ce', borderRadius: 99, background: '#fff', color: '#0f3d2a', cursor: 'pointer' },
  tagChipActive: { background: '#0f3d2a', color: '#fff', borderColor: '#0f3d2a' },
  relationPanel: { marginTop: 16, borderTop: '3px dashed #bce1ce', paddingTop: 12, display: 'flex', gap: 18, flexWrap: 'wrap' },
  relationCol: { flex: 1, minWidth: 220 },
  relationTitle: { fontSize: 12, fontWeight: 600, color: '#0f3d2a', marginBottom: 6 },
  relationItem: { padding: '5px 8px', marginBottom: 5, fontSize: 11.5, border: '2px solid #d7ede2', borderRadius: 4, background: '#f7fcf9', cursor: 'pointer', color: '#0f3d2a' },
  versionItem: { display: 'flex', alignItems: 'center', gap: 8, padding: '5px 8px', marginBottom: 5, fontSize: 11.5, border: '2px solid #f0d9b5', borderRadius: 4, background: '#fffbeb' },
  versionMeta: { flex: 1, color: '#6b4f1d', overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' },
  textarea: { flex: 1, minHeight: 320, padding: '14px 16px', border: '3px solid #0f3d2a', borderRadius: 6, fontSize: 13.5, lineHeight: 1.75, color: '#0f3d2a', outline: 'none', resize: 'vertical', background: '#fff', boxShadow: 'inset 2px 2px 0px #eaf6f0' },
  previewBox: { flex: 1, minHeight: 320, padding: '14px 16px', border: '3px solid #0f3d2a', borderRadius: 6, background: '#fff', color: '#0f3d2a', overflowY: 'auto', fontSize: 13.5, lineHeight: 1.7 },
  footer: { display: 'flex', gap: 8, alignItems: 'center', marginTop: 10, flexWrap: 'wrap' },
}

const btn = {
  padding: '7px 14px', fontSize: 12, background: '#fff', color: '#0f3d2a',
  border: '3px solid #0f3d2a', borderRadius: 6, cursor: 'pointer', boxShadow: '2px 2px 0px #0f3d2a',
}
const greenBtn = { ...btn, background: '#178351', color: '#fff' }
const blueBtn = { ...btn, background: '#476aed', color: '#fff' }
const redBtn = { ...btn, background: '#fee2e2', color: '#dc2626' }
const smallBtn = { ...btn, padding: '3px 8px', fontSize: 11, boxShadow: '1px 1px 0px #0f3d2a' }

function tagsToText(tags) {
  return (tags || []).join(', ')
}

export default function NotesPage() {
  const navigate = useNavigate()
  const { noteId } = useParams()
  const { showToast, confirm } = useFeedback()
  const [notes, setNotes] = useState([])
  const [query, setQuery] = useState('')
  const [activeTag, setActiveTag] = useState('')
  const [tagOptions, setTagOptions] = useState([])
  const [active, setActive] = useState(null)
  const [draft, setDraft] = useState({ title: '', tags: '', folder: '', content: '', source_refs: [] })
  const [relations, setRelations] = useState({ related: [], backlinks: [] })
  const [showVersions, setShowVersions] = useState(false)
  const [preview, setPreview] = useState(false)
  const [busy, setBusy] = useState(false)
  const [saveState, setSaveState] = useState('saved')
  const [uploadingImage, setUploadingImage] = useState(false)
  const searchTimer = useRef(null)
  const autosaveTimer = useRef(null)
  const suppressAutosave = useRef(false)
  const contentRef = useRef(null)
  const imageInputRef = useRef(null)

  useEffect(() => { loadTags() }, [])
  useEffect(() => {
    if (searchTimer.current) clearTimeout(searchTimer.current)
    searchTimer.current = setTimeout(() => loadNotes(), 350)
    return () => clearTimeout(searchTimer.current)
  }, [query, activeTag])

  // 路由参数 → 当前打开的笔记；/notes 本身表示新建空白笔记
  useEffect(() => {
    let cancelled = false
    async function syncFromRoute() {
      if (noteId) {
        const note = await getNote(noteId)
        if (cancelled) return
        if (note) {
          setShowVersions(false)
          applyNote(note)
          loadRelations(noteId)
        }
      } else {
        setActive(null)
        setDraft({ title: '', tags: '', folder: '', content: '', source_refs: [] })
        setRelations({ related: [], backlinks: [] })
        setShowVersions(false)
        setPreview(false)
        setSaveState('saved')
      }
    }
    syncFromRoute()
    return () => { cancelled = true }
  }, [noteId])

  useEffect(() => {
    if (suppressAutosave.current) {
      suppressAutosave.current = false
      return
    }
    if (!active) return
    setSaveState('dirty')
    if (autosaveTimer.current) clearTimeout(autosaveTimer.current)
    autosaveTimer.current = setTimeout(() => autosaveNote(), 1800)
    return () => clearTimeout(autosaveTimer.current)
  }, [draft.title, draft.content, draft.tags, draft.folder])

  async function loadNotes() {
    if (query.trim()) {
      setNotes(await searchNotes(query.trim(), activeTag))
    } else {
      setNotes(await listNotes('', activeTag))
    }
  }

  async function loadTags() {
    setTagOptions(await listNoteTags())
  }

  async function loadRelations(noteId) {
    if (!noteId) {
      setRelations({ related: [], backlinks: [] })
      return
    }
    setRelations(await getNoteRelations(noteId))
  }

  function applyNote(note) {
    suppressAutosave.current = true
    setActive(note)
    setDraft({
      title: note.title,
      tags: tagsToText(note.tags),
      folder: note.folder || '',
      content: note.content || '',
      source_refs: note.source_refs || [],
    })
    setPreview(false)
    setSaveState('saved')
  }

  async function autosaveNote() {
    if (!active || busy) return
    if (!draft.title.trim() && !draft.content.trim()) return
    try {
      setSaveState('saving')
      const result = await updateNote(active.id, {
        title: draft.title,
        content: draft.content,
        tags: draft.tags,
        folder: draft.folder,
        source_refs: draft.source_refs,
        autosave: true,
      })
      setActive(prev => prev && prev.id === result.id
        ? { ...prev, updated: result.updated, folder: result.folder }
        : prev)
      setNotes(prev => prev.map(n => n.id === result.id
        ? { ...n, title: result.title, updated: result.updated, folder: result.folder }
        : n))
      setSaveState('saved')
    } catch (err) {
      setSaveState('dirty')
    }
  }

  async function flushAutosave() {
    if (!active || saveState !== 'dirty') return
    if (autosaveTimer.current) clearTimeout(autosaveTimer.current)
    await autosaveNote()
  }

  async function selectNote(id) {
    await flushAutosave()
    if (id === noteId) return
    navigate(`/notes/${id}`)
  }

  async function newNote() {
    await flushAutosave()
    if (noteId) {
      navigate('/notes')
      return
    }
    setActive(null)
    setDraft({ title: '', tags: '', folder: '', content: '', source_refs: [] })
    setRelations({ related: [], backlinks: [] })
    setShowVersions(false)
    setPreview(false)
    setSaveState('saved')
  }

  async function saveNote() {
    if (busy) return
    if (!draft.title.trim() && !draft.content.trim()) {
      showToast('请输入标题或内容', 'warn')
      return
    }
    if (autosaveTimer.current) clearTimeout(autosaveTimer.current)
    setBusy(true)
    try {
      const data = {
        title: draft.title,
        content: draft.content,
        tags: draft.tags,
        source_refs: draft.source_refs,
        folder: draft.folder,
      }
      const result = active
        ? await updateNote(active.id, data)
        : await createNote(data)
      applyNote(result)
      if (result.id && result.id !== noteId) {
        navigate(`/notes/${result.id}`, { replace: true })
      }
      await loadNotes()
      await loadTags()
      loadRelations(result.id)
    } catch (err) {
      showToast('保存失败: ' + err.message, 'error')
    }
    setBusy(false)
  }

  // Ctrl/Cmd + S 手动保存
  useEffect(() => {
    function onKey(e) {
      if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 's') {
        e.preventDefault()
        saveNote()
      }
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [draft, active, busy])

  async function removeNote() {
    if (!active) return
    if (!(await confirm(`确定删除笔记「${active.title}」吗？`))) return
    try {
      await deleteNote(active.id)
      await newNote()
      await loadNotes()
      await loadTags()
    } catch (err) {
      showToast('删除失败: ' + err.message, 'error')
    }
  }

  async function handleVersionsRestored() {
    if (!active) return
    const note = await getNote(active.id)
    if (note) applyNote(note)
    await loadNotes()
    await loadTags()
    loadRelations(active.id)
  }

  async function uploadAndInsertImage(file) {
    if (!file || !file.type?.startsWith('image/')) return
    setUploadingImage(true)
    try {
      const { url } = await uploadImage(file)
      const el = contentRef.current
      const start = el?.selectionStart ?? draft.content.length
      const end = el?.selectionEnd ?? start
      const md = `\n![图片](${url})\n`
      setDraft(d => ({ ...d, content: d.content.slice(0, start) + md + d.content.slice(end) }))
      setTimeout(() => {
        if (!el) return
        el.focus()
        const pos = start + md.length
        el.setSelectionRange(pos, pos)
      }, 0)
    } catch (err) {
      showToast('图片上传失败: ' + err.message, 'error')
    }
    setUploadingImage(false)
  }

  function handlePaste(e) {
    const items = e.clipboardData?.items || []
    for (const item of items) {
      if (item.type?.startsWith('image/')) {
        e.preventDefault()
        uploadAndInsertImage(item.getAsFile())
        return
      }
    }
  }

  async function syncNotes() {
    try {
      const r = await reindexNotes()
      await loadNotes()
      await loadTags()
      showToast(`已同步：新增/更新 ${r.indexed} 篇，跳过 ${r.skipped} 篇`)
    } catch (err) {
      showToast(err.message, 'error')
    }
  }

  function downloadNote() {
    const filename = `${draft.title || '笔记'}.md`
    const content = `# ${draft.title || '笔记'}\n\n${draft.content || ''}\n`
    const url = URL.createObjectURL(new Blob([content], { type: 'text/markdown;charset=utf-8' }))
    const a = document.createElement('a')
    a.href = url
    a.download = filename
    a.click()
    URL.revokeObjectURL(url)
  }

  return (
    <div style={s.page} className="notes-page">
      <div style={s.header}>
        <span style={s.title}>我的笔记</span>
        <button style={greenBtn} onClick={newNote}>+ 新建笔记</button>
        <button style={blueBtn} onClick={syncNotes}>同步索引</button>
        <span style={{ marginLeft: 'auto', fontSize: 11, color: '#666' }}>{notes.length} 篇 · Markdown 存储</span>
      </div>

      <div style={s.body} className="notes-body">
        <aside style={s.sidebar} className="notes-sidebar">
          <div style={s.sidebarTop}>
            <label className="sr-only" htmlFor="notes-search">搜索笔记</label>
            <input
              id="notes-search"
              style={s.search}
              placeholder="搜索：关键词或语义…"
              value={query}
              onChange={e => setQuery(e.target.value)}
              autoComplete="off"
            />
            {tagOptions.length > 0 && (
              <div style={s.tagBar}>
                <button
                  style={{ ...s.tagChip, ...(activeTag === '' ? s.tagChipActive : {}) }}
                  onClick={() => setActiveTag('')}
                >全部</button>
                {tagOptions.map(item => (
                  <button
                    key={item.tag}
                    style={{ ...s.tagChip, ...(activeTag === item.tag ? s.tagChipActive : {}) }}
                    onClick={() => setActiveTag(activeTag === item.tag ? '' : item.tag)}
                  >{item.tag} {item.count}</button>
                ))}
              </div>
            )}
          </div>
          <div style={s.list}>
            {notes.length === 0 && (
              <div style={{ textAlign: 'center', color: '#777', fontSize: 12, padding: 24 }}>
                还没有笔记，点击“新建笔记”开始记录
              </div>
            )}
            {notes.map(n => (
              <button
                key={n.id}
                type="button"
                aria-current={active?.id === n.id ? 'page' : undefined}
                style={{
                  ...s.noteItem, ...(active?.id === n.id ? s.noteItemActive : {}),
                  display: 'block', width: '100%', textAlign: 'left', fontFamily: 'inherit',
                }}
                onClick={() => selectNote(n.id)}
              >
                <span style={{ display: 'block', ...s.noteTitle }}>{n.title}</span>
                <span style={{ display: 'block', ...s.noteMeta }}>
                  {n.folder ? `📁 ${n.folder} · ` : ''}
                  {n.tags?.length ? `#${n.tags.join(' #')}` : '无标签'} · {n.updated || ''}
                </span>
                {n.preview && <span style={{ display: 'block', ...s.preview }}>{n.preview}</span>}
              </button>
            ))}
          </div>
        </aside>

        <main style={s.editor} className="notes-editor">
          <div style={s.editorHead}>
            <input
              style={s.titleInput}
              placeholder="笔记标题"
              aria-label="笔记标题"
              value={draft.title}
              onChange={e => setDraft(d => ({ ...d, title: e.target.value }))}
            />
            <button style={smallBtn} onClick={() => setPreview(p => !p)}>
              {preview ? '编辑' : '预览'}
            </button>
            <button style={smallBtn} onClick={() => imageInputRef.current?.click()} disabled={uploadingImage}>
              {uploadingImage ? '上传中...' : '插入图片'}
            </button>
            <input
              ref={imageInputRef}
              type="file"
              accept="image/*"
              style={{ display: 'none' }}
              onChange={e => {
                uploadAndInsertImage(e.target.files?.[0])
                e.target.value = ''
              }}
            />
            <button style={smallBtn} onClick={() => setShowVersions(true)}>
              版本历史
            </button>
            <button style={smallBtn} onClick={downloadNote}>下载 .md</button>
          </div>
          <div style={s.metaRow}>
            <input
              style={s.folderInput}
              placeholder="分类文件夹，例如：机器学习"
              aria-label="分类文件夹"
              value={draft.folder}
              onChange={e => setDraft(d => ({ ...d, folder: e.target.value }))}
            />
            <input
              style={s.tagsInput}
              placeholder="标签，用逗号分隔，例如：机器学习, 学习笔记"
              aria-label="笔记标签，用逗号分隔"
              value={draft.tags}
              onChange={e => setDraft(d => ({ ...d, tags: e.target.value }))}
            />
          </div>
          {draft.source_refs?.length > 0 && (
            <div style={{ fontSize: 11, color: '#666', marginBottom: 8 }}>
              来源：{draft.source_refs.join('；')}
            </div>
          )}

          {preview ? (
            <div style={s.previewBox}>
              <MarkdownEngine content={draft.content} variant="note" toc emptyText="还没有内容" />
            </div>
          ) : (
            <textarea
              ref={contentRef}
              style={s.textarea}
              placeholder="用 Markdown 记录你的内容。支持直接粘贴图片，保存后会自动切分并写入个人知识索引。"
              value={draft.content}
              onChange={e => setDraft(d => ({ ...d, content: e.target.value }))}
              onPaste={handlePaste}
            />
          )}

          <div style={s.footer}>
            <button style={greenBtn} onClick={saveNote} disabled={busy}>
              {busy ? '保存中...' : active ? '保存修改' : '保存笔记'}
            </button>
            {active && <button style={redBtn} onClick={removeNote}>删除</button>}
            <span style={{ fontSize: 11, color: '#666' }}>
              {active
                ? `最后更新：${active.updated} · ${
                    saveState === 'dirty' ? '未保存' : saveState === 'saving' ? '自动保存中...' : '已自动保存'
                  }`
                : '新笔记'}
            </span>
          </div>

          {showVersions && active && (
            <VersionPanel
              targetType="note"
              targetId={active.id}
              title="笔记版本历史"
              onClose={() => setShowVersions(false)}
              onRestored={handleVersionsRestored}
            />
          )}

          {active && (
            <div style={s.relationPanel}>
              <div style={s.relationCol}>
                <div style={s.relationTitle}>相关笔记</div>
                {relations.related.length === 0 && (
                  <div style={{ fontSize: 11, color: '#888' }}>暂无相关笔记</div>
                )}
                {relations.related.map(n => (
                  <div key={n.id} style={s.relationItem} onClick={() => selectNote(n.id)}>
                    {n.title}
                    {n.tags?.length > 0 && (
                      <span style={{ color: '#888', marginLeft: 6 }}>#{n.tags.join(' #')}</span>
                    )}
                  </div>
                ))}
              </div>
              <div style={s.relationCol}>
                <div style={s.relationTitle}>反向链接</div>
                {relations.backlinks.length === 0 && (
                  <div style={{ fontSize: 11, color: '#888' }}>
                    暂无反向链接。可以在其他笔记中写 [[{draft.title || '当前笔记标题'}]]
                  </div>
                )}
                {relations.backlinks.map(n => (
                  <div key={n.id} style={s.relationItem} onClick={() => selectNote(n.id)}>
                    {n.title}
                  </div>
                ))}
              </div>
            </div>
          )}
        </main>
      </div>
    </div>
  )
}
