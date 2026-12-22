import { useState, useEffect, useRef } from 'react'
import { useNavigate, useParams } from 'react-router-dom'
import Sidebar from '../components/Sidebar.jsx'
import PluginLibrary from '../components/PluginLibrary.jsx'
import CanvasList from '../components/CanvasList.jsx'
import MentionPicker from '../components/MentionPicker.jsx'
import TerminalDrawer from '../components/TerminalDrawer.jsx'
import TaskCardPanel from '../components/TaskCardPanel.jsx'
import MarkdownEngine from '../markdown/MarkdownEngine.jsx'
import { useFeedback } from '../components/PixelFeedback.jsx'
import { listConversations, getConversation, deleteConversation, sendMessage, saveAnswerAsNote, listDocuments, listNotes, getSettings } from '../api.js'

// --- 样式定义 (放在顶层，组件和渲染函数都可引用) ---

const s = {
  layout: { display: 'flex', height: '100vh' },
  main: { flex: 1, display: 'flex', flexDirection: 'column', background: '#eaf6f0', minWidth: 0 },
  topBar: { padding: '12px 20px', background: '#fff', borderBottom: '4px solid #0f3d2a', display: 'flex', alignItems: 'center', gap: 12 },
  logoutBtn: { marginLeft: 'auto', padding: '4px 12px', fontSize: 12, background: '#fee2e2', color: '#dc2626', border: '3px solid #0f3d2a', borderRadius: 6, cursor: 'pointer', boxShadow: '2px 2px 0px #0f3d2a' },
  chatArea: { flex: 1, overflowY: 'auto', padding: '16px 24px' },
  welcome: { display: 'flex', flexDirection: 'column', alignItems: 'center', justifyContent: 'center', height: '100%' },
  row: { display: 'flex', marginBottom: 12 },
  bubble: { maxWidth: '75%', padding: '10px 14px', borderRadius: 8, border: '3px solid #0f3d2a', boxShadow: '3px 3px 0px #0f3d2a', overflowX: 'auto' },
  inputBar: { padding: '10px 20px', background: '#fff', borderTop: '4px solid #0f3d2a', display: 'flex', gap: 8, alignItems: 'flex-end' },
  textInput: { flex: 1, padding: '12px 14px', border: '3px solid #bce1ce', borderRadius: 6, fontSize: 14, outline: 'none', boxShadow: 'inset 2px 2px 0px #eaf6f0', color: '#0f3d2a' },
  sendBtn: { padding: '12px 24px', background: '#476aed', color: '#fff', border: '3px solid #0f3d2a', borderRadius: 6, cursor: 'pointer', fontSize: 14, fontWeight: 500, boxShadow: '4px 4px 0px #0f3d2a' },
}

const pluginBtn = { padding: '5px 14px', fontSize: 13, background: '#e0e7ff', color: '#3730a3', border: '3px solid #0f3d2a', borderRadius: 6, cursor: 'pointer', boxShadow: '2px 2px 0px #0f3d2a' }
const canvasBtn = { padding: '5px 14px', fontSize: 13, background: '#fef3c7', color: '#92400e', border: '3px solid #0f3d2a', borderRadius: 6, cursor: 'pointer', boxShadow: '2px 2px 0px #0f3d2a' }
const docMgrBtn = { padding: '5px 14px', fontSize: 13, background: '#d1fae5', color: '#065f46', border: '3px solid #0f3d2a', borderRadius: 6, cursor: 'pointer', boxShadow: '2px 2px 0px #0f3d2a' }
const notesBtn = { padding: '5px 14px', fontSize: 13, background: '#fce7f3', color: '#9d174d', border: '3px solid #0f3d2a', borderRadius: 6, cursor: 'pointer', boxShadow: '2px 2px 0px #0f3d2a' }
const terminalBtn = { padding: '5px 14px', fontSize: 13, background: '#dcfce7', color: '#14532d', border: '3px solid #0f3d2a', borderRadius: 6, cursor: 'pointer', boxShadow: '2px 2px 0px #0f3d2a' }
const taskBtn = { padding: '5px 14px', fontSize: 13, background: '#fef3c7', color: '#92400e', border: '3px solid #0f3d2a', borderRadius: 6, cursor: 'pointer', boxShadow: '2px 2px 0px #0f3d2a' }
const settingsBtn = { padding: '5px 12px', fontSize: 13, background: '#e5e7eb', color: '#0f3d2a', border: '3px solid #0f3d2a', borderRadius: 6, cursor: 'pointer', boxShadow: '2px 2px 0px #0f3d2a' }
const agentSelect = {
  padding: '4px 8px', fontSize: 12, color: '#0f3d2a', background: '#f4f9f4',
  border: '3px solid #0f3d2a', borderRadius: 6, cursor: 'pointer', outline: 'none', maxWidth: 140,
}

