import { useEffect, useRef, useState } from 'react'
import { sendTerminalInput, createNote, authHeaders } from '../api.js'
import { useFeedback } from './PixelFeedback.jsx'

// 像素风可折叠终端抽屉：xterm 按需动态加载，避免拖慢首屏
export default function TerminalDrawer({ open, onClose }) {
  const { showToast } = useFeedback()
  const containerRef = useRef(null)
  const logRef = useRef('')
  const termRef = useRef(null)
  const [status, setStatus] = useState('idle') // idle | connecting | connected | error
  const [error, setError] = useState('')

  async function saveLogAsNote() {
    const text = logRef.current.trim()
    if (!text) {
      showToast('暂无终端日志', 'warn')
      return
    }
    try {
      const now = new Date().toLocaleString()
      await createNote({
        title: `终端日志 ${now}`,
        content: '```text\n' + text.replace(/```/g, "'''") + '\n```',
        tags: ['终端日志'],
      })
      showToast('终端日志已保存为笔记')
    } catch (e) {
      showToast('保存失败: ' + e.message, 'error')
    }
  }

  useEffect(() => {
    if (!open || !containerRef.current) return

    let disposed = false
    let cleanup = () => {}
    setStatus('connecting')
    setError('')

    ;(async () => {
      const [{ Terminal }, { FitAddon }] = await Promise.all([
        import('@xterm/xterm'),
        import('@xterm/addon-fit'),
      ])
      await import('@xterm/xterm/css/xterm.css')
      if (disposed || !containerRef.current) return

      const term = new Terminal({
        fontSize: 13,
        cursorBlink: true,
        fontFamily: 'Consolas, "Cascadia Mono", "Fusion Pixel 10px Monospaced", monospace',
        theme: { background: '#0f2419', foreground: '#6ddb9f', cursor: '#eb7a7a' },
        scrollback: 2000,
      })
      const fit = new FitAddon()
      term.loadAddon(fit)
      term.open(containerRef.current)
      termRef.current = term
      logRef.current = ''

      function refit() {
        try { fit.fit() } catch { /* 容器暂不可见 */ }
      }
      window.addEventListener('resize', refit)
      const fitTimer = setTimeout(refit, 30)

      let closed = false
      const ctrl = new AbortController()

      // 键盘输入 → 后端转发到 PTY
      const dataSub = term.onData((data) => {
        sendTerminalInput(data).catch(err => {
          if (!closed) {
            setStatus('error')
            setError(err.message)
          }
        })
      })

      // SSE 输出流（fetch 解析，支持自定义 header 与中断）
      async function connect() {
        while (!closed) {
          try {
            const res = await fetch('/api/terminal/stream', { headers: authHeaders(), signal: ctrl.signal })
            if (!res.ok || !res.body) throw new Error(`连接失败: HTTP ${res.status}`)
            setStatus('connected')
            const reader = res.body.getReader()
            const decoder = new TextDecoder()
            let buffer = ''
            let fatalError = false

            while (true) {
              const { done, value } = await reader.read()
              if (done) break
              buffer += decoder.decode(value, { stream: true })
              const parts = buffer.split('\n\n')
              buffer = parts.pop()
              for (const part of parts) {
                let ev = 'message'
                let dataStr = ''
                for (const line of part.split('\n')) {
                  if (line.startsWith('event: ')) ev = line.slice(7)
                  else if (line.startsWith('data: ')) dataStr = line.slice(6)
                }
                if (!dataStr) continue
                let payload
                try { payload = JSON.parse(dataStr) } catch { continue }
                if (ev === 'output') {
                  const text = payload.text || ''
                  term.write(text)
                  logRef.current += text
                } else if (ev === 'history') {
                  if (!logRef.current && payload.text) {
                    term.write(payload.text)
                    logRef.current = payload.text
                  }
                } else if (ev === 'error') {
                  const msg = payload.message || '终端不可用'
                  setStatus('error')
                  setError(msg)
                  term.writeln(`\r\n\x1b[31m[终端不可用] ${msg}\x1b[0m`)
                  fatalError = true
                  break
                }
              }
              if (fatalError) break
            }
            if (fatalError) return
          } catch (e) {
            if (closed || e?.name === 'AbortError') return
            setStatus('error')
            setError(e.message || '连接中断')
          }
          if (closed) return
          await new Promise(r => setTimeout(r, 3000))
        }
      }
      connect()

      cleanup = () => {
        closed = true
        ctrl.abort()
        clearTimeout(fitTimer)
        window.removeEventListener('resize', refit)
        try { dataSub.dispose() } catch { /* ignore */ }
        try { term.dispose() } catch { /* ignore */ }
        termRef.current = null
      }
    })().catch(err => {
      if (disposed) return
      setStatus('error')
      setError('终端组件加载失败: ' + (err?.message || err))
    })

    return () => {
      disposed = true
      cleanup()
    }
  }, [open])

  if (!open) return null

  const statusColor = status === 'connected' ? '#178351' : status === 'error' ? '#dc2626' : '#d97706'
  const statusText = status === 'connected' ? '已连接' : status === 'error' ? '不可用' : '连接中…'

  return (
    <div className="terminal-drawer">
      <div style={{
        padding: '8px 12px', background: '#eaf6f0', borderBottom: '3px solid #0f3d2a',
        display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: 8, flexWrap: 'wrap',
      }}>
        <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
          <span style={{ fontWeight: 700, fontSize: 13, color: '#0f3d2a' }}>💻 隔离控制台</span>
          <span style={{
            fontSize: 10, padding: '1px 6px', borderRadius: 99, border: '1.5px solid #0f3d2a',
            background: '#fff', color: statusColor, fontWeight: 600,
          }}>{statusText}</span>
        </div>
        <div style={{ display: 'flex', gap: 6 }}>
          <button type="button" className="pixel-icon-btn" onClick={() => termRef.current?.clear()}>清屏</button>
          <button
            type="button"
            className="pixel-icon-btn"
            style={{ background: '#178351', color: '#fff' }}
            onClick={saveLogAsNote}
          >提取为笔记</button>
          <button type="button" className="pixel-icon-btn" onClick={onClose} aria-label="收起隔离控制台">收起</button>
        </div>
      </div>
      {error && (
        <div role="alert" style={{
          padding: '6px 12px', background: '#fee2e2', borderBottom: '2px solid #dc2626',
          color: '#991b1b', fontSize: 11.5,
        }}>⚠ {error}</div>
      )}
      <div ref={containerRef} style={{ flex: 1, padding: 8, overflow: 'hidden', minHeight: 0 }} />
      <div style={{
        padding: '4px 12px', background: '#0b1c13', borderTop: '2px solid #1d5a3f',
        fontSize: 10.5, color: '#7fbf9c', display: 'flex', justifyContent: 'space-between', gap: 8, flexWrap: 'wrap',
      }}>
        <span>Docker 沙箱 · /workspace 已挂载</span>
        <span>AI 可通过 terminal_read / terminal_exec 协作</span>
      </div>
    </div>
  )
}
