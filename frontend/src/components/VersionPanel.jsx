import { useEffect, useState } from 'react'
import { listVersions, diffVersions, rollbackVersion, commitVersion } from '../api.js'
import { useFeedback } from './PixelFeedback.jsx'

const COLORS = {
  ink: '#0f3d2a',
  line: '#bce1ce',
  paper: '#f4f9f4',
}

const st = {
  overlay: {
    position: 'fixed', inset: 0, background: 'rgba(15, 61, 42, 0.32)',
    display: 'flex', justifyContent: 'flex-end', zIndex: 300,
    animation: 'fadeIn .16s ease',
  },
  panel: {
    width: 460, maxWidth: '94vw', height: '100%', background: '#fff',
    borderLeft: '4px solid #0f3d2a', display: 'flex', flexDirection: 'column',
    boxShadow: '-8px 0 24px rgba(15, 61, 42, 0.18)',
    animation: 'slideInRight .2s ease',
  },
  head: {
    padding: '12px 16px', borderBottom: '4px solid #0f3d2a',
    display: 'flex', alignItems: 'center', gap: 10,
  },
  body: { flex: 1, overflowY: 'auto', padding: 14, background: COLORS.paper },
  commit: (active) => ({
    padding: '9px 11px', marginBottom: 8, borderRadius: 6, cursor: 'pointer',
    border: '3px solid ' + (active ? '#0f3d2a' : '#bce1ce'),
    background: active ? '#d1fae5' : '#fff',
    boxShadow: active ? '3px 3px 0px #0f3d2a' : 'none',
    transition: 'transform .12s ease, box-shadow .12s ease, border-color .12s ease',
  }),
  commitTop: { display: 'flex', alignItems: 'center', gap: 6 },
  hash: {
    fontSize: 10.5, color: '#0f3d2a', background: '#eaf6f0',
    border: '1px solid #bce1ce', borderRadius: 4, padding: '1px 5px',
  },
  msg: { fontSize: 12.5, fontWeight: 600, color: '#0f3d2a', flex: 1, minWidth: 0, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' },
  time: { fontSize: 10.5, color: '#67776e', marginTop: 4 },
  badge: { fontSize: 10, padding: '0 6px', borderRadius: 99, background: '#178351', color: '#fff' },
  diffBox: {
    marginTop: 10, background: '#fff', border: '3px solid #0f3d2a',
    borderRadius: 6, padding: '10px 12px', fontSize: 11.5, lineHeight: 1.55,
    overflowX: 'auto', maxHeight: '48vh', overflowY: 'auto',
    boxShadow: '3px 3px 0px rgba(15,61,42,.16)',
  },
  foot: {
    padding: '10px 16px', borderTop: '4px solid #0f3d2a', background: '#fff',
    fontSize: 11, color: '#555', display: 'flex', alignItems: 'center', gap: 8, flexWrap: 'wrap',
  },
}

const btn = {
  padding: '4px 10px', fontSize: 11.5, border: '2px solid #0f3d2a', borderRadius: 5,
  cursor: 'pointer', background: '#fff', color: '#0f3d2a',
  boxShadow: '2px 2px 0px #0f3d2a',
}

function formatTime(iso) {
  if (!iso) return ''
  return iso.replace('T', ' ').slice(0, 16)
}

function diffLineStyle(line) {
  if (line.startsWith('+++') || line.startsWith('---')) return { color: '#67776e', fontWeight: 600 }
  if (line.startsWith('@@')) return { color: '#476aed', fontWeight: 600 }
  if (line.startsWith('+')) return { background: '#dcfce7', color: '#166534', display: 'block' }
  if (line.startsWith('-')) return { background: '#fee2e2', color: '#991b1b', display: 'block' }
  return { display: 'block', color: '#334155' }
}

// 统一版本历史抽屉：笔记与画布共用
export default function VersionPanel({ targetType, targetId, title = '版本历史', onClose, onRestored }) {
  const { confirm } = useFeedback()
  const [commits, setCommits] = useState([])
  const [headId, setHeadId] = useState(null)
  const [selectedId, setSelectedId] = useState(null)
  const [diff, setDiff] = useState(null)
  const [diffLoading, setDiffLoading] = useState(false)
  const [busy, setBusy] = useState(false)
  const [notice, setNotice] = useState('')
  const [error, setError] = useState('')

  async function load() {
    setError('')
    try {
      const data = await listVersions(targetType, targetId)
      const list = data.commits || []
      setCommits(list)
      setHeadId(data.head || null)
      if (list.length > 0) {
        await inspect(list[0])
      } else {
        setSelectedId(null)
        setDiff(null)
      }
    } catch (e) {
      setError(e.message)
    }
  }

  async function inspect(commit) {
    setSelectedId(commit.id)
    setDiffLoading(true)
    setDiff(null)
    try {
      const d = await diffVersions(targetType, targetId, commit.parent || '', commit.id)
      setDiff(d)
    } catch (e) {
      setDiff({ unified: '', changes: [], error: e.message })
    }
    setDiffLoading(false)
  }

  async function handleRollback(commit) {
    if (!(await confirm(`恢复到版本 ${commit.id}（${commit.message}）？当前内容会先保留为新快照。`))) return
    setBusy(true)
    setNotice('')
    setError('')
    try {
      await rollbackVersion(targetType, targetId, commit.id)
      setNotice(`已恢复到 ${commit.id}，当前内容也已保留`)
      await load()
      if (onRestored) onRestored()
    } catch (e) {
      setError(e.message)
    }
    setBusy(false)
  }

  async function handleSnapshot() {
    setBusy(true)
    setError('')
    try {
      await commitVersion(targetType, targetId, '手动快照')
      setNotice('已创建手动快照')
      await load()
    } catch (e) {
      setError(e.message)
    }
    setBusy(false)
  }

  useEffect(() => {
    setNotice('')
    setError('')
    load()
  }, [targetType, targetId])

  return (
    <div style={st.overlay} onClick={onClose}>
      <div style={st.panel} onClick={e => e.stopPropagation()}>
        <div style={st.head}>
          <span style={{ fontWeight: 700, fontSize: 14, color: '#0f3d2a' }}>{title}</span>
          <span style={{ fontSize: 11, color: '#666' }}>{commits.length} 个版本 · 类 Git 快照</span>
          <button style={{ ...btn, marginLeft: 'auto' }} onClick={onClose}>✕</button>
        </div>

        <div style={st.body}>
          {error && (
            <div style={{ padding: '7px 10px', marginBottom: 10, border: '2px solid #dc2626', borderRadius: 6, background: '#fee2e2', color: '#991b1b', fontSize: 12 }}>
              {error}
            </div>
          )}
          {notice && (
            <div style={{ padding: '7px 10px', marginBottom: 10, border: '2px solid #178351', borderRadius: 6, background: '#d1fae5', color: '#0f3d2a', fontSize: 12 }}>
              {notice}
            </div>
          )}

          {commits.length === 0 && (
            <div style={{ padding: 24, textAlign: 'center', fontSize: 12, color: '#7a8a80' }}>
              暂无版本记录，保存内容后会自动生成快照
            </div>
          )}

          {commits.map(c => {
            const active = selectedId === c.id
            const isHead = c.id === headId
            return (
              <div key={c.id} style={st.commit(active)} onClick={() => inspect(c)}>
                <div style={st.commitTop}>
                  <span style={st.hash}>{c.id}</span>
                  <span style={st.msg}>{c.message}</span>
                  {isHead && <span style={st.badge}>当前</span>}
                </div>
                <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
                  <span style={st.time}>{formatTime(c.created_at)}{c.parent ? ` · 来自 ${c.parent}` : ' · 初始版本'}</span>
                  {!isHead && (
                    <button
                      style={{ ...btn, marginLeft: 'auto', padding: '2px 8px', fontSize: 10.5 }}
                      disabled={busy}
                      onClick={e => { e.stopPropagation(); handleRollback(c) }}
                    >恢复</button>
                  )}
                </div>
                {active && (
                  <div style={st.diffBox}>
                    {diffLoading && <div style={{ color: '#666' }}>正在计算差异...</div>}
                    {!diffLoading && diff && (
                      <>
                        <div style={{ display: 'flex', gap: 8, alignItems: 'center', marginBottom: 8, flexWrap: 'wrap' }}>
                          <span style={{ fontWeight: 700, color: '#0f3d2a' }}>此版本改动</span>
                          <span style={{ color: '#166534' }}>+{diff.added || 0}</span>
                          <span style={{ color: '#991b1b' }}>-{diff.removed || 0}</span>
                          {(diff.changes || []).map((ch, idx) => (
                            <span key={idx} style={{ fontSize: 10.5, padding: '1px 6px', borderRadius: 99, background: '#eaf6f0', border: '1px solid #bce1ce', color: '#0f3d2a' }}>
                              {ch.field} 变更
                            </span>
                          ))}
                        </div>
                        {diff.error && <div style={{ color: '#dc2626' }}>{diff.error}</div>}
                        {diff.unified
                          ? diff.unified.split('\n').map((line, i) => (
                              <div key={i} style={diffLineStyle(line)}>{line || ' '}</div>
                            ))
                          : !diff.error && <div style={{ color: '#7a8a80' }}>该版本没有内容变化</div>}
                      </>
                    )}
                  </div>
                )}
              </div>
            )
          })}
        </div>

        <div style={st.foot}>
          <button style={btn} onClick={load} disabled={busy}>刷新</button>
          <button style={{ ...btn, background: '#476aed', color: '#fff' }} onClick={handleSnapshot} disabled={busy}>打快照</button>
          <span style={{ marginLeft: 'auto' }}>内容寻址 · 自动去重 · 可回溯</span>
        </div>
      </div>
    </div>
  )
}
