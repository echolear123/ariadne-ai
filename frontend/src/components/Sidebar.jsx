import { useMemo, useState } from 'react'
import { Link } from 'react-router-dom'
import { PixelIcon } from './PixelIcon.jsx'

export default function Sidebar({ conversations, activeId, onSelect, onDelete, onNew, collapsed, onToggle }) {
  const [confirmId, setConfirmId] = useState(null)
  const [query, setQuery] = useState('')

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase()
    if (!q) return conversations || []
    return (conversations || []).filter(c =>
      (c.title || c.conversation_id || '').toLowerCase().includes(q)
    )
  }, [conversations, query])

  if (collapsed) return null

  return (
    <aside className="chat-sidebar" aria-label="对话列表">
      <div className="chat-sidebar-head">
        <span className="chat-sidebar-label">对话记录</span>
        {onToggle && (
          <button
            type="button"
            className="pixel-icon-btn"
            onClick={onToggle}
            title="收起对话列表"
            aria-label="收起对话列表"
          >«</button>
        )}
      </div>

      <Link to="/library" className="chat-sidebar-library-link" title="打开 Ariadne Library 电子书库">
        <PixelIcon name="book" size={14} />
        <span>电子书库</span>
      </Link>

      <div className="chat-sidebar-search-wrap">
        <label className="sr-only" htmlFor="conv-search">搜索对话</label>
        <input
          id="conv-search"
          className="chat-sidebar-search"
          placeholder="搜索对话…"
          value={query}
          onChange={e => setQuery(e.target.value)}
          autoComplete="off"
          spellCheck={false}
        />
      </div>

      <button type="button" className="chat-new-btn" onClick={onNew}>+ 新对话</button>

      <div className="conv-list">
        {filtered.length === 0 && (
          <div className="conv-empty">
            {query.trim() ? '没有匹配的对话，换个关键词试试。' : '还没有对话，点击「新对话」开始提问。'}
          </div>
        )}

        {filtered.map(c => {
          const active = c.conversation_id === activeId
          const title = c.title || '新对话'
          const confirming = confirmId === c.conversation_id
          return (
            <div key={c.conversation_id} className={`conv-item${active ? ' active' : ''}`}>
              <button
                type="button"
                className="conv-main"
                onClick={() => onSelect(c.conversation_id)}
                aria-current={active ? 'page' : undefined}
                title={title}
              >
                <span className="conv-title">{title}</span>
                <span className="conv-meta">{c.turn_count || 0} 轮</span>
              </button>

              {confirming ? (
                <div className="conv-confirm">
                  <button
                    type="button"
                    className="conv-confirm-yes"
                    onClick={() => { onDelete(c.conversation_id); setConfirmId(null) }}
                  >确认</button>
                  <button
                    type="button"
                    className="conv-confirm-no"
                    onClick={() => setConfirmId(null)}
                  >取消</button>
                </div>
              ) : (
                <button
                  type="button"
                  className="conv-del"
                  title="删除对话"
                  aria-label={`删除对话「${title}」`}
                  onClick={() => setConfirmId(c.conversation_id)}
                >✕</button>
              )}
            </div>
          )
        })}
      </div>
    </aside>
  )
}
