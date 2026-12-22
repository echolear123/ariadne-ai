const API_BASE = '/api'

export function authHeaders() {
  const userId = localStorage.getItem('user_id')
  const headers = { 'Content-Type': 'application/json' }
  if (userId) headers['X-User-Id'] = userId
  return headers
}

export async function login(username, password) {
  const res = await fetch(`${API_BASE}/login`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ username, password })
  })
  if (!res.ok) {
    const data = await res.json().catch(() => ({}))
    throw new Error(data.error || '登录失败')
  }
  const data = await res.json()
  localStorage.setItem('user_id', data.user_id)
  localStorage.setItem('username', data.username)
  return data
}

export async function listConversations() {
  const res = await fetch(`${API_BASE}/conversations`, { headers: authHeaders() })
  if (!res.ok) return []
  return res.json()
}

// ============================================================
// 画布 API
// ============================================================

export async function listCanvases() {
  const res = await fetch(`${API_BASE}/canvases`, { headers: authHeaders() })
  if (!res.ok) return []
  return res.json()
}

export async function getCanvas(canvasId) {
  const res = await fetch(`${API_BASE}/canvas/${canvasId}`, { headers: authHeaders() })
  if (!res.ok) return null
  return res.json()
}

export async function createCanvas(title = '新画布') {
  const res = await fetch(`${API_BASE}/canvas`, {
    method: 'POST', headers: authHeaders(), body: JSON.stringify({ title })
  })
  if (!res.ok) return null
  return res.json()
}

export async function deleteCanvas(canvasId) {
  await fetch(`${API_BASE}/canvas/${canvasId}`, { method: 'DELETE', headers: authHeaders() })
}

export async function updateCanvas(canvasId, data) {
  const res = await fetch(`${API_BASE}/canvas/${encodeURIComponent(canvasId)}`, {
    method: 'PUT', headers: authHeaders(), body: JSON.stringify(data)
  })
  if (!res.ok) throw new Error('保存画布失败')
  return res.json()
}

export async function cardAI(canvasId, nodeId, action, instruction = '') {
  const res = await fetch(`${API_BASE}/canvas/${encodeURIComponent(canvasId)}/card/${encodeURIComponent(nodeId)}/ai`, {
    method: 'POST', headers: authHeaders(),
    body: JSON.stringify({ action, instruction })
  })
  const data = await res.json()
  if (!res.ok) throw new Error(data.error || 'AI 操作失败')
  return data
}

// ============================================================
// 统一版本 API (笔记 + 画布)
// ============================================================

function versionPath(targetType, targetId) {
  return `${API_BASE}/versions/${encodeURIComponent(targetType)}/${encodeURIComponent(targetId)}`
}

export async function listVersions(targetType, targetId, limit = 60) {
  const res = await fetch(`${versionPath(targetType, targetId)}?limit=${limit}`, { headers: authHeaders() })
  const data = await res.json()
  if (!res.ok) throw new Error(data.error || '读取版本失败')
  return data
}

export async function getVersionSnapshot(targetType, targetId, commitId) {
  const res = await fetch(`${versionPath(targetType, targetId)}/commits/${encodeURIComponent(commitId)}`, { headers: authHeaders() })
  if (!res.ok) return null
  return res.json()
}

export async function diffVersions(targetType, targetId, fromId = '', toId = '') {
  const params = new URLSearchParams()
  if (fromId) params.set('from', fromId)
  if (toId) params.set('to', toId)
  const res = await fetch(`${versionPath(targetType, targetId)}/diff?${params.toString()}`, { headers: authHeaders() })
  const data = await res.json()
  if (!res.ok) throw new Error(data.error || '对比版本失败')
  return data
}

export async function rollbackVersion(targetType, targetId, commitId) {
  const res = await fetch(`${versionPath(targetType, targetId)}/rollback`, {
    method: 'POST', headers: authHeaders(), body: JSON.stringify({ commit_id: commitId })
  })
  const data = await res.json()
  if (!res.ok) throw new Error(data.error || '回滚失败')
  return data
}

