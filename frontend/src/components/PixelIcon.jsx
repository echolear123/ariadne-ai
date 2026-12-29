// 16×16 像素图标集：统一用 crispEdges SVG，替代不同平台渲染不一致的 emoji
const PATHS = {
  chat: (
    <>
      <path fillRule="evenodd" d="M2 2h12v9H8v2H5v-2H2V2zm2 2v5h8V4H4z" />
      <path d="M5 6h2v2H5zM9 6h2v2H9z" />
    </>
  ),
  notes: (
    <>
      <path fillRule="evenodd" d="M3 1h7l3 3v11H3V1zm2 3v9h6V6H8V4H5z" />
      <path d="M6 7h4v1H6zM6 9h4v1H6zM6 11h3v1H6z" />
    </>
  ),
  library: (
    <path d="M2 2h3v12H2zM6 2h3v12H6zM10 3l3-1 3 11-3 1z" />
  ),
  settings: (
    <path fillRule="evenodd" d="M6 1h4v2h2v2h2v4h-2v2h-2v2H6v-2H4v-2H2V5h2V3h2V1zm0 5v4h4V6H6z" />
  ),
  terminal: (
    <>
      <path fillRule="evenodd" d="M1 2h14v12H1V2zm2 2v8h10V4H3z" />
      <path d="M4 6h2v1H4zM6 7h2v1H6zM8 8h2v1H8zM7 10h4v1H7z" />
    </>
  ),
  tasks: (
    <>
      <path fillRule="evenodd" d="M2 2h12v12H2V2zm2 2v8h8V4H4z" />
      <path d="M5 8h2v2H5zM7 6h2v2H7zM9 5h2v2H9z" />
    </>
  ),
  plugin: (
    <path d="M5 1h2v4H5zM9 1h2v4H9zM3 5h10v4H9v2H7v-2H3V5zM6 11h4v2H6z" />
  ),
  canvas: (
    <>
      <path fillRule="evenodd" d="M1 1h14v14H1V1zm2 2v10h10V3H3z" />
      <path d="M4 4h3v3H4zM9 9h3v3H9z" />
    </>
  ),
  spark: (
    <path d="M7 1h2v5h5v2H9v5H7V8H2V6h5V1z" />
  ),
  compare: (
    <>
      <path fillRule="evenodd" d="M1 3h6v10H1V3zm2 2v6h2V5H3zM9 3h6v10H9V3zm2 2v6h2V5h-2z" />
      <path d="M7 7h2v2H7z" />
    </>
  ),
  lock: (
    <path fillRule="evenodd" d="M5 2h6v2h2v3H3V4h2V2zm1 2v2h4V4H6zM2 7h12v7H2V7zm5 2v2H6v2h4v-2H9V9H7z" />
  ),
  book: (
    <>
      <path fillRule="evenodd" d="M1 2h6v12H1V2zm8 0h6v12H9V2zM2 3v10h4V3H2zm8 0v10h4V3h-4z" />
      <path d="M3 5h2v1H3zM3 7h2v1H3zM11 5h2v1h-2zM11 7h2v1h-2z" />
    </>
  ),
  search: (
    <>
      <path fillRule="evenodd" d="M2 2h7v2h2v5h-2v2H2V2zm2 2v5h3V4H4zm5 6h2v2h2v2h-2v-2H9v-2z" />
    </>
  ),
  upload: (
    <path d="M7 1h2v5h3l-4 4-4-4h3V1zM2 11h12v3H2v-3zm2 1v1h8v-1H4z" />
  ),
  trash: (
    <>
      <path d="M5 1h6v2h4v2H1V3h4V1zm1 2h4V2H6v1z" />
      <path fillRule="evenodd" d="M3 5h10l-1 10H4L3 5zm3 2v6h1V7H6zm2 0v6h1V7H8zm2 0v6h1V7h-1z" />
    </>
  ),
  edit: (
    <path d="M10 1l4 4-2 2-4-4 2-2zM7 4l4 4-7 7H1v-3l6-8zm0 3l-4 4v1h1l4-4-1-1z" />
  ),
  grid: (
    <path fillRule="evenodd" d="M2 2h5v5H2V2zm7 0h5v5H9V2zM2 9h5v5H2V9zm7 0h5v5H9V9zM3 3v3h3V3H3zm7 0v3h3V3h-3zM3 10v3h3v-3H3zm7 0v3h3v-3h-3z" />
  ),
  list: (
    <path d="M1 3h2v2H1V3zm4 0h10v2H5V3zM1 7h2v2H1V7zm4 0h10v2H5V7zM1 11h2v2H1v-2zm4 0h10v2H5v-2z" />
  ),
  marker: (
    <path fillRule="evenodd" d="M10 1l4 4-6 6-4 1-1-4 7-7zm1 3l-5 5 1 1 5-5-1-1zM2 12l2 2H2v-2z" />
  ),
}

export function PixelIcon({ name, size = 16, style, ...rest }) {
  const content = PATHS[name]
  if (!content) return null
  return (
    <svg
      width={size}
      height={size}
      viewBox="0 0 16 16"
      shapeRendering="crispEdges"
      fill="currentColor"
      aria-hidden="true"
      focusable="false"
      style={{ display: 'inline-block', flexShrink: 0, verticalAlign: '-0.12em', ...style }}
      {...rest}
    >
      {content}
    </svg>
  )
}

// 像素迷宫 + 红线：Ariadne 主题空状态标识
export function PixelMazeMark({ size = 48 }) {
  return (
    <svg
      width={size}
      height={size}
      viewBox="0 0 32 32"
      shapeRendering="crispEdges"
      role="img"
      aria-label="Ariadne 红线迷宫"
      style={{ display: 'block' }}
    >
      <rect x="2" y="2" width="28" height="28" fill="#fff" stroke="#0f3d2a" strokeWidth="3" />
      <path d="M7 7h10v8H11v6h10v-6h4" fill="none" stroke="#bce1ce" strokeWidth="2" />
      <path d="M6 24h8V17h6v-5h7" fill="none" stroke="#0f3d2a" strokeWidth="2" />
      <path d="M5 9c5 0 7 5 11 5s6 6 11 6" fill="none" stroke="#eb7a7a" strokeWidth="2" />
      <rect x="15" y="13" width="3" height="3" fill="#eb7a7a" />
    </svg>
  )
}
