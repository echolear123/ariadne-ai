import { useEffect, useRef, useState } from 'react'
import { listTasks, createTask, updateTask, deleteTask } from '../api.js'
import { useFeedback } from './PixelFeedback.jsx'

export const PRIORITY_MAP = {
  urgent: { label: '紧急', color: '#dc2626', bg: '#fee2e2' }, // 红
  high:   { label: '高优', color: '#d97706', bg: '#fef3c7' }, // 琥珀黄
  medium: { label: '普通', color: '#2563eb', bg: '#dbeafe' }, // 蓝
  low:    { label: '低优', color: '#15803d', bg: '#dcfce7' }, // 绿
}

// 像素风优先级任务提醒卡（右上角悬浮）
export default function TaskCardPanel({ open, onClose, onRemind }) {
  const { showToast, confirm } = useFeedback()
  const [tasks, setTasks] = useState([])
  const [title, setTitle] = useState('')
  const [priority, setPriority] = useState('medium')
  const [dueAt, setDueAt] = useState('')
  const [busy, setBusy] = useState(false)

  const remindRef = useRef(onRemind)
  const remindedRef = useRef(new Set())

  useEffect(() => { remindRef.current = onRemind }, [onRemind])

  useEffect(() => {
    let cancelled = false
    async function refresh() {
      try {
        const list = await listTasks()
        if (!cancelled) setTasks(list || [])
      } catch (e) {
        if (!cancelled) showToast('加载任务失败: ' + e.message, 'error')
      }
    }
    refresh()
    return () => { cancelled = true }
  }, [open])

  // 每 30 秒检查一次到期未完成任务，触发像素风 Toast 提醒（同一任务只提醒一次）
  useEffect(() => {
    function check() {
      const now = Date.now()
      for (const t of tasks) {
        if (t.done || !t.due_at) continue
        const ts = new Date(t.due_at).getTime()
        if (Number.isNaN(ts) || ts > now) continue
        const key = `${t.id}:${t.due_at}`
        if (remindedRef.current.has(key)) continue
        remindedRef.current.add(key)
        const p = PRIORITY_MAP[t.priority] || PRIORITY_MAP.medium
        remindRef.current?.(`⏰ 任务到期：[${p.label}] ${t.title}`)
      }
    }
    check()
    const timer = setInterval(check, 30000)
    return () => clearInterval(timer)
  }, [tasks])

  async function addTask() {
    if (!title.trim()) {
      showToast('请输入任务内容', 'warn')
      return
    }
    setBusy(true)
    try {
      const created = await createTask({ title: title.trim(), priority, due_at: dueAt || null })
      setTasks(prev => [created, ...prev])
      setTitle('')
      setDueAt('')
    } catch (e) {
      showToast('创建任务失败: ' + e.message, 'error')
    }
    setBusy(false)
  }

  async function toggleDone(t) {
    try {
      const updated = await updateTask(t.id, { done: !t.done })
      setTasks(prev => prev.map(x => x.id === t.id ? updated : x))
      for (const key of Array.from(remindedRef.current)) {
        if (key.startsWith(`${t.id}:`)) remindedRef.current.delete(key)
      }
    } catch (e) {
      showToast('更新任务失败: ' + e.message, 'error')
    }
  }

  async function removeTask(t) {
    if (!(await confirm(`删除任务「${t.title}」吗？`))) return
    try {
      await deleteTask(t.id)
      setTasks(prev => prev.filter(x => x.id !== t.id))
    } catch (e) {
      showToast('删除任务失败: ' + e.message, 'error')
    }
  }

  if (!open) return null

  return (
    <div style={{
      position: 'fixed', right: 20, top: 64, width: 340, maxHeight: '75vh', zIndex: 900,
      background: '#fff', border: '4px solid #0f3d2a', boxShadow: '6px 6px 0 #0f3d2a',
      borderRadius: 8, display: 'flex', flexDirection: 'column', overflow: 'hidden',
      animation: 'slideInRight .18s ease',
    }}>
      <div style={{
        padding: '10px 12px', borderBottom: '3px solid #0f3d2a', background: '#eaf6f0',
        display: 'flex', justifyContent: 'space-between', alignItems: 'center',
      }}>
        <span style={{ fontWeight: 700, color: '#0f3d2a', fontSize: 13 }}>📌 任务提醒卡</span>
        <button onClick={onClose} style={closeBtn}>×</button>
      </div>

      {/* 快速新建 */}
      <div style={{ padding: 10, borderBottom: '2px solid #eaf6f0', display: 'flex', flexDirection: 'column', gap: 6 }}>
        <input
          placeholder="输入任务内容..."
          value={title}
          onChange={e => setTitle(e.target.value)}
          onKeyDown={e => { if (e.key === 'Enter' && !e.nativeEvent.isComposing) addTask() }}
          style={{ padding: '6px 8px', border: '2px solid #0f3d2a', borderRadius: 4, fontSize: 12.5, color: '#0f3d2a', outline: 'none' }}
        />
        <div style={{ display: 'flex', gap: 5, alignItems: 'center', flexWrap: 'wrap' }}>
          {Object.entries(PRIORITY_MAP).map(([k, v]) => (
            <button
              key={k}
              onClick={() => setPriority(k)}
              style={{
                fontSize: 10.5, padding: '2px 6px', background: v.bg, color: v.color,
                border: priority === k ? '2px solid #0f3d2a' : '1.5px solid #cbd5d0',
                borderRadius: 4, cursor: 'pointer', fontWeight: priority === k ? 700 : 400,
              }}
            >{v.label}</button>
          ))}
        </div>
        <div style={{ display: 'flex', gap: 6, alignItems: 'center' }}>
          <input
            type="datetime-local"
            value={dueAt}
            onChange={e => setDueAt(e.target.value)}
            style={{ fontSize: 11, flex: 1, padding: '3px 5px', border: '2px solid #bce1ce', borderRadius: 4, color: '#0f3d2a' }}
          />
          <button onClick={addTask} disabled={busy} style={{
            padding: '4px 10px', background: '#476aed', color: '#fff', border: '2px solid #0f3d2a',
            borderRadius: 4, cursor: 'pointer', fontSize: 12, fontWeight: 600, boxShadow: '2px 2px 0 #0f3d2a',
          }}>+ 添加</button>
        </div>
      </div>

      {/* 任务列表 */}
      <div style={{ flex: 1, overflowY: 'auto', padding: 10, display: 'flex', flexDirection: 'column', gap: 8 }}>
        {tasks.length === 0 && (
          <div style={{ textAlign: 'center', fontSize: 12, color: '#7a8a80', padding: 16 }}>
            暂无任务，添加一个吧
          </div>
        )}
        {tasks.map(t => {
          const p = PRIORITY_MAP[t.priority] || PRIORITY_MAP.medium
          const overdue = !t.done && t.due_at && new Date(t.due_at).getTime() <= Date.now()
          return (
            <div key={t.id} style={{
              padding: '8px 10px', borderRadius: 6, border: '2px solid #0f3d2a',
              borderLeft: `6px solid ${p.color}`, background: t.done ? '#f4f9f4' : p.bg,
              opacity: t.done ? 0.62 : 1,
              display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: 8,
            }}>
              <div onClick={() => toggleDone(t)} style={{ cursor: 'pointer', flex: 1, minWidth: 0 }}>
                <div style={{
                  fontSize: 13, color: '#0f3d2a', textDecoration: t.done ? 'line-through' : 'none',
                  wordBreak: 'break-word', lineHeight: 1.45,
                }}>{t.title}</div>
                {t.due_at && (
                  <div style={{ fontSize: 10.5, color: overdue ? '#dc2626' : '#555', marginTop: 2 }}>
                    ⏰ {String(t.due_at).replace('T', ' ')}{overdue ? ' · 已到期' : ''}
                  </div>
                )}
              </div>
              <div style={{ display: 'flex', alignItems: 'center', gap: 6, flexShrink: 0 }}>
                <span style={{ fontSize: 10, fontWeight: 700, color: p.color }}>{p.label}</span>
                <button
                  onClick={e => { e.stopPropagation(); removeTask(t) }}
                  title="删除任务"
                  style={{ border: 'none', background: 'transparent', cursor: 'pointer', color: '#999', fontSize: 14, padding: '0 2px' }}
                >×</button>
              </div>
            </div>
          )
        })}
      </div>
    </div>
  )
}

const closeBtn = {
  border: '2px solid #0f3d2a', background: '#fff', fontSize: 14, cursor: 'pointer',
  color: '#0f3d2a', borderRadius: 4, width: 24, height: 24, lineHeight: 1,
}