export async function commitVersion(targetType, targetId, message = '手动快照') {
  const res = await fetch(`${versionPath(targetType, targetId)}/commit`, {
    method: 'POST', headers: authHeaders(), body: JSON.stringify({ message })
  })
  const data = await res.json()
  if (!res.ok) throw new Error(data.error || '创建快照失败')
  return data
}

export async function getConversation(conversationId) {
  const res = await fetch(`${API_BASE}/conversation/${conversationId}`, { headers: authHeaders() })
  if (!res.ok) return null
  return res.json()
}

export async function deleteConversation(conversationId) {
  await fetch(`${API_BASE}/conversation/${conversationId}`, { method: 'DELETE', headers: authHeaders() })
}

export async function sendMessage(message, conversationId, onToken, signal, references = [], options = {}) {
  const userId = localStorage.getItem('user_id') || 'default'
  const res = await fetch(`${API_BASE}/chat`, {
    method: 'POST',
    headers: authHeaders(),
    body: JSON.stringify({
      message,
      user_id: userId,
      conversation_id: conversationId || null,
      references: references || [],
      agent_id: options.agent_id || 'general',
      force_local: !!options.force_local,
    }),
    signal
  })

  if (!res.ok) throw new Error(`请求失败: ${res.status}`)

  const reader = res.body.getReader()
  const decoder = new TextDecoder()
  let buffer = ''
  let fullText = ''
  let resultConversationId = null
  let routeMeta = null

  while (true) {
    const { done, value } = await reader.read()
    if (done) break

    buffer += decoder.decode(value, { stream: true })

    // 按完整事件解析
    const parts = buffer.split('\n\n')
    buffer = parts.pop()  // 最后一段可能不完整

    for (const part of parts) {
      const lines = part.split('\n')
      let eventType = ''
      let dataStr = ''

      for (const line of lines) {
        if (line.startsWith('event: ')) eventType = line.slice(7)
        if (line.startsWith('data: ')) dataStr = line.slice(6)
      }

      if (!dataStr) continue

      try {
        const data = JSON.parse(dataStr)
        if (eventType === 'token' && data.text) {
          fullText += data.text
          if (onToken) onToken(data.text)
        } else if (eventType === 'route') {
          routeMeta = data
          if (options.onRoute) options.onRoute(data)
        } else if (eventType === 'done') {
          resultConversationId = data.conversation_id
        }
      } catch {
        // skip unparseable
      }
    }
  }

  return { answer: fullText, conversationId: resultConversationId, routeMeta }
}

// ============================================================
// 插件 API
// ============================================================

export async function listPlugins() {
  const res = await fetch(`${API_BASE}/plugins`, { headers: authHeaders() })
  if (!res.ok) return []
  return res.json()
}

export async function callPlugin(pluginName, toolName, args = {}) {
  const res = await fetch(`${API_BASE}/plugins/${pluginName}/${toolName}`, {
    method: 'POST',
    headers: authHeaders(),
    body: JSON.stringify(args)
  })
  if (!res.ok) return { error: `请求失败: ${res.status}` }
  return res.json()
}

// ============================================================
// 文档管理 API
// ============================================================

export async function uploadDocument(file) {
  const formData = new FormData()
  formData.append('file', file)
  const res = await fetch(`${API_BASE}/upload-document`, {
    method: 'POST',
    headers: { 'X-User-Id': localStorage.getItem('user_id') || 'default' },
    body: formData
  })
  const data = await res.json()
  if (!res.ok) throw new Error(data.error || '上传失败')
  return data
}

export async function listDocuments() {
  const res = await fetch(`${API_BASE}/documents`, { headers: authHeaders() })
  if (!res.ok) return []
  return res.json()
}

export async function deleteDocument(filename) {
  const res = await fetch(`${API_BASE}/document/${encodeURIComponent(filename)}`, {
    method: 'DELETE',
    headers: authHeaders()
  })
  const data = await res.json()
  if (!res.ok) throw new Error(data.error || '删除失败')
  return data
}

export async function updateDocumentNotes(filename, notes) {
  const res = await fetch(`${API_BASE}/document/${encodeURIComponent(filename)}/notes`, {
    method: 'PUT',
    headers: authHeaders(),
    body: JSON.stringify({ notes })
  })
  if (!res.ok) throw new Error('更新备注失败')
  return res.json()
}

