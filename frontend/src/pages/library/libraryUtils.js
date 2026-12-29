// 书库页面与阅读器的纯函数工具（可被 node --test 验证）

export const FONT_OPTIONS = [
  { value: 'sans', label: '无衬线' },
  { value: 'serif', label: '衬线' },
  { value: 'pixel', label: '像素' },
]

export const THEME_OPTIONS = [
  { value: 'paper', label: '纸白' },
  { value: 'sepia', label: '护眼' },
  { value: 'night', label: '夜间' },
]

export const READER_FONT_STACKS = {
  sans: '"PingFang SC", "Microsoft YaHei", "Noto Sans CJK SC", system-ui, sans-serif',
  serif: 'Georgia, "Songti SC", "Noto Serif CJK SC", "SimSun", serif',
  pixel: '"Fusion Pixel", monospace',
}

export const DSL_HINTS = [
  'author:刘慈欣 and tag:科幻',
  'series:基地 and rating:>=4',
  'format:EPUB and has:cover',
  'pubdate:>=2024-01-01',
  'isbn:9780306406157',
  'identifier:google:abc123',
  'text:黑暗森林',
  'title:"Three Body"',
]

export const FORMAT_OPTIONS = ['EPUB', 'PDF', 'MOBI', 'AZW3', 'CBZ', 'TXT', 'MD']

export function dslQuote(value) {
  return `"${String(value ?? '').replace(/\\/g, '\\\\').replace(/"/g, '\\"')}"`
}

export function composeLibraryQuery(rawQuery, filters = {}) {
  const raw = String(rawQuery || '').trim()
  const terms = []
  if (filters.author) terms.push(`author:${dslQuote(filters.author)}`)
  if (filters.tag) terms.push(`tag:${dslQuote(filters.tag)}`)
  if (filters.series) terms.push(`series:${dslQuote(filters.series)}`)
  if (filters.format) terms.push(`format:${dslQuote(filters.format)}`)
  if (!raw) return terms.join(' and ')
  if (terms.length === 0) return raw
  return `(${raw}) and ${terms.join(' and ')}`
}

export function splitListInput(value) {
  const seen = new Set()
  const out = []
  for (const part of String(value || '').split(/[,，;；]/)) {
    const item = part.trim()
    if (!item) continue
    const key = item.toLowerCase()
    if (seen.has(key)) continue
    seen.add(key)
    out.push(item)
  }
  return out
}

export function joinListInput(list) {
  return (Array.isArray(list) ? list : []).map(x => String(x).trim()).filter(Boolean).join(', ')
}

export function collectFilterOptions(books = []) {
  const authors = new Set()
  const tags = new Set()
  const series = new Set()
  const formats = new Set()
  for (const book of books || []) {
    for (const a of book.authors || []) { if (a) authors.add(String(a)) }
    for (const t of book.tags || []) { if (t) tags.add(String(t)) }
    if (book.series && book.series.name) series.add(String(book.series.name))
    for (const f of book.formats || []) { if (f) formats.add(String(f).toUpperCase()) }
  }
  const sort = set => Array.from(set).sort((a, b) => a.localeCompare(b, 'zh-Hans-CN'))
  return {
    authors: sort(authors),
    tags: sort(tags),
    series: sort(series),
    formats: sort(formats),
  }
}

export function importStatusMessage(result) {
  const status = result && result.status
  const id = result && result.book_id
  if (status === 'duplicate') return `检测到重复文件（已存在于 #${result.duplicate_of ?? id}）`
  if (status === 'merged') return `已合并到已有书目 #${id}`
  if (status === 'imported') return `已导入新书目 #${id}`
  return `导入完成（${status || 'unknown'}）`
}

export function formFromBookDetail(detail = {}) {
  return {
    title: String(detail.title || ''),
    authors: joinListInput(detail.authors),
    tags: joinListInput(detail.tags),
    seriesName: detail.series && detail.series.name ? String(detail.series.name) : '',
    seriesIndex: detail.series && detail.series.index != null ? String(detail.series.index) : '1',
    publisher: String(detail.publisher || ''),
    pubdate: String(detail.pubdate || '').slice(0, 10),
    language: String(detail.language || ''),
    isbn: String(detail.isbn || ''),
    rating: String(detail.rating || 0),
    comments: String(detail.comments || ''),
  }
}

export function buildPatchFromForm(form = {}) {
  const seriesName = String(form.seriesName || '').trim()
  const idx = Number(form.seriesIndex)
  const rating = Number(form.rating)
  return {
    title: String(form.title || '').trim(),
    authors: splitListInput(form.authors),
    tags: splitListInput(form.tags),
    series: seriesName ? { name: seriesName, index: Number.isFinite(idx) && idx > 0 ? idx : 1 } : null,
    publisher: String(form.publisher || '').trim(),
    pubdate: String(form.pubdate || '').trim() || null,
    language: String(form.language || '').trim(),
    isbn: String(form.isbn || '').trim() || null,
    rating: Number.isFinite(rating) ? Math.min(5, Math.max(0, Math.round(rating))) : 0,
    comments: String(form.comments || '').trim(),
  }
}

export function candidateToFormPatch(candidate = {}) {
  const patch = {}
  if (candidate.title) patch.title = String(candidate.title)
  if (Array.isArray(candidate.authors) && candidate.authors.length) patch.authors = joinListInput(candidate.authors)
  if (Array.isArray(candidate.tags) && candidate.tags.length) patch.tags = joinListInput(candidate.tags)
  if (candidate.publisher) patch.publisher = String(candidate.publisher)
  if (candidate.pubdate) patch.pubdate = String(candidate.pubdate).slice(0, 10)
  if (candidate.language) patch.language = String(candidate.language)
  if (candidate.isbn) patch.isbn = String(candidate.isbn)
  if (candidate.rating) patch.rating = String(candidate.rating)
  return patch
}
