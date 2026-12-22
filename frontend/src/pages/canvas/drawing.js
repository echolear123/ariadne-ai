// 画布绘图/标注工具函数
export const DRAW_COLORS = ['#ef4444', '#f97316', '#eab308', '#22c55e', '#3b82f6', '#8b5cf6', '#ec4899', '#ffffff']
export const STROKE_WIDTHS = [{ label: '细', value: 1.5 }, { label: '中', value: 3 }, { label: '粗', value: 5 }]

// 判断点击坐标是否在某个 drawing 的包围盒内
export function hitTestDrawing(d, cx, cy) {
  const pad = 8
  switch (d.type) {
    case 'rect':
      return cx >= d.x - pad && cx <= d.x + d.width + pad && cy >= d.y - pad && cy <= d.y + d.height + pad
    case 'circle': {
      const ecx = d.x + d.width / 2, ecy = d.y + d.height / 2
      const rx = d.width / 2 + pad, ry = d.height / 2 + pad
      if (rx <= 0 || ry <= 0) return false
      return ((cx - ecx) ** 2) / (rx ** 2) + ((cy - ecy) ** 2) / (ry ** 2) <= 1
    }
    case 'arrow': {
      const dx = d.x2 - d.x1, dy = d.y2 - d.y1
      const len2 = dx * dx + dy * dy
      if (len2 === 0) return Math.hypot(cx - d.x1, cy - d.y1) < pad
      let t = ((cx - d.x1) * dx + (cy - d.y1) * dy) / len2
      t = Math.max(0, Math.min(1, t))
      const px = d.x1 + t * dx, py = d.y1 + t * dy
      return Math.hypot(cx - px, cy - py) < pad + 4
    }
    case 'pen': {
      if (!d.points || d.points.length < 2) return false
      for (let i = 1; i < d.points.length; i++) {
        const p1 = d.points[i - 1], p2 = d.points[i]
        const dx = p2.x - p1.x, dy = p2.y - p1.y
        const len2 = dx * dx + dy * dy
        let t = len2 === 0 ? 0 : ((cx - p1.x) * dx + (cy - p1.y) * dy) / len2
        t = Math.max(0, Math.min(1, t))
        const px = p1.x + t * dx, py = p1.y + t * dy
        if (Math.hypot(cx - px, cy - py) < pad + d.strokeWidth) return true
      }
      return false
    }
    default:
      return false
  }
}

// 获取 drawing 的包围盒中心
export function drawingCenter(d) {
  switch (d.type) {
    case 'rect':
    case 'circle':
      return { x: d.x + d.width / 2, y: d.y + d.height / 2 }
    case 'arrow':
      return { x: (d.x1 + d.x2) / 2, y: (d.y1 + d.y2) / 2 }
    case 'pen': {
      if (!d.points || d.points.length === 0) return { x: 0, y: 0 }
      const sum = d.points.reduce((a, p) => ({ x: a.x + p.x, y: a.y + p.y }), { x: 0, y: 0 })
      return { x: sum.x / d.points.length, y: sum.y / d.points.length }
    }
    default:
      return { x: 0, y: 0 }
  }
}

// 平移 drawing
export function moveDrawing(d, dx, dy) {
  switch (d.type) {
    case 'rect':
    case 'circle':
      return { ...d, x: d.x + dx, y: d.y + dy }
    case 'arrow':
      return { ...d, x1: d.x1 + dx, y1: d.y1 + dy, x2: d.x2 + dx, y2: d.y2 + dy }
    case 'pen':
      return { ...d, points: d.points.map(p => ({ x: p.x + dx, y: p.y + dy })) }
    default:
      return d
  }
}