export function getDownloadUrl(filename) {
  return `${API_BASE}/document/${encodeURIComponent(filename)}/download`
}

// ============================================================
// 个人笔记 API
// ============================================================

export async function listNotes(query = '', tag = '', folder = '') {
  const params = new URLSearchParams()
  if (query) params.set('q', query)
  if (tag) params.set('tag', tag)
  if (folder) params.set('folder', folder)
  const qs = params.toString()
  const res = await fetch(`${API_BASE}/notes${qs ? `?${qs}` : ''}`, { headers: authHeaders() })
  if (!res.ok) return []
  return res.json()
}

export async function searchNotes(query, tag = '', limit = 20) {
  const params = new URLSearchParams()
  params.set('q', query)
  if (tag) params.set('tag', tag)
  params.set('limit', String(limit))
  const res = await fetch(`${API_BASE}/notes/search?${params.toString()}`, { headers: authHeaders() })
  if (!res.ok) return []
  return res.json()
}

export async function listNoteTags() {
  const res = await fetch(`${API_BASE}/notes/tags`, { headers: authHeaders() })
  if (!res.ok) return []
  return res.json()
}

export async function listNoteVersions(noteId) {
  const res = await fetch(`${API_BASE}/notes/${encodeURIComponent(noteId)}/versions`, { headers: authHeaders() })
  if (!res.ok) return []
  return res.json()
}

export async function getNoteVersion(noteId, version) {
  const res = await fetch(`${API_BASE}/notes/${encodeURIComponent(noteId)}/versions/${encodeURIComponent(version)}`, { headers: authHeaders() })
  if (!res.ok) return null
  return res.json()
}

export async function restoreNoteVersion(noteId, version) {
  const res = await fetch(`${API_BASE}/notes/${encodeURIComponent(noteId)}/restore`, {
    method: 'POST', headers: authHeaders(), body: JSON.stringify({ version })
  })
  const result = await res.json()
  if (!res.ok) throw new Error(result.error || '恢复版本失败')
  return result
}

export async function getNoteRelations(noteId) {
  const res = await fetch(`${API_BASE}/notes/${encodeURIComponent(noteId)}/related`, { headers: authHeaders() })
  if (!res.ok) return { related: [], backlinks: [] }
  return res.json()
}

export async function getNote(noteId) {
  const res = await fetch(`${API_BASE}/notes/${encodeURIComponent(noteId)}`, { headers: authHeaders() })
  if (!res.ok) return null
  return res.json()
}

export async function createNote(data) {
  const res = await fetch(`${API_BASE}/notes`, {
    method: 'POST', headers: authHeaders(), body: JSON.stringify(data)
  })
  const result = await res.json()
  if (!res.ok) throw new Error(result.error || '创建笔记失败')
  return result
}

export async function updateNote(noteId, data) {
  const res = await fetch(`${API_BASE}/notes/${encodeURIComponent(noteId)}`, {
    method: 'PUT', headers: authHeaders(), body: JSON.stringify(data)
  })
  const result = await res.json()
  if (!res.ok) throw new Error(result.error || '更新笔记失败')
  return result
}

export async function deleteNote(noteId) {
  const res = await fetch(`${API_BASE}/notes/${encodeURIComponent(noteId)}`, {
    method: 'DELETE', headers: authHeaders()
  })
  if (!res.ok) throw new Error('删除笔记失败')
  return res.json()
}

export async function saveAnswerAsNote(question, answer) {
  const res = await fetch(`${API_BASE}/notes/from-answer`, {
    method: 'POST', headers: authHeaders(),
    body: JSON.stringify({ question, answer })
  })
  const result = await res.json()
  if (!res.ok) throw new Error(result.error || '保存笔记失败')
  return result
}

export async function reindexNotes() {
  const res = await fetch(`${API_BASE}/notes/reindex`, {
    method: 'POST', headers: authHeaders()
  })
  if (!res.ok) throw new Error('同步笔记索引失败')
  return res.json()
}

