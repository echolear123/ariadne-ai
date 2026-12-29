import { useEffect, useState } from 'react'
import { useSearchParams } from 'react-router-dom'
import {
  getSettings, saveSettings, testProvider, triggerIndex, reloadSkills, reindexNotes
} from '../api.js'
import { useFeedback } from '../components/PixelFeedback.jsx'

const TABS = [
  { id: 'providers', label: '模型与供应商' },
  { id: 'agents', label: '多 Agent 角色' },
  { id: 'rag', label: 'RAG 与隐私路由' },
  { id: 'ops', label: '运维与索引' },
]

const INPUT = {
  width: '100%', padding: '7px 10px', border: '3px solid #bce1ce', borderRadius: 6,
  fontSize: 12.5, color: '#0f3d2a', outline: 'none', background: '#fff',
}

const BTN = {
  padding: '5px 14px', fontSize: 12, background: '#fff', color: '#0f3d2a',
  border: '3px solid #0f3d2a', borderRadius: 6, cursor: 'pointer', boxShadow: '2px 2px 0 #0f3d2a',
}

const cardStyle = {
  background: '#fff', border: '3px solid #0f3d2a', boxShadow: '4px 4px 0 #0f3d2a',
  padding: 16, marginBottom: 16, borderRadius: 8,
}

