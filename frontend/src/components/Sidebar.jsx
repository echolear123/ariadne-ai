import { useState } from 'react'

export default function Sidebar({ conversations, activeId, onSelect, onDelete, onNew, collapsed, onToggle }) {
  const [confirmId, setConfirmId] = useState(null)

  if (collapsed) {
    return (
      <button onClick={onToggle} style={styles.toggleBtn} title="展开对话列表">☰</button>
    )
  }

  return (
    <div style={styles.sidebar} className="ariadne-sidebar">
      <div style={styles.header}>
        <span style={styles.userName}>{localStorage.getItem('username') || '用户'}</span>
        {onToggle && (
          <button onClick={onToggle} style={styles.collapseBtn} title="收起侧栏">«</button>
        )}
      </div>
      <button style={styles.newBtn} onClick={onNew}>+ 新对话</button>
      <div style={styles.list}>
        {conversations.map(c => (
          <div
            key={c.conversation_id}
            style={{
              ...styles.item,
              ...(c.conversation_id === activeId ? styles.active : {})
            }}
            onClick={() => onSelect(c.conversation_id)}
          >
            <div style={styles.itemTitle}>{c.title || c.conversation_id.slice(5, 20)}</div>
            <div style={styles.itemMeta}>
              <span>{c.turn_count} 轮</span>
              {confirmId === c.conversation_id ? (
                <span style={{ display: 'flex', gap: 8 }} onClick={e => e.stopPropagation()}>
                  <span
                    style={styles.confirmBtn}
                    onClick={() => { onDelete(c.conversation_id); setConfirmId(null) }}
                  >确认</span>
                  <span style={styles.cancelBtn} onClick={() => setConfirmId(null)}>取消</span>
                </span>
              ) : (
                <span
                  style={styles.delBtn}
                  onClick={e => { e.stopPropagation(); setConfirmId(c.conversation_id) }}
                >删除</span>
              )}
            </div>
          </div>
        ))}
      </div>
    </div>
  )
}

const styles = {
  sidebar: {
    width: 260, minWidth: 260, background: '#fff', borderRight: '4px solid #0f3d2a',
    display: 'flex', flexDirection: 'column', height: '100vh',
    animation: 'slideInLeft .16s ease',
  },
  toggleBtn: {
    position: 'fixed', left: 12, top: 12, zIndex: 120,
    width: 34, height: 34, display: 'flex', alignItems: 'center', justifyContent: 'center',
    background: '#fff', color: '#0f3d2a', border: '3px solid #0f3d2a', borderRadius: 6,
    cursor: 'pointer', fontSize: 16, boxShadow: '2px 2px 0px #0f3d2a',
  },
  header: {
    padding: '16px', borderBottom: '4px solid #0f3d2a',
    display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8,
  },
  userName: { fontSize: 15, fontWeight: 600, color: '#0f3d2a' },
  collapseBtn: {
    padding: '1px 8px', fontSize: 14, lineHeight: 1.4, background: '#fff', color: '#0f3d2a',
    border: '2px solid #0f3d2a', borderRadius: 4, cursor: 'pointer', boxShadow: '1px 1px 0px #0f3d2a',
  },
  newBtn: {
    margin: '8px 12px', padding: '10px 0', background: '#476aed', color: '#fff',
    border: '3px solid #0f3d2a', borderRadius: 6, cursor: 'pointer', fontSize: 14, fontWeight: 500,
    boxShadow: '3px 3px 0px #0f3d2a',
  },
  list: { flex: 1, overflowY: 'auto', padding: '0 8px' },
  item: {
    padding: '10px 12px', borderRadius: 6, cursor: 'pointer', marginBottom: 3,
    border: '2px solid transparent',
  },
  active: { background: '#c3ebd5', border: '2px solid #0f3d2a', boxShadow: '2px 2px 0px #0f3d2a' },
  itemTitle: { fontSize: 13, color: '#0f3d2a', overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' },
  itemMeta: { fontSize: 11, color: '#555', marginTop: 4, display: 'flex', justifyContent: 'space-between' },
  delBtn: { color: '#dc2626', cursor: 'pointer' },
  confirmBtn: { color: '#dc2626', fontWeight: 700, cursor: 'pointer' },
  cancelBtn: { color: '#555', cursor: 'pointer' },
}