// ============================================================
// 向量库管理 API
// ============================================================
export async function listVectorEntries(source = '') {
  const params = source ? `?source=${encodeURIComponent(source)}` : ''
  const res = await fetch(`${API_BASE}/vector-entries${params}`, { headers: authHeaders() })
  if (!res.ok) return { total: 0, entries: [] }
  return res.json()
}

export async function deleteVectorEntry(docId) {
  const res = await fetch(`${API_BASE}/vector-entry/${encodeURIComponent(docId)}`, {
    method: 'DELETE',
    headers: authHeaders()
  })
  const data = await res.json()
  if (!res.ok) throw new Error(data.error || '删除失败')
  return data
}

export async function getVectorStats() {
  const res = await fetch(`${API_BASE}/vector-stats`, { headers: authHeaders() })
  if (!res.ok) return { total_entries: 0, sources: {} }
  return res.json()
}

export async function vectorOptimize() {
  const res = await fetch(`${API_BASE}/vector-optimize`, { method: 'POST', headers: authHeaders() })
  return res.json()
}

// ============================================================
// 优先级任务提醒 API
// ============================================================

export async function listTasks() {
  const res = await fetch(`${API_BASE}/tasks`, { headers: authHeaders() })
  if (!res.ok) return []
  return res.json()
}

export async function createTask(task) {
  const res = await fetch(`${API_BASE}/tasks`, {
    method: 'POST', headers: authHeaders(), body: JSON.stringify(task)
  })
  const data = await res.json()
  if (!res.ok) throw new Error(data.error || '创建任务失败')
  return data
}

export async function updateTask(taskId, patch) {
  const res = await fetch(`${API_BASE}/tasks/${encodeURIComponent(taskId)}`, {
    method: 'PATCH', headers: authHeaders(), body: JSON.stringify(patch)
  })
  const data = await res.json()
  if (!res.ok) throw new Error(data.error || '更新任务失败')
  return data
}

export async function deleteTask(taskId) {
  const res = await fetch(`${API_BASE}/tasks/${encodeURIComponent(taskId)}`, {
    method: 'DELETE', headers: authHeaders()
  })
  if (!res.ok) throw new Error('删除任务失败')
  return res.json()
}

// ============================================================
// 隔离控制台 API
// ============================================================

export async function getTerminalStatus() {
  const res = await fetch(`${API_BASE}/terminal/status`, { headers: authHeaders() })
  if (!res.ok) return { available: false, error: `HTTP ${res.status}` }
  return res.json()
}

export async function sendTerminalInput(data) {
  const res = await fetch(`${API_BASE}/terminal/input`, {
    method: 'POST', headers: authHeaders(), body: JSON.stringify({ data })
  })
  const result = await res.json().catch(() => ({}))
  if (!res.ok) throw new Error(result.error || `终端输入失败: ${res.status}`)
  return result
}

// ============================================================
// 系统设置 / 动态配置 API
// ============================================================

export async function getSettings() {
  const res = await fetch(`${API_BASE}/settings`, { headers: authHeaders() })
  if (!res.ok) throw new Error('读取系统设置失败')
  return res.json()
}

export async function saveSettings(cfg) {
  const res = await fetch(`${API_BASE}/settings`, {
    method: 'PUT', headers: authHeaders(), body: JSON.stringify(cfg)
  })
  const data = await res.json()
  if (!res.ok) throw new Error(data.error || '保存系统设置失败')
  return data
}

export async function testProvider(provider) {
  const res = await fetch(`${API_BASE}/settings/test-provider`, {
    method: 'POST', headers: authHeaders(), body: JSON.stringify(provider)
  })
  const data = await res.json().catch(() => ({ ok: false, msg: `HTTP ${res.status}` }))
  if (!res.ok) throw new Error(data.msg || data.error || '测试失败')
  return data
}

export async function triggerIndex() {
  const res = await fetch(`${API_BASE}/index`, { method: 'POST', headers: authHeaders() })
  if (!res.ok) throw new Error('触发索引失败')
  return res.json()
}

export async function reloadSkills() {
  const res = await fetch(`${API_BASE}/reload`, { method: 'POST', headers: authHeaders() })
  if (!res.ok) throw new Error('热重载 Skills 失败')
  return res.json()
}