function RouteBadge({ route }) {
  if (!route) return null
  if (route.error) {
    return (
      <span title={route.error} style={{ fontSize: 10, padding: '1px 6px', borderRadius: 99, background: '#fee2e2', color: '#dc2626', border: '1.5px solid #dc2626' }}>
        ⚠ 路由失败
      </span>
    )
  }
  const local = !!route.is_local
  return (
    <span
      title={`${route.provider_name || route.provider_id || ''} · ${route.model || ''} · ${route.reason || ''}`}
      style={{
        fontSize: 10, padding: '1px 7px', borderRadius: 99,
        background: local ? '#dcfce7' : '#dbeafe', color: local ? '#166534' : '#1e40af',
        border: '1.5px solid #0f3d2a', fontWeight: 600,
      }}
    >
      {local ? '🔒 Local' : '🌐 Cloud'} · {route.model || route.provider_id}
    </span>
  )
}
const saveNoteBtn = { marginTop: 8, padding: '3px 10px', fontSize: 11, background: '#f4f9f4', color: '#0f3d2a', border: '2px solid #0f3d2a', borderRadius: 4, cursor: 'pointer', boxShadow: '1px 1px 0px #0f3d2a' }

// --- 消息气泡组件 ---

function MessageBubble({ role, content, onSave, saved, route }) {
  if (role === 'user') {
    return (
      <div className="ariadne-bubble" style={{ ...s.bubble, background: '#476aed', color: '#fff', borderBottomRightRadius: 3 }}>
        <div style={{ whiteSpace: 'pre-wrap', wordBreak: 'break-word', fontSize: 13.5, lineHeight: 1.65 }}>
          {content}
        </div>
      </div>
    )
  }
  return (
    <div className="ariadne-bubble" style={{ ...s.bubble, background: '#fff', color: '#0f3d2a', borderBottomLeftRadius: 3 }}>
      {route && (
        <div style={{ display: 'flex', justifyContent: 'flex-end', marginBottom: 6 }}>
          <RouteBadge route={route} />
        </div>
      )}
      <MarkdownEngine content={content} variant="chat" />
      {onSave && (
        <button style={saveNoteBtn} onClick={onSave} disabled={saved}>
          {saved ? '✓ 已存为笔记' : '存为笔记'}
        </button>
      )}
    </div>
  )
}

// --- 聊天主页面 ---

const blinkStyle = {
  display: 'inline-block', width: 6, height: 13, background: '#476aed',
  marginLeft: 4, verticalAlign: 'middle', animation: 'blink 1s infinite',
}

