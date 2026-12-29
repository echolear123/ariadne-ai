import { Routes, Route, Navigate } from 'react-router-dom'
import { lazy, Suspense, useState, useEffect } from 'react'
import Login from './pages/Login.jsx'
import Chat from './pages/Chat.jsx'
import AppShell from './components/AppShell.jsx'
import { FeedbackProvider } from './components/PixelFeedback.jsx'

// 路由级懒加载：首屏只加载登录/对话，其余按需加载
const NotesPage = lazy(() => import('./pages/NotesPage.jsx'))
const CanvasPage = lazy(() => import('./pages/CanvasPage.jsx'))
const DocumentManager = lazy(() => import('./pages/DocumentManager.jsx'))
const SettingsPage = lazy(() => import('./pages/SettingsPage.jsx'))
const LibraryPage = lazy(() => import('./pages/LibraryPage.jsx'))
const ReaderPage = lazy(() => import('./pages/ReaderPage.jsx'))

// 全局像素风格 CSS
const GLOBAL_CSS = `
  * { box-sizing: border-box; }
  :root {
    --bg: #eaf6f0;
    --bg-alt: #f4f9f4;
    --card-bg: #ffffff;
    --green-dark: #0f3d2a;
    --green-mid: #208a5e;
    --green-light: #bce1ce;
    --green-bright: #6ddb9f;
    --green-btn: #178351;
    --blue-btn: #476aed;
    --red-accent: #eb7a7a;
    --text: #0f3d2a;
    --text-secondary: #555;
    --border-sm: 3px solid #0f3d2a;
    --border-md: 4px solid #0f3d2a;
    --shadow-sm: 3px 3px 0px #0f3d2a;
    --shadow-md: 4px 4px 0px #0f3d2a;
    --shadow-lg: 6px 6px 0px #0f3d2a;
  }
  html, body, #root { height: 100%; }
  ::-webkit-scrollbar { width: 6px; }
  ::-webkit-scrollbar-track { background: var(--bg); }
  ::-webkit-scrollbar-thumb { background: var(--green-dark); border-radius: 3px; }
  input, textarea, button { font-family: inherit; }

  /* 全局交互顺滑：过渡、按压反馈、焦点态 */
  html { scroll-behavior: smooth; }
  button {
    transition: transform .12s ease, box-shadow .12s ease, background-color .15s ease, color .15s ease, opacity .15s ease, filter .12s ease;
  }
  button:hover:not(:disabled) { filter: brightness(1.03); }
  button:active:not(:disabled) { transform: translate(2px, 2px); box-shadow: 0 0 0 transparent !important; }
  button:disabled { opacity: .55; cursor: not-allowed; }
  input, textarea {
    transition: border-color .15s ease, box-shadow .15s ease;
  }
  input:focus, textarea:focus { border-color: #178351 !important; }
  input:focus-visible, textarea:focus-visible, button:focus-visible {
    outline: 2px solid #476aed;
    outline-offset: 1px;
  }

  @keyframes fadeIn { from { opacity: 0; } to { opacity: 1; } }
  @keyframes slideInRight { from { transform: translateX(18px); opacity: .35; } to { transform: none; opacity: 1; } }
  @keyframes slideInLeft { from { transform: translateX(-14px); opacity: .45; } to { transform: none; opacity: 1; } }
  @keyframes blink { 0%, 45% { opacity: 1; } 50%, 100% { opacity: 0; } }

  /* 窄屏响应式（气泡宽度） */
  @media (max-width: 900px) {
    .ariadne-bubble { max-width: 92% !important; }
  }
`

export default function App() {
  const [user, setUser] = useState(null)

  useEffect(() => {
    const uid = localStorage.getItem('user_id')
    const uname = localStorage.getItem('username')
    if (uid && uname) setUser({ user_id: uid, username: uname })
  }, [])

  function handleLogin(userData) {
    setUser(userData)
  }

  function handleLogout() {
    localStorage.removeItem('user_id')
    localStorage.removeItem('username')
    setUser(null)
  }

  if (!user) {
    return (
      <FeedbackProvider>
        <style>{GLOBAL_CSS}</style>
        <Login onLogin={handleLogin} />
      </FeedbackProvider>
    )
  }

  return (
    <FeedbackProvider>
      <style>{GLOBAL_CSS}</style>
      <Routes>
        <Route path="/" element={<Navigate to="/chat" replace />} />
        <Route element={<AppShell user={user} onLogout={handleLogout} />}>
          <Route path="/chat/:conversationId?" element={<Chat user={user} />} />
          <Route path="/library" element={<LibraryPage />} />
          <Route path="/library/read/:bookId" element={<ReaderPage />} />
          <Route path="/notes/:noteId?" element={<NotesPage />} />
          <Route path="/documents" element={<DocumentManager />} />
          <Route path="/settings" element={<SettingsPage />} />
        </Route>
        <Route
          path="/canvas/:canvasId"
          element={
            <Suspense fallback={<div className="page-loading" role="status">加载画布中…</div>}>
              <CanvasPage />
            </Suspense>
          }
        />
        <Route path="*" element={<Navigate to="/chat" replace />} />
      </Routes>
    </FeedbackProvider>
  )
}
