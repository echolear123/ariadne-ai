import { useMemo, useState } from 'react'
import { useNavigate } from 'react-router-dom'
import ReactMarkdown from 'react-markdown'
import remarkGfm from 'remark-gfm'
import { parseCalibreUri, buildReaderPath } from '../pages/library/readerReducer.js'
import './markdown.css'

// 递归提取 React children 中的纯文本
function toText(node) {
  if (node == null || node === false) return ''
  if (typeof node === 'string' || typeof node === 'number') return String(node)
  if (Array.isArray(node)) return node.map(toText).join('')
  if (typeof node === 'object' && node.props) return toText(node.props.children)
  return ''
}

function baseSlug(text) {
  const cleaned = String(text || '')
    .trim()
    .toLowerCase()
    .replace(/[`*_~[\](){}<>#!?:;.,，。！？：；、"“”‘’|/\\]/g, '')
    .replace(/\s+/g, '-')
  return cleaned || 'section'
}

function uniqueSlug(text, counts) {
  const base = baseSlug(text)
  const n = counts[base] || 0
  counts[base] = n + 1
  return n === 0 ? base : `${base}-${n}`
}

// 从 Markdown 文本中提取标题，用于目录
export function extractHeadings(markdown) {
  const headings = []
  const counts = {}
  let inFence = false
  const lines = String(markdown || '').split('\n')
  for (const rawLine of lines) {
    if (/^\s*```/.test(rawLine)) {
      inFence = !inFence
      continue
    }
    if (inFence) continue
    const m = /^(#{1,4})\s+(.+?)\s*#*\s*$/.exec(rawLine)
    if (!m) continue
    const text = m[2]
      .replace(/`([^`]+)`/g, '$1')
      .replace(/\*\*([^*]+)\*\*/g, '$1')
      .replace(/\*([^*]+)\*/g, '$1')
      .replace(/\[([^\]]+)\]\([^)]*\)/g, '$1')
      .trim()
    if (!text) continue
    headings.push({ level: m[1].length, text, id: uniqueSlug(text, counts) })
  }
  return headings
}

function CodeBlock({ children }) {
  const [copied, setCopied] = useState(false)
  const codeChild = Array.isArray(children) ? children[0] : children
  const codeClass = codeChild?.props?.className || ''
  const language = (codeClass.match(/language-([\w-]+)/) || [])[1] || ''
  const raw = toText(codeChild?.props?.children ?? '')

  async function copy() {
    try {
      await navigator.clipboard.writeText(raw)
      setCopied(true)
      setTimeout(() => setCopied(false), 1500)
    } catch {
      // 剪贴板不可用时忽略
    }
  }

  return (
    <div className="md-codeblock">
      <div className="md-codebar">
        <span className="md-codelang">{language || 'code'}</span>
        <button type="button" className="md-copybtn" onClick={copy}>{copied ? '已复制' : '复制'}</button>
      </div>
      <pre>{children}</pre>
    </div>
  )
}

/**
 * 统一 Markdown 排版渲染引擎
 *
 * props:
 *   content   Markdown 文本
 *   variant   chat | note | card
 *   toc       是否在顶部显示目录（标题 >= 2 时出现）
 *   anchors   是否给标题加锚点
 *   emptyText 空内容提示
 */
export function MarkdownEngine({
  content,
  variant = 'note',
  toc = false,
  anchors = true,
  className = '',
  emptyText = '',
}) {
  const navigate = useNavigate()
  const text = content == null ? '' : String(content)
  const headings = useMemo(() => (toc ? extractHeadings(text) : []), [text, toc])
  const slugCounts = {}

  const makeHeading = (Tag) => ({ children }) => {
    const plain = toText(children).trim()
    const id = anchors ? uniqueSlug(plain, slugCounts) : undefined
    return (
      <Tag id={id}>
        {children}
        {anchors && id && (
          <a className="md-anchor" href={`#${id}`} aria-label="锚点" onClick={e => e.stopPropagation()}>#</a>
        )}
      </Tag>
    )
  }

  const components = {
    h1: makeHeading('h1'),
    h2: makeHeading('h2'),
    h3: makeHeading('h3'),
    h4: makeHeading('h4'),
    pre: ({ children }) => <CodeBlock>{children}</CodeBlock>,
    code: ({ className: codeClass, children, node, ...props }) => (
      codeClass
        ? <code className={`md-block-code ${codeClass}`} {...props}>{children}</code>
        : <code className="md-inline-code" {...props}>{children}</code>
    ),
    table: ({ children }) => <div className="md-table-wrap"><table>{children}</table></div>,
    a: ({ href, children, node, ...props }) => {
      const calibre = parseCalibreUri(href)
      if (calibre) {
        return (
          <a
            href={buildReaderPath(calibre.bookId, calibre.anchor)}
            className="md-calibre-link"
            title="在 Ariadne Library 阅读器中打开"
            onClick={(e) => {
              e.preventDefault()
              navigate(buildReaderPath(calibre.bookId, calibre.anchor))
            }}
            {...props}
          >{children}</a>
        )
      }
      return (
        <a
          href={href}
          target={href && /^https?:\/\//.test(href) ? '_blank' : undefined}
          rel="noopener noreferrer"
          {...props}
        >{children}</a>
      )
    },
    img: ({ alt, node, ...props }) => <img alt={alt || ''} loading="lazy" {...props} />,
    input: ({ checked, node, ...props }) => <input {...props} type="checkbox" checked={!!checked} disabled readOnly />,
  }

  if (!text.trim() && emptyText) {
    return <div className={`md-engine md-${variant} ${className}`.trim()}><span className="md-empty">{emptyText}</span></div>
  }

  return (
    <div className={`md-engine md-${variant} ${className}`.trim()}>
      {toc && headings.length >= 2 && (
        <nav className="md-toc">
          <div className="md-toc-title">目录</div>
          {headings.map(h => (
            <a key={h.id} href={`#${h.id}`} className={`md-toc-item md-toc-l${h.level}`}>{h.text}</a>
          ))}
        </nav>
      )}
      <ReactMarkdown remarkPlugins={[remarkGfm]} components={components}>
        {text}
      </ReactMarkdown>
    </div>
  )
}

export default MarkdownEngine
