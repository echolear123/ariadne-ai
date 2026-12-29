import { useState, useEffect, useRef } from 'react'
import { useNavigate, useParams } from 'react-router-dom'
import Sidebar from '../components/Sidebar.jsx'
import PluginLibrary from '../components/PluginLibrary.jsx'
import CanvasList from '../components/CanvasList.jsx'
import MentionPicker from '../components/MentionPicker.jsx'
import { PixelIcon, PixelMazeMark } from '../components/PixelIcon.jsx'
import TerminalDrawer from '../components/TerminalDrawer.jsx'
import TaskCardPanel from '../components/TaskCardPanel.jsx'
import MarkdownEngine from '../markdown/MarkdownEngine.jsx'
import { useFeedback } from '../components/PixelFeedback.jsx'
import {
  listConversations, getConversation, deleteConversation, sendMessage,
  saveAnswerAsNote, listDocuments, listNotes, getSettings,
} from '../api.js'

const BUBBLE_BASE = {
  padding: '10px 14px', borderRadius: 8, border: '3px solid #0f3d2a',
  boxShadow: '3px 3px 0 #0f3d2a', overflowX: 'auto',
}

const SUGGESTIONS = [
  {
    icon: 'notes',
    title: '总结我的笔记',
    text: '帮我总结一下我的笔记，列出核心主题、最近更新和值得继续深挖的问题。',
    tag: '个人笔记',
  },
  {
    icon: 'library',
    title: '解读知识库文档',
    text: '请基于知识库里的文档，提炼关键结论并标明出处。',
    tag: '知识库',
  },
  {
    icon: 'compare',
    title: '关联对比',
    text: '把我最近的笔记和知识库文档做关联对比，找出共同点与差异。',
    tag: '跨来源检索',
  },
]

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

const saveNoteBtn = {
  marginTop: 8, padding: '3px 10px', fontSize: 11, background: '#f4f9f4', color: '#0f3d2a',
  border: '2px solid #0f3d2a', borderRadius: 4, cursor: 'pointer', boxShadow: '1px 1px 0 #0f3d2a',
}

function MessageBubble({ role, content, onSave, saved, route }) {
  if (role === 'user') {
    return (
      <div
        className="ariadne-bubble"
        style={{ ...BUBBLE_BASE, maxWidth: '78%', background: '#476aed', color: '#fff', borderBottomRightRadius: 3 }}
      >
        <div style={{ whiteSpace: 'pre-wrap', wordBreak: 'break-word', fontSize: 13.5, lineHeight: 1.65 }}>
          {content}
        </div>
      </div>
    )
  }
  return (
    <div
      className="ariadne-bubble msg-bubble-agent"
      style={{ ...BUBBLE_BASE, maxWidth: '100%', flex: 1, minWidth: 0, background: '#fff', color: '#0f3d2a', borderBottomLeftRadius: 3 }}
    >
      {route && (
        <div style={{ display: 'flex', justifyContent: 'flex-end', marginBottom: 6 }}>
          <RouteBadge route={route} />
        </div>
      )}
      <MarkdownEngine content={content} variant="chat" />
      {onSave && (
        <button type="button" style={saveNoteBtn} onClick={onSave} disabled={saved}>
          {saved ? '✓ 已存为笔记' : '存为笔记'}
        </button>
      )}
    </div>
  )
}

function MessageRow({ role, children }) {
  return (
    <div className={`msg-row ${role}`}>
      {role === 'agent' && <span className="msg-avatar" aria-hidden="true">✦</span>}
      {children}
    </div>
  )
}

const blinkStyle = {
  display: 'inline-block', width: 6, height: 13, background: '#476aed',
  marginLeft: 4, verticalAlign: 'middle', animation: 'blink 1s infinite',
}