export default function SettingsPage() {
  const { showToast, confirm } = useFeedback()
  const [searchParams, setSearchParams] = useSearchParams()
  const urlTab = searchParams.get('tab')
  const tab = TABS.some(t => t.id === urlTab) ? urlTab : 'providers'
  const [cfg, setCfg] = useState(null)
  const [saving, setSaving] = useState(false)
  const [testing, setTesting] = useState({})

  useEffect(() => {
    load()
  }, [])

  function setTab(id) {
    const next = new URLSearchParams(searchParams)
    next.set('tab', id)
    setSearchParams(next, { replace: true })
  }

  async function load() {
    try {
      setCfg(await getSettings())
    } catch (e) {
      showToast('加载配置失败: ' + e.message, 'error')
    }
  }

  async function save(nextCfg = cfg) {
    if (!nextCfg || saving) return
    setSaving(true)
    try {
      const saved = await saveSettings(nextCfg)
      setCfg(saved)
      showToast('✓ 已保存并热生效')
    } catch (e) {
      showToast('保存失败: ' + e.message, 'error')
    }
    setSaving(false)
  }

  async function testConn(id, provider) {
    setTesting(prev => ({ ...prev, [id]: true }))
    try {
      const res = await testProvider({ ...provider, id })
      showToast(res.ok ? `✓ ${provider.name} 连接正常` : `✗ ${provider.name}: ${res.msg}`, res.ok ? 'info' : 'error')
    } catch (e) {
      showToast(`✗ ${provider.name}: ${e.message}`, 'error')
    }
    setTesting(prev => ({ ...prev, [id]: false }))
  }

  function updateProvider(id, patch) {
    setCfg(c => ({ ...c, providers: { ...c.providers, [id]: { ...c.providers[id], ...patch } } }))
  }

  function addProvider() {
    const id = `provider_${Date.now().toString(36)}`
    setCfg(c => ({
      ...c,
      providers: {
        ...c.providers,
        [id]: {
          name: '新供应商', base_url: 'https://api.openai.com/v1',
          api_key: '', model: 'gpt-4o-mini', is_local: false,
        },
      },
    }))
  }

  async function removeProvider(id) {
    if (Object.keys(cfg.providers).length <= 1) {
      showToast('至少保留一个模型供应商', 'warn')
      return
    }
    if (!(await confirm(`删除供应商「${cfg.providers[id]?.name || id}」？引用它的 Agent 会回退到默认供应商。`))) return
    setCfg(c => {
      const nextProviders = { ...c.providers }
      delete nextProviders[id]
      const fallback = Object.keys(nextProviders)[0]
      const routing = { ...c.routing }
      for (const key of ['default_provider', 'privacy_provider', 'lightweight_provider']) {
        if (routing[key] === id) routing[key] = fallback
      }
      const agents = (c.agents || []).map(a => a.provider === id ? { ...a, provider: fallback } : a)
      return { ...c, providers: nextProviders, routing, agents }
    })
  }

  function updateAgent(index, patch) {
    setCfg(c => ({
      ...c,
      agents: c.agents.map((a, i) => i === index ? { ...a, ...patch } : a),
    }))
  }

  function addAgent() {
    const id = `agent_${Date.now().toString(36)}`
    setCfg(c => ({
      ...c,
      agents: [
        ...(c.agents || []),
        {
          id, name: '新角色', provider: c.routing?.default_provider || Object.keys(c.providers || {})[0],
          system_prompt: '你是一个乐于助人的知识助手。', tools: ['rag'],
        },
      ],
    }))
  }

  async function removeAgent(index) {
    const agent = cfg.agents[index]
    if ((cfg.agents || []).length <= 1) {
      showToast('至少保留一个 Agent 角色', 'warn')
      return
    }
    if (!(await confirm(`删除角色「${agent.name}」？`))) return
    setCfg(c => ({ ...c, agents: c.agents.filter((_, i) => i !== index) }))
  }

  function updateRouting(patch) {
    setCfg(c => ({ ...c, routing: { ...c.routing, ...patch } }))
  }

  function updateRag(patch) {
    setCfg(c => ({ ...c, rag: { ...c.rag, ...patch } }))
  }

  async function runOp(label, fn) {
    try {
      await fn()
      showToast(`✓ ${label}完成`)
    } catch (e) {
      showToast(`${label}失败: ${e.message}`, 'error')
    }
  }

  if (!cfg) {
    return (
      <div style={{ height: '100%', display: 'flex', alignItems: 'center', justifyContent: 'center', background: '#eaf6f0', color: '#0f3d2a' }}>
        加载配置中…
      </div>
    )
  }

  const providerIds = Object.keys(cfg.providers || {})

  return (
    <div className="settings-page" style={{ height: '100%', display: 'flex', flexDirection: 'column', background: '#eaf6f0' }}>
      <div className="settings-header" style={{
        padding: '12px 20px', background: '#fff', borderBottom: '4px solid #0f3d2a',
        display: 'flex', gap: 10, alignItems: 'center', flexWrap: 'wrap',
      }}>
        <h1 style={{ color: '#0f3d2a', fontSize: 18, margin: 0, marginRight: 4 }}>系统设置</h1>
        <span style={{ fontSize: 11, color: '#55665d' }}>运行时配置 · 保存后立即生效</span>
        <div role="tablist" aria-label="设置分类" style={{ display: 'flex', gap: 8, flexWrap: 'wrap' }}>
          {TABS.map(t => (
            <button
              key={t.id}
              type="button"
              role="tab"
              id={`settings-tab-${t.id}`}
              aria-selected={tab === t.id}
              aria-controls={`settings-panel-${t.id}`}
              onClick={() => setTab(t.id)}
              style={{
                ...BTN,
                boxShadow: tab === t.id ? 'none' : '2px 2px 0 #0f3d2a',
                background: tab === t.id ? '#c3ebd5' : '#fff',
                fontWeight: tab === t.id ? 700 : 400,
                transform: tab === t.id ? 'translate(2px, 2px)' : 'none',
              }}
            >{t.label}</button>
          ))}
        </div>
        <button
          onClick={() => save()}
          disabled={saving}
          style={{ ...BTN, marginLeft: 'auto', background: '#476aed', color: '#fff' }}
        >{saving ? '保存中...' : '保存并热生效'}</button>
      </div>

      <div
        className="settings-content"
        role="tabpanel"
        id={`settings-panel-${tab}`}
        aria-labelledby={`settings-tab-${tab}`}
        style={{ flex: 1, overflowY: 'auto', padding: 20 }}
      >
        <div style={{ maxWidth: 960, margin: '0 auto' }}>

          {tab === 'providers' && (
            <>
              {Object.entries(cfg.providers || {}).map(([id, p]) => (
                <div key={id} style={cardStyle}>
                  <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: 10, gap: 10, flexWrap: 'wrap' }}>
                    <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
                      <strong style={{ color: '#0f3d2a' }}>{p.name} {p.is_local ? '🔒 本地' : '🌐 云端'}</strong>
                      <span style={{ fontSize: 10.5, color: '#777', border: '1px solid #bce1ce', borderRadius: 4, padding: '1px 5px' }}>{id}</span>
                    </div>
                    <div style={{ display: 'flex', gap: 8 }}>
                      <button
                        style={{ ...BTN, padding: '3px 10px', fontSize: 11 }}
                        disabled={!!testing[id]}
                        onClick={() => testConn(id, p)}
                      >{testing[id] ? '测试中...' : '测试连通性'}</button>
                      <button
                        style={{ ...BTN, padding: '3px 10px', fontSize: 11, background: '#fee2e2', color: '#dc2626' }}
                        onClick={() => removeProvider(id)}
                      >删除</button>
                    </div>
                  </div>
                  <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: 10 }}>
                    <label style={{ fontSize: 11, color: '#555' }}>
                      名称
                      <input style={INPUT} value={p.name || ''} onChange={e => updateProvider(id, { name: e.target.value })} />
                    </label>
                    <label style={{ fontSize: 11, color: '#555' }}>
                      模型名 (Model)
                      <input style={INPUT} value={p.model || ''} onChange={e => updateProvider(id, { model: e.target.value })} />
                    </label>
                    <label style={{ fontSize: 11, color: '#555', gridColumn: '1 / -1' }}>
                      Base URL
                      <input style={INPUT} value={p.base_url || ''} placeholder="https://api.siliconflow.cn/v1" onChange={e => updateProvider(id, { base_url: e.target.value })} />
                    </label>
                    <label style={{ fontSize: 11, color: '#555', gridColumn: '1 / -1' }}>
                      API Key（脱敏显示，修改时整体替换；回车不保存请点右上角保存）
                      <input style={INPUT} value={p.api_key || ''} placeholder="sk-..." autoComplete="off" onChange={e => updateProvider(id, { api_key: e.target.value })} />
                    </label>
                    <label style={{ fontSize: 11, color: '#555', display: 'flex', alignItems: 'center', gap: 6 }}>
                      <input type="checkbox" checked={!!p.is_local} onChange={e => updateProvider(id, { is_local: e.target.checked })} />
                      本地模型（用于隐私路由 / 徽章显示）
                    </label>
                  </div>
                </div>
              ))}
              <button style={{ ...BTN, background: '#178351', color: '#fff' }} onClick={addProvider}>+ 新增供应商</button>
            </>
          )}

          {tab === 'agents' && (
            <>
              {(cfg.agents || []).map((a, index) => (
                <div key={a.id || index} style={cardStyle}>
                  <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: 10 }}>
                    <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
                      <strong style={{ color: '#0f3d2a' }}>{a.name || a.id}</strong>
                      <span style={{ fontSize: 10.5, color: '#777', border: '1px solid #bce1ce', borderRadius: 4, padding: '1px 5px' }}>{a.id}</span>
                    </div>
                    <button
                      style={{ ...BTN, padding: '3px 10px', fontSize: 11, background: '#fee2e2', color: '#dc2626' }}
                      onClick={() => removeAgent(index)}
                    >删除</button>
                  </div>
                  <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: 10 }}>
                    <label style={{ fontSize: 11, color: '#555' }}>
                      角色名称
                      <input style={INPUT} value={a.name || ''} onChange={e => updateAgent(index, { name: e.target.value })} />
                    </label>
                    <label style={{ fontSize: 11, color: '#555' }}>
                      绑定供应商
                      <select
                        style={INPUT}
                        value={a.provider || providerIds[0]}
                        onChange={e => updateAgent(index, { provider: e.target.value })}
                      >
                        {providerIds.map(pid => (
                          <option key={pid} value={pid}>
                            {cfg.providers[pid]?.name || pid}{cfg.providers[pid]?.is_local ? ' 🔒' : ''}
                          </option>
                        ))}
                      </select>
                    </label>
                    <label style={{ fontSize: 11, color: '#555', gridColumn: '1 / -1' }}>
                      System Prompt
                      <textarea
                        rows={3}
                        style={{ ...INPUT, resize: 'vertical', lineHeight: 1.6 }}
                        value={a.system_prompt || ''}
                        onChange={e => updateAgent(index, { system_prompt: e.target.value })}
                      />
                    </label>
                    <label style={{ fontSize: 11, color: '#555', gridColumn: '1 / -1' }}>
                      工具（逗号分隔，例如 rag, notes, terminal）
                      <input
                        style={INPUT}
                        value={(a.tools || []).join(', ')}
                        onChange={e => updateAgent(index, {
                          tools: e.target.value.split(/[,，]/).map(s => s.trim()).filter(Boolean),
                        })}
                      />
                    </label>
                  </div>
                </div>
              ))}
              <button style={{ ...BTN, background: '#178351', color: '#fff' }} onClick={addAgent}>+ 新增 Agent 角色</button>
            </>
          )}

          {tab === 'rag' && (
            <>
              <div style={cardStyle}>
                <div style={{ fontWeight: 700, color: '#0f3d2a', marginBottom: 12 }}>隐私分级路由</div>
                <label style={{ display: 'flex', alignItems: 'center', gap: 8, fontSize: 12.5, color: '#0f3d2a', marginBottom: 14 }}>
                  <input
                    type="checkbox"
                    checked={!!cfg.routing.auto_detect_sensitive}
                    onChange={e => updateRouting({ auto_detect_sensitive: e.target.checked })}
                  />
                  检测到敏感信息（密钥 / 身份证 / 内网 IP）自动强制切换至本地模型
                </label>
                <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr 1fr', gap: 10 }}>
                  <label style={{ fontSize: 11, color: '#555' }}>
                    默认供应商
                    <select style={INPUT} value={cfg.routing.default_provider || ''} onChange={e => updateRouting({ default_provider: e.target.value })}>
                      {providerIds.map(pid => <option key={pid} value={pid}>{cfg.providers[pid]?.name || pid}</option>)}
                    </select>
                  </label>
                  <label style={{ fontSize: 11, color: '#555' }}>
                    隐私供应商（强制本地）
                    <select style={INPUT} value={cfg.routing.privacy_provider || ''} onChange={e => updateRouting({ privacy_provider: e.target.value })}>
                      {providerIds.map(pid => <option key={pid} value={pid}>{cfg.providers[pid]?.name || pid}</option>)}
                    </select>
                  </label>
                  <label style={{ fontSize: 11, color: '#555' }}>
                    轻量任务供应商
                    <select style={INPUT} value={cfg.routing.lightweight_provider || ''} onChange={e => updateRouting({ lightweight_provider: e.target.value })}>
                      {providerIds.map(pid => <option key={pid} value={pid}>{cfg.providers[pid]?.name || pid}</option>)}
                    </select>
                  </label>
                </div>
              </div>

              <div style={cardStyle}>
                <div style={{ fontWeight: 700, color: '#0f3d2a', marginBottom: 12 }}>RAG 检索参数</div>
                <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: 10 }}>
                  <label style={{ fontSize: 11, color: '#555' }}>
                    检索 Top-K (1-20)
                    <input
                      type="number" min={1} max={20} style={INPUT}
                      value={cfg.rag.top_k}
                      onChange={e => updateRag({ top_k: Math.max(1, Math.min(20, Number(e.target.value) || 1)) })}
                    />
                  </label>
                  <label style={{ fontSize: 11, color: '#555' }}>
                    相似度阈值 (0-1)
                    <input
                      type="number" step={0.05} min={0} max={1} style={INPUT}
                      value={cfg.rag.match_threshold}
                      onChange={e => updateRag({ match_threshold: Math.max(0, Math.min(1, Number(e.target.value) || 0)) })}
                    />
                  </label>
                  <label style={{ fontSize: 12.5, color: '#0f3d2a', display: 'flex', alignItems: 'center', gap: 8 }}>
                    <input
                      type="checkbox"
                      checked={cfg.rag.enable_fast_memory !== false}
                      onChange={e => updateRag({ enable_fast_memory: e.target.checked })}
                    />
                    启用快记忆（Wiki / FAQ / 纠错）
                  </label>
                </div>
              </div>
            </>
          )}

          {tab === 'ops' && (
            <div style={{ display: 'flex', gap: 10, flexWrap: 'wrap' }}>
              <button style={{ ...BTN, background: '#178351', color: '#fff' }} onClick={() => runOp('重建知识库索引', triggerIndex)}>
                重建知识库索引
              </button>
              <button style={{ ...BTN, background: '#476aed', color: '#fff' }} onClick={() => runOp('热重载 Skills', reloadSkills)}>
                热重载 Skills
              </button>
              <button style={BTN} onClick={() => runOp('同步笔记索引', reindexNotes)}>
                同步个人笔记索引
              </button>
              <button style={BTN} onClick={load}>
                重新读取配置
              </button>
            </div>
          )}

        </div>
      </div>
    </div>
  )
}
