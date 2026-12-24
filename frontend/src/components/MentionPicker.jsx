import { useEffect, useMemo, useState } from 'react'

// @ 快捷引用选择器：支持 ↑↓ 选择、Enter/Tab 确认、ESC 关闭、关键词实时过滤
export default function MentionPicker({ items, query, onSelect, onClose }) {
  const [idx, setIdx] = useState(0)

  const filtered = useMemo(() => {
    const q = (query || '').toLowerCase()
    return (items || [])
      .filter(it => (it.title || '').toLowerCase().includes(q))
      .slice(0, 8)
  }, [items, query])

  useEffect(() => { setIdx(0) }, [query])

  const safeIdx = filtered.length ? Math.min(idx, filtered.length - 1) : 0

  useEffect(() => {
    if (!filtered.length) return
    function onKey(e) {
      if (e.key === 'ArrowDown') {
        e.preventDefault()
        e.stopPropagation()
        setIdx(i => (i + 1) % filtered.length)
      } else if (e.key === 'ArrowUp') {
        e.preventDefault()
        e.stopPropagation()
        setIdx(i => (i - 1 + filtered.length) % filtered.length)
      } else if (e.key === 'Enter' || e.key === 'Tab') {
        e.preventDefault()
        e.stopPropagation()
        onSelect(filtered[safeIdx])
      } else if (e.key === 'Escape') {
        e.preventDefault()
        e.stopPropagation()
        onClose()
      }
    }
    window.addEventListener('keydown', onKey, true) // 捕获阶段拦截，避免触发输入框发送
    return () => window.removeEventListener('keydown', onKey, true)
  }, [filtered, safeIdx, onSelect, onClose])

  if (!filtered.length) return null

  return (
    <div
      role="listbox"
      aria-label="引用候选"
      style={{
        position: 'absolute', bottom: '100%', left: '50%', transform: 'translateX(-50%)',
        marginBottom: 8, width: 360, maxWidth: '92vw', maxHeight: 240,
        overflowY: 'auto', background: '#fff', border: '3px solid #0f3d2a',
        boxShadow: '4px 4px 0 #0f3d2a', borderRadius: 6, zIndex: 500,
        animation: 'fadeIn .12s ease', overscrollBehavior: 'contain',
      }}
    >
      <div style={{ padding: '4px 10px', fontSize: 11, color: '#555', borderBottom: '2px solid #eaf6f0', position: 'sticky', top: 0, background: '#fff' }}>
        选择要引用的知识库文档或笔记 (↑↓ 选择 / Enter 确认 / Esc 关闭)
      </div>
      {filtered.map((item, i) => (
        <div
          key={`${item.type}-${item.id}`}
          role="option"
          aria-selected={i === safeIdx}
          onMouseDown={e => { e.preventDefault(); onSelect(item) }}
          style={{
            padding: '7px 10px', cursor: 'pointer', fontSize: 13, display: 'flex', alignItems: 'center', gap: 8,
            background: i === safeIdx ? '#c3ebd5' : '#fff', color: '#0f3d2a'
          }}
        >
          <span style={{
            fontSize: 10, padding: '1px 5px', borderRadius: 3, border: '1.5px solid #0f3d2a',
            background: item.type === 'doc' ? '#d1fae5' : '#fce7f3', flexShrink: 0
          }}>
            {item.type === 'doc' ? '文档' : '笔记'}
          </span>
          <span style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
            {item.title}
          </span>
        </div>
      ))}
    </div>
  )
}