export default function Chat({ user, onLogout }) {
  const navigate = useNavigate()
  const { conversationId } = useParams()
  const { showToast } = useFeedback()

  const [conversations, setConversations] = useState([])
  const [activeId, setActiveId] = useState(conversationId || null)
  const [messages, setMessages] = useState([])
  const [input, setInput] = useState('')
  const [sending, setSending] = useState(false)
  const [thinking, setThinking] = useState(false)
  const [streaming, setStreaming] = useState('')
  const [collapsed, setCollapsed] = useState(() => window.innerWidth < 900)
  const [agents, setAgents] = useState([])
  const [agentId, setAgentId] = useState(() => localStorage.getItem('agent_id') || 'general')
  const [forceLocal, setForceLocal] = useState(() => localStorage.getItem('force_local') === '1')
  const [streamingRoute, setStreamingRoute] = useState(null)
  const [showPlugins, setShowPlugins] = useState(false)
  const [showCanvases, setShowCanvases] = useState(false)
  const [terminalOpen, setTerminalOpen] = useState(false)
  const [showTasks, setShowTasks] = useState(false)
  const [savedNotes, setSavedNotes] = useState({})
  const [mentionPool, setMentionPool] = useState([]) // [{ id, title, type: 'doc' | 'note' }]
  const [selectedRefs, setSelectedRefs] = useState([])
  const [mentionQuery, setMentionQuery] = useState(null) // null 关闭，string 过滤中
  const messagesEnd = useRef(null)
  const inputRef = useRef(null)
  const abortRef = useRef(null)
  const activeIdRef = useRef(null)
  const streamSeqRef = useRef(0)

  useEffect(() => {
    loadConversations()
    loadAgents()
  }, [])

  async function loadAgents() {
    try {
      const cfg = await getSettings()
      const list = cfg?.agents || []
      setAgents(list)
      if (list.length && !list.some(a => a.id === (localStorage.getItem('agent_id') || 'general'))) {
        setAgentId(list[0].id)
      }
    } catch (e) {
      // 设置接口不可用时回退默认角色
    }
  }

  function selectAgent(id) {
    setAgentId(id)
    localStorage.setItem('agent_id', id)
  }

  function toggleForceLocal(checked) {
    setForceLocal(checked)
    localStorage.setItem('force_local', checked ? '1' : '0')
  }

  // 路由参数变化 → 恢复对应会话（新建会话后手动同步 activeIdRef 避免重复加载）
  useEffect(() => {
    const cid = conversationId || null
    if (cid && cid === activeIdRef.current) return
    activeIdRef.current = cid
    setActiveId(cid)
    setMessages([])
    setStreaming('')
    setThinking(false)
    setSavedNotes({})
    if (cid) loadConversation(cid)
  }, [conversationId])

  useEffect(() => {
    messagesEnd.current?.scrollIntoView({ behavior: 'smooth' })
  }, [messages, streaming, thinking])

  async function loadConversations() {
    try {
      const list = await listConversations()
      setConversations(list)
    } catch (e) {
      // 忽略列表加载失败
    }
  }

  async function loadConversation(id) {
    try {
      const data = await getConversation(id)
      if (!data || !data.turns) return
      if (activeIdRef.current !== id) return
      const msgs = []
      for (const t of data.turns) {
        msgs.push({ role: 'user', content: t.query, turnId: t.turn_id })
        msgs.push({ role: 'agent', content: t.answer, turnId: t.turn_id })
      }
      setMessages(msgs)
    } catch (e) {
      showToast('加载会话失败: ' + e.message, 'error')
    }
  }

  async function ensureMentionPool() {
    if (mentionPool.length) return
    try {
      const [docs, notes] = await Promise.all([listDocuments(), listNotes()])
      setMentionPool([
        ...(docs || []).map(d => ({ id: d.id || d.filename, title: d.filename || d.title, type: 'doc' })),
        ...(notes || []).map(n => ({ id: n.id, title: n.title, type: 'note' })),
      ])
    } catch (e) {
      showToast('加载引用候选失败: ' + e.message, 'error')
    }
  }

  function handleInputChange(e) {
    const val = e.target.value
    setInput(val)
    e.target.style.height = 'auto'
    e.target.style.height = Math.min(e.target.scrollHeight, 160) + 'px'
    const cursor = e.target.selectionStart ?? val.length
    const match = val.slice(0, cursor).match(/@([^\s@]*)$/)
    if (match) {
      ensureMentionPool()
      setMentionQuery(match[1])
    } else {
      setMentionQuery(null)
    }
  }

  function handleSelectMention(item) {
    const el = inputRef.current
    const cursor = el?.selectionStart ?? input.length
    const before = input.slice(0, cursor).replace(/@([^\s@]*)$/, '')
    const after = input.slice(cursor)
    setInput(before + after)
    setSelectedRefs(prev => prev.some(r => r.id === item.id && r.type === item.type) ? prev : [...prev, item])
    setMentionQuery(null)
    setTimeout(() => {
      if (!el) return
      el.focus()
      const pos = before.length
      el.setSelectionRange(pos, pos)
    }, 0)
  }

  function stopStream() {
    streamSeqRef.current += 1
    if (abortRef.current) {
      abortRef.current.abort()
      abortRef.current = null
    }
    setSending(false)
    setThinking(false)
    setStreaming('')
    setStreamingRoute(null)
  }

  function selectConversation(id) {
    if (sending) stopStream()
    if (window.innerWidth < 900) setCollapsed(true)
    if (id === activeIdRef.current) return
    setSelectedRefs([])
    setMentionQuery(null)
    navigate(`/chat/${id}`)
  }

  function handleNewChat() {
    if (sending) stopStream()
    activeIdRef.current = null
    setActiveId(null)
    setMessages([])
    setStreaming('')
    setThinking(false)
    setSavedNotes({})
    setSelectedRefs([])
    setMentionQuery(null)
    if (conversationId) navigate('/chat')
  }

  async function handleDelete(id) {
    try {
      await deleteConversation(id)
    } catch (e) {
      showToast('删除会话失败: ' + e.message, 'error')
      return
    }
    if (id === activeIdRef.current) {
      stopStream()
      activeIdRef.current = null
      setActiveId(null)
      setMessages([])
      if (conversationId) navigate('/chat')
    }
    loadConversations()
  }

  async function handleSaveNote(index, answer) {
    let question = ''
    for (let j = index - 1; j >= 0; j--) {
      if (messages[j].role === 'user') { question = messages[j].content; break }
    }
    try {
      await saveAnswerAsNote(question, answer)
      setSavedNotes(prev => ({ ...prev, [index]: true }))
      showToast('已存为笔记')
    } catch (err) {
      showToast('保存笔记失败: ' + err.message, 'error')
    }
  }

  async function handleSend() {
    const text = input.trim()
    if (!text || sending) return
    const refs = selectedRefs.map(({ id, type }) => ({ id, type }))
    setInput('')
    if (inputRef.current) inputRef.current.style.height = 'auto'
    setSelectedRefs([])
    setMentionQuery(null)
    setSending(true)
    setThinking(true)
    setStreaming('')
    setStreamingRoute(null)
    setMessages(prev => [...prev, { role: 'user', content: text }])

    const ctrl = new AbortController()
    abortRef.current = ctrl
    const seq = ++streamSeqRef.current
    let streamText = ''
    let routeMeta = null

    try {
      const result = await sendMessage(text, activeIdRef.current, (token) => {
        if (seq !== streamSeqRef.current) return
        setThinking(false)
        streamText += token
        setStreaming(streamText)
      }, ctrl.signal, refs, {
        agent_id: agentId,
        force_local: forceLocal,
        onRoute: (route) => {
          if (seq !== streamSeqRef.current) return
          routeMeta = route
          setStreamingRoute(route)
        },
      })
      const cid = result.conversationId
      if (result.routeMeta) routeMeta = result.routeMeta

      if (seq !== streamSeqRef.current) return
      setStreaming('')
      setMessages(prev => [...prev, { role: 'agent', content: streamText, route: routeMeta }])
      if (!activeIdRef.current && cid) {
        activeIdRef.current = cid
        setActiveId(cid)
        navigate(`/chat/${cid}`, { replace: true })
      }
      loadConversations()
    } catch (err) {
      if (seq !== streamSeqRef.current) return
      setStreaming('')
      if (err?.name === 'AbortError') {
        if (streamText) {
          setMessages(prev => [...prev, { role: 'agent', content: streamText + '\n\n*(已停止生成)*', route: routeMeta }])
        }
      } else {
        setMessages(prev => [...prev, { role: 'agent', content: '请求失败: ' + err.message, route: routeMeta }])
        showToast('请求失败: ' + err.message, 'error')
      }
    } finally {
      if (seq === streamSeqRef.current) {
        setThinking(false)
        setStreaming('')
        setStreamingRoute(null)
        setSending(false)
        abortRef.current = null
      }
    }
  }

  return (
    <div style={s.layout}>
      <Sidebar
        conversations={conversations}
        activeId={activeId}
        onSelect={selectConversation}
        onDelete={handleDelete}
        onNew={handleNewChat}
        collapsed={collapsed}
        onToggle={() => setCollapsed(v => !v)}
      />
      <div style={s.main}>
        <div
          className="ariadne-topbar"
          style={{ ...s.topBar, paddingLeft: collapsed ? 58 : 20 }}
        >
          <span style={{ fontWeight: 600, color: '#0f3d2a', fontSize: 15 }}>Ariadne AI</span>
          <button style={pluginBtn} onClick={() => setShowPlugins(true)}>插件库</button>
          <button style={canvasBtn} onClick={() => setShowCanvases(!showCanvases)}>画布</button>
          <button style={notesBtn} onClick={() => navigate('/notes')}>我的笔记</button>
          <button style={docMgrBtn} onClick={() => navigate('/documents')}>知识库管理</button>
          <button style={terminalBtn} onClick={() => setTerminalOpen(v => !v)}>💻 控制台</button>
          <button style={taskBtn} onClick={() => setShowTasks(v => !v)}>📌 任务卡</button>
          <select
            style={agentSelect}
            value={agentId}
            onChange={e => selectAgent(e.target.value)}
            title="选择 Agent 角色"
          >
            {(agents.length ? agents : [{ id: 'general', name: '通用助手' }]).map(a => (
              <option key={a.id} value={a.id}>{a.name || a.id}</option>
            ))}
          </select>
          <button style={settingsBtn} onClick={() => navigate('/settings')} title="系统设置">⚙ 设置</button>
          <span style={{ fontSize: 12, color: '#555', marginLeft: 'auto' }}>{user.username}</span>
          <button style={s.logoutBtn} onClick={onLogout}>退出</button>
        </div>

        {showPlugins && (
          <PluginLibrary
            onClose={() => setShowPlugins(false)}
            onInsert={(text) => { setInput(prev => prev + text) }}
          />
        )}

        {showCanvases && (
          <div style={{
            position: 'fixed', top: 0, left: 0, right: 0, bottom: 0, zIndex: 999,
            background: 'rgba(0,0,0,0.3)', display: 'flex', justifyContent: 'center', alignItems: 'center'
          }} onClick={() => setShowCanvases(false)}>
            <div
              onClick={e => e.stopPropagation()}
              style={{ width: 400, maxHeight: '70vh', background: '#fff', borderRadius: 8, overflow: 'hidden', display: 'flex', flexDirection: 'column', border: '4px solid #0f3d2a', boxShadow: '8px 8px 0px #0f3d2a' }}
            >
              <div style={{ padding: '10px 14px', borderBottom: '4px solid #0f3d2a', display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
                <span style={{ fontWeight: 600, fontSize: 14, color: '#0f3d2a' }}>Markdown 画布</span>
                <button onClick={() => setShowCanvases(false)} style={{ border: '2px solid #0f3d2a', background: '#fff', fontSize: 14, cursor: 'pointer', color: '#0f3d2a', borderRadius: 4, width: 24, height: 24 }}>x</button>
              </div>
              <CanvasList onSelect={id => { setShowCanvases(false); navigate(`/canvas/${id}`) }} />
            </div>
          </div>
        )}

        <div style={s.chatArea}>
          {messages.length === 0 && !streaming && !thinking && (
            <div style={s.welcome}>
              <div style={{ fontSize: 36, marginBottom: 8, color: '#eb7a7a', textShadow: '2px 2px 0px #bce1ce' }}>Ariadne AI</div>
              <div style={{ color: '#555', fontSize: 14, fontWeight: 'bold' }}>循此红线，洞见万卷</div>
            </div>
          )}
          {messages.map((m, i) => (
            <div key={i} style={{ ...s.row, justifyContent: m.role === 'user' ? 'flex-end' : 'flex-start' }}>
              <MessageBubble
                role={m.role}
                content={m.content}
                route={m.route}
                onSave={m.role === 'agent' ? () => handleSaveNote(i, m.content) : null}
                saved={!!savedNotes[i]}
              />
            </div>
          ))}

          {thinking && !streaming && (
            <div style={{ ...s.row, justifyContent: 'flex-start' }}>
              <div className="ariadne-bubble" style={{ ...s.bubble, background: '#fff', color: '#0f3d2a', borderBottomLeftRadius: 3 }}>
                <span style={{ color: '#555', fontSize: 13 }}>思考中</span>
                <span style={blinkStyle} />
              </div>
            </div>
          )}

          {streaming && (
            <div style={{ ...s.row, justifyContent: 'flex-start' }}>
              <div className="ariadne-bubble" style={{ ...s.bubble, background: '#fff', color: '#0f3d2a', borderBottomLeftRadius: 3 }}>
                {streamingRoute && (
                  <div style={{ display: 'flex', justifyContent: 'flex-end', marginBottom: 6 }}>
                    <RouteBadge route={streamingRoute} />
                  </div>
                )}
                <MarkdownEngine content={streaming} variant="chat" />
                <span style={blinkStyle} />
              </div>
            </div>
          )}
          <div ref={messagesEnd} />
        </div>

        <div style={{ position: 'relative', background: '#fff', borderTop: '4px solid #0f3d2a' }}>
          {mentionQuery !== null && (
            <MentionPicker
              items={mentionPool}
              query={mentionQuery}
              onSelect={handleSelectMention}
              onClose={() => setMentionQuery(null)}
            />
          )}

          <div style={{ display: 'flex', flexWrap: 'wrap', alignItems: 'center', gap: 6, padding: '6px 20px 0', background: '#fff' }}>
            <label
              title="开启后强制使用本地模型，不发送数据到云端"
              style={{
                display: 'inline-flex', alignItems: 'center', gap: 4, fontSize: 11, cursor: 'pointer',
                color: forceLocal ? '#dc2626' : '#555', fontWeight: forceLocal ? 700 : 400,
              }}
            >
              <input
                type="checkbox"
                checked={forceLocal}
                onChange={e => toggleForceLocal(e.target.checked)}
              />
              🔒 仅本地
            </label>
            {selectedRefs.map(r => (
              <span key={`${r.type}-${r.id}`} style={{
                fontSize: 12, padding: '2px 8px', borderRadius: 4, border: '2px solid #0f3d2a',
                background: r.type === 'doc' ? '#d1fae5' : '#fce7f3',
                display: 'inline-flex', alignItems: 'center', gap: 6, color: '#0f3d2a',
                maxWidth: 260,
              }}>
                <span style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>@{r.title}</span>
                <button
                  type="button"
                  onClick={() => setSelectedRefs(prev => prev.filter(x => !(x.id === r.id && x.type === r.type)))}
                  style={{ border: 'none', background: 'transparent', cursor: 'pointer', fontWeight: 700, padding: 0, color: '#0f3d2a' }}
                >×</button>
              </span>
            ))}
          </div>

          <div style={{ ...s.inputBar, borderTop: '3px dashed #bce1ce' }}>
            <textarea
              ref={inputRef}
              rows={1}
              style={{ ...s.textInput, resize: 'none', maxHeight: 160, lineHeight: 1.5, overflowY: 'auto' }}
              placeholder="输入问题... 输入 @ 可引用笔记/文档 (Enter 发送，Shift+Enter 换行)"
              value={input}
              onChange={handleInputChange}
              onKeyDown={e => {
                if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing) {
                  e.preventDefault()
                  handleSend()
                }
              }}
              disabled={sending}
              autoFocus
            />
            {sending ? (
              <button
                style={{ ...s.sendBtn, background: '#dc2626' }}
                onClick={() => abortRef.current?.abort()}
              >停止</button>
            ) : (
              <button style={s.sendBtn} onClick={handleSend}>发送</button>
            )}
          </div>
        </div>
      </div>
      <TerminalDrawer open={terminalOpen} onClose={() => setTerminalOpen(false)} />
      <TaskCardPanel
        open={showTasks}
        onClose={() => setShowTasks(false)}
        onRemind={msg => showToast(msg, 'warn')}
      />
    </div>
  )
}
