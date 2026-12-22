import { createContext, useCallback, useContext, useEffect, useRef, useState } from 'react'

const FeedbackCtx = createContext(null)

const TOAST_STYLE = {
  position: 'fixed', top: 20, left: '50%', transform: 'translateX(-50%)', zIndex: 2000,
  padding: '9px 18px', border: '3px solid #0f3d2a', boxShadow: '4px 4px 0 #0f3d2a',
  borderRadius: 6, fontSize: 13, fontWeight: 600, maxWidth: '80vw',
  animation: 'fadeIn .16s ease', wordBreak: 'break-word',
}

const BTN = {
  padding: '5px 14px', fontSize: 12, border: '3px solid #0f3d2a', borderRadius: 5,
  cursor: 'pointer', background: '#fff', color: '#0f3d2a', boxShadow: '2px 2px 0 #0f3d2a',
}

export function FeedbackProvider({ children }) {
  const [toast, setToast] = useState(null) // { msg, type }
  const [modal, setModal] = useState(null) // { mode, title, resolve }
  const [promptVal, setPromptVal] = useState('')
  const toastTimer = useRef(null)

  const showToast = useCallback((msg, type = 'info') => {
    if (toastTimer.current) clearTimeout(toastTimer.current)
    setToast({ msg: String(msg ?? ''), type })
    toastTimer.current = setTimeout(() => setToast(null), 2600)
  }, [])

  const confirm = useCallback((title) => new Promise(resolve => {
    setModal({ mode: 'confirm', title: String(title ?? ''), resolve })
  }), [])

  const prompt = useCallback((title, defaultValue = '') => {
    setPromptVal(defaultValue)
    return new Promise(resolve => {
      setModal({ mode: 'prompt', title: String(title ?? ''), resolve })
    })
  }, [])

  const closeModal = useCallback((result) => {
    setModal(prev => {
      if (prev) prev.resolve(result)
      return null
    })
  }, [])

  useEffect(() => {
    if (!modal) return
    function onKey(e) {
      if (e.key === 'Escape') closeModal(modal.mode === 'prompt' ? null : false)
      if (e.key === 'Enter' && modal.mode === 'prompt' && document.activeElement?.tagName === 'INPUT') {
        e.preventDefault()
        closeModal(promptVal)
      }
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [modal, promptVal, closeModal])

  const bg = toast
    ? toast.type === 'error' ? '#fee2e2' : toast.type === 'warn' ? '#fef3c7' : '#d1fae5'
    : '#fff'

  return (
    <FeedbackCtx.Provider value={{ showToast, confirm, prompt }}>
      {children}

      {toast && (
        <div style={{ ...TOAST_STYLE, background: bg }} role="status">
          {toast.msg}
        </div>
      )}

      {modal && (
        <div
          style={{
            position: 'fixed', inset: 0, background: 'rgba(15, 61, 42, 0.35)',
            zIndex: 2000, display: 'grid', placeItems: 'center', animation: 'fadeIn .14s ease',
          }}
          onClick={() => closeModal(modal.mode === 'prompt' ? null : false)}
        >
          <div
            onClick={e => e.stopPropagation()}
            style={{
              width: 360, maxWidth: '90vw', padding: 18, background: '#fff',
              border: '4px solid #0f3d2a', boxShadow: '6px 6px 0 #0f3d2a', borderRadius: 8,
              animation: 'slideInLeft .16s ease',
            }}
          >
            <div style={{ fontWeight: 600, fontSize: 14, color: '#0f3d2a', marginBottom: 12, lineHeight: 1.6 }}>
              {modal.title}
            </div>
            {modal.mode === 'prompt' && (
              <input
                value={promptVal}
                onChange={e => setPromptVal(e.target.value)}
                autoFocus
                style={{
                  width: '100%', padding: '8px 10px', border: '3px solid #bce1ce',
                  borderRadius: 5, fontSize: 13, color: '#0f3d2a', marginBottom: 12, outline: 'none',
                }}
              />
            )}
            <div style={{ display: 'flex', justifyContent: 'flex-end', gap: 8 }}>
              <button
                type="button"
                style={BTN}
                onClick={() => closeModal(modal.mode === 'prompt' ? null : false)}
              >取消</button>
              <button
                type="button"
                style={{ ...BTN, background: modal.mode === 'confirm' ? '#dc2626' : '#476aed', color: '#fff' }}
                onClick={() => closeModal(modal.mode === 'prompt' ? promptVal : true)}
              >确定</button>
            </div>
          </div>
        </div>
      )}
    </FeedbackCtx.Provider>
  )
}

export function useFeedback() {
  const ctx = useContext(FeedbackCtx)
  if (!ctx) throw new Error('useFeedback must be used within FeedbackProvider')
  return ctx
}