export default function Chat({ user }) {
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
  const [mentionPool, setMentionPool] = useState([])
  const [selectedRefs, setSelectedRefs] = useState([])
  const [mentionQuery, setMentionQuery] = useState(null)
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

  function applySuggestion(text) {
    setInput(text)
    requestAnimationFrame(() => {
      const el = inputRef.current
      if (!el) return
      el.focus()
      el.style.height = 'auto'
      el.style.height = Math.min(el.scrollHeight, 160) + 'px'
    })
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
    if (window.innerWidth < 900) setCollapsed(true)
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

  const currentConv = conversations.find(c => c.conversation_id === activeId)
  const title = currentConv?.title || (activeId ? '对话' : '新对话')
  const turnCount = messages.filter(m => m.role === 'user').length
  const isEmpty = messages.length === 0 && !streaming && !thinking

  return (
    <div className="chat-workspace">
      <Sidebar
        conversations={conversations}
        activeId={activeId}
        onSelect={selectConversation}
        onDelete={handleDelete}
        onNew={handleNewChat}
        collapsed={collapsed}
        onToggle={() => setCollapsed(v => !v)}
      />
      {!collapsed && (
        <div
          className="chat-sidebar-backdrop"
          onClick={() => setCollapsed(true)}
          aria-hidden="true"
        />
      )}

      <div className="chat-main">
        <header className="chat-header">
          <div className="chat-header-left">
            <button
              type="button"
              className="chat-icon-btn"
              onClick={() => setCollapsed(v => !v)}
              aria-label={collapsed ? '展开对话列表' : '收起对话列表'}
              title={collapsed ? '展开对话列表' : '收起对话列表'}
            >☰</button>
            <div className="chat-title-block">
              <h1 className="chat-title">{title}</h1>
              <div className="chat-subtitle">{activeId ? `${turnCount} 轮对话` : '开始新的提问'}</div>
            </div>
          </div>

          <div className="chat-tools">
            <button type="button" className="chat-tool-btn plugin" onClick={() => setShowPlugins(true)}>
              <PixelIcon name="plugin" size={13} /> 插件库
            </button>
            <button
              type="button"
              className={`chat-tool-btn canvas${showCanvases ? ' active' : ''}`}
              onClick={() => setShowCanvases(v => !v)}
              aria-expanded={showCanvases}
            ><PixelIcon name="canvas" size={13} /> 画布</button>
            <button
              type="button"
              className={`chat-tool-btn terminal${terminalOpen ? ' active' : ''}`}
              onClick={() => setTerminalOpen(v => !v)}
              aria-pressed={terminalOpen}
            ><PixelIcon name="terminal" size={13} /> 控制台</button>
            <button
              type="button"
              className={`chat-tool-btn task${showTasks ? ' active' : ''}`}
              onClick={() => setShowTasks(v => !v)}
              aria-pressed={showTasks}
            ><PixelIcon name="tasks" size={13} /> 任务卡</button>
            <label className="sr-only" htmlFor="agent-select">Agent 角色</label>
            <select
              id="agent-select"
              className="chat-agent-select"
              value={agentId}
              onChange={e => selectAgent(e.target.value)}
              title="选择 Agent 角色"
            >
              {(agents.length ? agents : [{ id: 'general', name: '通用助手' }]).map(a => (
                <option key={a.id} value={a.id}>{a.name || a.id}</option>
              ))}
            </select>
          </div>
        </header>

        {showPlugins && (
          <PluginLibrary
            onClose={() => setShowPlugins(false)}
            onInsert={(text) => { setInput(prev => prev + text) }}
          />
        )}

        {showCanvases && (
          <div
            role="dialog"
            aria-modal="true"
            aria-label="Markdown 画布列表"
            style={{
              position: 'fixed', inset: 0, zIndex: 999,
              background: 'rgba(15, 61, 42, 0.32)', display: 'flex', justifyContent: 'center', alignItems: 'center',
              overscrollBehavior: 'contain',
            }}
            onClick={() => setShowCanvases(false)}
          >
            <div
              onClick={e => e.stopPropagation()}
              style={{
                width: 400, maxWidth: '92vw', maxHeight: '70vh', background: '#fff', borderRadius: 8, overflow: 'hidden',
                display: 'flex', flexDirection: 'column', border: '4px solid #0f3d2a', boxShadow: '8px 8px 0 #0f3d2a',
                animation: 'fadeIn .14s ease',
              }}
            >
              <div style={{ padding: '10px 14px', borderBottom: '4px solid #0f3d2a', display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
                <span style={{ fontWeight: 600, fontSize: 14, color: '#0f3d2a' }}>Markdown 画布</span>
                <button
                  type="button"
                  aria-label="关闭画布列表"
                  onClick={() => setShowCanvases(false)}
                  style={{ border: '2px solid #0f3d2a', background: '#fff', fontSize: 14, cursor: 'pointer', color: '#0f3d2a', borderRadius: 4, width: 24, height: 24 }}
                >×</button>
              </div>
              <CanvasList onSelect={id => { setShowCanvases(false); navigate(`/canvas/${id}`) }} />
            </div>
          </div>
        )}

        <main
          className="chat-stream"
          role="log"
          aria-live="polite"
          aria-label="对话消息"
        >
          <div className="chat-stream-inner">
            {isEmpty && (
              <div className="chat-welcome">
                <div className="chat-welcome-mark">
                  <PixelMazeMark size={52} />
                </div>
                <div className="chat-welcome-title">Ariadne AI</div>
                <div className="chat-welcome-sub">循此红线，洞见万卷 · {user?.username || '访客'}</div>
                <div className="chat-suggestions">
                  {SUGGESTIONS.map(s => (
                    <button
                      key={s.title}
                      type="button"
                      className="chat-suggestion"
                      onClick={() => applySuggestion(s.text)}
                    >
                      <span className="chat-suggestion-title">
                        <span className="chat-suggestion-icon" aria-hidden="true"><PixelIcon name={s.icon} size={14} /></span>{s.title}
                      </span>
                      <span className="chat-suggestion-text">{s.text}</span>
                      <span className="chat-suggestion-tag">{s.tag}</span>
                    </button>
                  ))}
                </div>
              </div>
            )}

            {messages.map((m, i) => (
              <MessageRow key={i} role={m.role}>
                <MessageBubble
                  role={m.role}
                  content={m.content}
                  route={m.route}
                  onSave={m.role === 'agent' ? () => handleSaveNote(i, m.content) : null}
                  saved={!!savedNotes[i]}
                />
              </MessageRow>
            ))}

            {thinking && !streaming && (
              <MessageRow role="agent">
                <div
                  className="ariadne-bubble"
                  style={{ ...BUBBLE_BASE, maxWidth: '100%', background: '#fff', color: '#0f3d2a', borderBottomLeftRadius: 3 }}
                >
                  <span style={{ color: '#55665d', fontSize: 13 }}>思考中</span>
                  <span style={blinkStyle} />
                </div>
              </MessageRow>
            )}

            {streaming && (
              <MessageRow role="agent">
                <div
                  className="ariadne-bubble"
                  style={{ ...BUBBLE_BASE, maxWidth: '100%', flex: 1, minWidth: 0, background: '#fff', color: '#0f3d2a', borderBottomLeftRadius: 3 }}
                >
                  {streamingRoute && (
                    <div style={{ display: 'flex', justifyContent: 'flex-end', marginBottom: 6 }}>
                      <RouteBadge route={streamingRoute} />
                    </div>
                  )}
                  <MarkdownEngine content={streaming} variant="chat" />
                  <span style={blinkStyle} />
                </div>
              </MessageRow>
            )}
            <div ref={messagesEnd} />
          </div>
        </main>

        <div className="chat-composer-wrap">
          {mentionQuery !== null && (
            <MentionPicker
              items={mentionPool}
              query={mentionQuery}
              onSelect={handleSelectMention}
              onClose={() => setMentionQuery(null)}
            />
          )}

          <div className="composer-card">
            <div className="composer-meta">
              <label
                className={`composer-toggle${forceLocal ? ' on' : ''}`}
                title="开启后强制使用本地模型，不发送数据到云端"
              >
                <input
                  type="checkbox"
                  checked={forceLocal}
                  onChange={e => toggleForceLocal(e.target.checked)}
                />
                <PixelIcon name="lock" size={12} /> 仅本地
              </label>
              {selectedRefs.map(r => (
                <span key={`${r.type}-${r.id}`} className={`ref-chip ${r.type}`}>
                  <span className="ref-chip-text">@{r.title}</span>
                  <button
                    type="button"
                    className="ref-chip-remove"
                    aria-label={`移除引用 ${r.title}`}
                    onClick={() => setSelectedRefs(prev => prev.filter(x => !(x.id === r.id && x.type === r.type)))}
                  >×</button>
                </span>
              ))}
            </div>

            <div className="composer-input-row">
              <label className="sr-only" htmlFor="chat-input">输入问题</label>
              <textarea
                id="chat-input"
                ref={inputRef}
                className="composer-textarea"
                rows={1}
                placeholder="输入问题… 输入 @ 可引用笔记或文档"
                value={input}
                onChange={handleInputChange}
                onKeyDown={e => {
                  if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing) {
                    e.preventDefault()
                    handleSend()
                  }
                }}
                autoFocus={typeof window !== 'undefined' && window.innerWidth >= 900}
              />
              {sending ? (
                <button
                  type="button"
                  className="composer-send composer-stop"
                  onClick={() => abortRef.current?.abort()}
                >停止</button>
              ) : (
                <button
                  type="button"
                  className="composer-send"
                  onClick={handleSend}
                  disabled={!input.trim()}
                >发送</button>
              )}
            </div>
          </div>

          <div className="composer-hint">
            <span>Enter 发送 · Shift+Enter 换行</span>
            <span>@ 引用笔记 / 文档</span>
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
