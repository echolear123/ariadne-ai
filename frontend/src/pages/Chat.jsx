import { useState, useEffect, useRef } from 'react'
import Sidebar from '../components/Sidebar.jsx'
import PluginLibrary from '../components/PluginLibrary.jsx'
import CanvasList from '../components/CanvasList.jsx'
import CanvasPage from './CanvasPage.jsx'
import NotesPage from './NotesPage.jsx'
import MarkdownEngine from '../markdown/MarkdownEngine.jsx'
import { listConversations, getConversation, deleteConversation, sendMessage, saveAnswerAsNote } from '../api.js'

// --- 样式定义 (放在顶层，组件和渲染函数都可引用) ---

const s = {
  layout: { display: 'flex', height: '100vh' },
  main: { flex: 1, display: 'flex', flexDirection: 'column', background: '#eaf6f0' },
  topBar: { padding: '12px 20px', background: '#fff', borderBottom: '4px solid #0f3d2a', display: 'flex', alignItems: 'center', gap: 12 },
  logoutBtn: { marginLeft: 'auto', padding: '4px 12px', fontSize: 12, background: '#fee2e2', color: '#dc2626', border: '3px solid #0f3d2a', borderRadius: 6, cursor: 'pointer', boxShadow: '2px 2px 0px #0f3d2a' },
  chatArea: { flex: 1, overflowY: 'auto', padding: '16px 24px' },
  welcome: { display: 'flex', flexDirection: 'column', alignItems: 'center', justifyContent: 'center', height: '100%' },
  row: { display: 'flex', marginBottom: 12 },
  bubble: { maxWidth: '75%', padding: '10px 14px', borderRadius: 8, border: '3px solid #0f3d2a', boxShadow: '3px 3px 0px #0f3d2a', overflowX: 'auto' },
  inputBar: { padding: '10px 20px', background: '#fff', borderTop: '4px solid #0f3d2a', display: 'flex', gap: 8 },
  textInput: { flex: 1, padding: '12px 14px', border: '3px solid #bce1ce', borderRadius: 6, fontSize: 14, outline: 'none', boxShadow: 'inset 2px 2px 0px #eaf6f0', color: '#0f3d2a' },
  sendBtn: { padding: '12px 24px', background: '#476aed', color: '#fff', border: '3px solid #0f3d2a', borderRadius: 6, cursor: 'pointer', fontSize: 14, fontWeight: 500, boxShadow: '4px 4px 0px #0f3d2a' },
}

const pluginBtn = { padding: '5px 14px', fontSize: 13, background: '#e0e7ff', color: '#3730a3', border: '3px solid #0f3d2a', borderRadius: 6, cursor: 'pointer', boxShadow: '2px 2px 0px #0f3d2a' }
const canvasBtn = { padding: '5px 14px', fontSize: 13, background: '#fef3c7', color: '#92400e', border: '3px solid #0f3d2a', borderRadius: 6, cursor: 'pointer', boxShadow: '2px 2px 0px #0f3d2a' }
const docMgrBtn = { padding: '5px 14px', fontSize: 13, background: '#d1fae5', color: '#065f46', border: '3px solid #0f3d2a', borderRadius: 6, cursor: 'pointer', boxShadow: '2px 2px 0px #0f3d2a' }
const notesBtn = { padding: '5px 14px', fontSize: 13, background: '#fce7f3', color: '#9d174d', border: '3px solid #0f3d2a', borderRadius: 6, cursor: 'pointer', boxShadow: '2px 2px 0px #0f3d2a' }
const saveNoteBtn = { marginTop: 8, padding: '3px 10px', fontSize: 11, background: '#f4f9f4', color: '#0f3d2a', border: '2px solid #0f3d2a', borderRadius: 4, cursor: 'pointer', boxShadow: '1px 1px 0px #0f3d2a' }

// --- 消息气泡组件 ---

