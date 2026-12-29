import { NavLink, Outlet } from 'react-router-dom'
import { Suspense } from 'react'
import { PixelIcon } from './PixelIcon.jsx'

const NAV = [
  { to: '/chat', icon: 'chat', label: '对话' },
  { to: '/library', icon: 'book', label: '书库' },
  { to: '/notes', icon: 'notes', label: '笔记' },
  { to: '/documents', icon: 'library', label: '知识库' },
  { to: '/settings', icon: 'settings', label: '设置' },
]

function PageLoading() {
  return (
    <div className="page-loading" role="status" aria-live="polite">
      <div className="page-loading-bar" aria-hidden="true" />
      <span>加载中…</span>
    </div>
  )
}

// 像素工作台外壳：常驻左侧导航栏 + 移动端底部 dock
export default function AppShell({ user, onLogout }) {
  const initial = (user?.username || '用').slice(0, 1).toUpperCase()
  return (
    <div className="app-shell">
      <a className="skip-link" href="#app-main">跳到主要内容</a>
      <aside className="app-rail" aria-label="主导航">
        <div className="app-rail-brand" title="Ariadne AI">
          <span className="app-rail-logo" aria-hidden="true">A</span>
          <span className="app-rail-brandtext">Ariadne</span>
        </div>

        <nav className="app-rail-nav" aria-label="页面导航">
          {NAV.map(item => (
            <NavLink
              key={item.to}
              to={item.to}
              className={({ isActive }) => `app-rail-item${isActive ? ' active' : ''}`}
              aria-label={item.label}
            >
              <span className="app-rail-icon" aria-hidden="true"><PixelIcon name={item.icon} size={18} /></span>
              <span className="app-rail-label">{item.label}</span>
            </NavLink>
          ))}
        </nav>

        <div className="app-rail-foot">
          <div className="app-rail-user" title={`当前用户：${user?.username || ''}`}>
            <span className="app-rail-avatar" aria-hidden="true">{initial}</span>
            <span className="app-rail-user-name">{user?.username}</span>
          </div>
          <button
            type="button"
            className="app-rail-logout"
            onClick={onLogout}
            title="退出登录"
            aria-label="退出登录"
          >
            <span aria-hidden="true">⏻</span>
            <span className="app-rail-logout-text">退出</span>
          </button>
        </div>
      </aside>

      <div className="app-main" id="app-main" tabIndex={-1}>
        <Suspense fallback={<PageLoading />}>
          <Outlet />
        </Suspense>
      </div>
    </div>
  )
}