function MessageBubble({ role, content, onSave, saved }) {
  if (role === 'user') {
    return (
      <div style={{ ...s.bubble, background: '#476aed', color: '#fff', borderBottomRightRadius: 3 }}>
        <div style={{ whiteSpace: 'pre-wrap', wordBreak: 'break-word', fontSize: 13.5, lineHeight: 1.65 }}>
          {content}
        </div>
      </div>
    )
  }
  return (
    <div style={{ ...s.bubble, background: '#fff', color: '#0f3d2a', borderBottomLeftRadius: 3 }}>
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
  marginLeft: 1, verticalAlign: 'middle', animation: 'blink 1s infinite',
}

export default function Chat({ user, onLogout, onGoToManager }) {
  const [conversations, setConversations] = useState([])
  const [activeId, setActiveId] = useState(null)
  const [messages, setMessages] = useState([])
  const [input, setInput] = useState('')
  const [sending, setSending] = useState(false)
  const [streaming, setStreaming] = useState('')
  const [showPlugins, setShowPlugins] = useState(false)
  const [activeCanvas, setActiveCanvas] = useState(null)
  const [showCanvases, setShowCanvases] = useState(false)
  const [showNotes, setShowNotes] = useState(false)
  const [savedNotes, setSavedNotes] = useState({})
  const messagesEnd = useRef(null)

  useEffect(() => { loadConversations() }, [])
  useEffect(() => { messagesEnd.current?.scrollIntoView({ behavior: 'smooth' }) }, [messages, streaming])

  async function loadConversations() {
    const list = await listConversations()
    setConversations(list)
  }

  async function selectConversation(id) {
    setActiveId(id)
    setMessages([])
    setStreaming('')
    setSavedNotes({})
    const data = await getConversation(id)
    if (data && data.turns) {
      const msgs = []
      for (const t of data.turns) {
        msgs.push({ role: 'user', content: t.query, turnId: t.turn_id })
        msgs.push({ role: 'agent', content: t.answer, turnId: t.turn_id })
      }
      setMessages(msgs)
    }
  }

  function handleNewChat() {
    setActiveId(null)
    setMessages([])
    setStreaming('')
    setSavedNotes({})
  }

  async function handleDelete(id) {
    await deleteConversation(id)
    if (id === activeId) { setActiveId(null); setMessages([]) }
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
    } catch (err) {
      alert('保存笔记失败: ' + err.message)
    }
  }

  async function handleSend() {
    const text = input.trim()
    if (!text || sending) return
    setInput('')
    setSending(true)
    setMessages(prev => [...prev, { role: 'user', content: text }])
    setStreaming('')

    try {
      let streamText = ''
      const { conversationId: cid } = await sendMessage(text, activeId, (token) => {
        streamText += token
        setStreaming(streamText)
      })
      setStreaming('')
      setMessages(prev => [...prev, { role: 'agent', content: streamText }])

      if (!activeId && cid) setActiveId(cid)
      loadConversations()
    } catch (err) {
      setStreaming('')
      setMessages(prev => [...prev, { role: 'agent', content: '请求失败: ' + err.message }])
    }
    setSending(false)
  }

  if (showNotes) {
    return <NotesPage onBack={() => setShowNotes(false)} />
  }

  return (
    <div style={activeCanvas ? { width: '100vw', height: '100vh', overflow: 'hidden' } : s.layout}>
      {activeCanvas ? (
        <CanvasPage canvasId={activeCanvas} onBack={() => setActiveCanvas(null)} />
      ) : (
        <>
          <Sidebar
            conversations={conversations}
            activeId={activeId}
            onSelect={selectConversation}
            onDelete={handleDelete}
            onNew={handleNewChat}
          />
          <div style={s.main}>
            <div style={s.topBar}>
              <span style={{ fontWeight: 600, color: '#0f3d2a', fontSize: 15 }}>Ariadne AI</span>
              <button style={pluginBtn} onClick={() => setShowPlugins(true)}>插件库</button>
              <button style={canvasBtn} onClick={() => setShowCanvases(!showCanvases)}>画布</button>
              <button style={notesBtn} onClick={() => setShowNotes(true)}>我的笔记</button>
              <button style={docMgrBtn} onClick={onGoToManager}>知识库管理</button>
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
              }}>
                <div style={{ width: 400, maxHeight: '70vh', background: '#fff', borderRadius: 8, overflow: 'hidden', display: 'flex', flexDirection: 'column', border: '4px solid #0f3d2a', boxShadow: '8px 8px 0px #0f3d2a' }}>
                  <div style={{ padding: '10px 14px', borderBottom: '4px solid #0f3d2a', display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
                    <span style={{ fontWeight: 600, fontSize: 14, color: '#0f3d2a' }}>Markdown 画布</span>
                    <button onClick={() => setShowCanvases(false)} style={{ border: '2px solid #0f3d2a', background: '#fff', fontSize: 14, cursor: 'pointer', color: '#0f3d2a', borderRadius: 4, width: 24, height: 24 }}>x</button>
                  </div>
                  <CanvasList onSelect={id => { setShowCanvases(false); setActiveCanvas(id) }} />
                </div>
              </div>
            )}
        <div style={s.chatArea}>
          {messages.length === 0 && !streaming && (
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
                onSave={m.role === 'agent' ? () => handleSaveNote(i, m.content) : null}
                saved={!!savedNotes[i]}
              />
            </div>
          ))}
          {streaming && (
            <div style={{ ...s.row, justifyContent: 'flex-start' }}>
              <div style={{ ...s.bubble, background: '#fff', color: '#0f3d2a', borderBottomLeftRadius: 3 }}>
                <MarkdownEngine content={streaming} variant="chat" />
                <span style={blinkStyle} />
              </div>
            </div>
          )}
          <div ref={messagesEnd} />
        </div>
        <div style={s.inputBar}>
          <input
            style={s.textInput}
            placeholder="输入问题..."
            value={input}
            onChange={e => setInput(e.target.value)}
            onKeyDown={e => e.key === 'Enter' && handleSend()}
            disabled={sending}
            autoFocus
          />
          <button style={s.sendBtn} onClick={handleSend} disabled={sending}>
            {sending ? '...' : '发送'}
          </button>
        </div>
      </div>
        </>
      )}
    </div>
  )
}
