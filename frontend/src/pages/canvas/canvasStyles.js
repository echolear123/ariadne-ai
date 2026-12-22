// 画布页统一样式（像素风）
export const styles = {
  container: { width: '100%', height: '100%', background: '#f4f9f4', display: 'flex', flexDirection: 'column', fontFamily: 'inherit', position: 'relative', overflow: 'hidden' },
  viewport: { width: '100%', height: '100%', overflow: 'hidden', position: 'relative' },
  canvas: { position: 'absolute', top: 0, left: 0, minWidth: 6000, minHeight: 6000 },

  toolbar: {
    display: 'flex', alignItems: 'center', gap: 8, padding: '8px 16px',
    background: '#fff', borderBottom: '4px solid #0f3d2a',
    zIndex: 50,
  },

  toolPalette: {
    position: 'absolute', left: 10, top: 10, zIndex: 60,
    display: 'flex', flexDirection: 'column', gap: 4, padding: 8,
    background: '#fff', borderRadius: 8,
    border: '4px solid #0f3d2a',
    boxShadow: '4px 4px 0px #0f3d2a',
  },

  toolDivider: {
    height: 2, background: '#0f3d2a', margin: '3px 0',
  },

  nodeCard: {
    position: 'absolute',
    width: 320,
    background: '#fff',
    borderRadius: 8,
    border: '4px solid #0f3d2a',
    boxShadow: '6px 6px 0px #0f3d2a',
    overflow: 'hidden',
    display: 'flex', flexDirection: 'column',
  },

  imgCard: {
    position: 'absolute',
    width: 320,
    background: '#fff',
    borderRadius: 8,
    border: '4px solid #0f3d2a',
    boxShadow: '6px 6px 0px #0f3d2a',
    overflow: 'hidden',
    display: 'flex', flexDirection: 'column',
  },

  cardHead: {
    padding: '8px 12px',
    borderBottom: '3px dashed #0f3d2a',
    display: 'flex', justifyContent: 'space-between', alignItems: 'center',
    background: '#fff',
    cursor: 'grab',
    minHeight: 36,
  },
  cardBody: {
    padding: '10px 14px',
    maxHeight: 360,
    overflowY: 'auto',
    flex: 1,
    background: '#fff',
    color: '#0f3d2a',
  },
  titleInput: {
    background: '#fff', border: '3px solid #bce1ce', borderRadius: 4,
    color: '#0f3d2a', fontSize: 14, fontWeight: 600, padding: '2px 4px', outline: 'none', width: '100%',
  },
  mdTextarea: {
    width: '100%', minHeight: 160, background: '#fff', color: '#0f3d2a',
    border: '3px solid #bce1ce', borderRadius: 6, padding: 10, fontSize: 12,
    fontFamily: 'inherit', resize: 'vertical',
    lineHeight: 1.6,
  },

  aiPanel: {
    position: 'absolute', right: 0, top: 0, bottom: 0, width: 340,
    background: '#fff', borderLeft: '4px solid #0f3d2a',
    display: 'flex', flexDirection: 'column', zIndex: 80,
    boxShadow: '-4px 0px 0px rgba(15,61,42,0.1)',
    animation: 'slideInRight .18s ease',
  },
  aiPanelHead: {
    padding: '10px 14px', borderBottom: '4px solid #0f3d2a',
    display: 'flex', alignItems: 'center', gap: 10,
    color: '#0f3d2a',
  },
  aiMessages: { flex: 1, overflowY: 'auto', padding: '12px 14px', background: '#f4f9f4' },
  aiInput: {
    padding: '10px 14px', borderTop: '4px solid #0f3d2a',
    display: 'flex', gap: 8, background: '#fff',
  },
  aiTextInput: {
    flex: 1, padding: '7px 10px', background: '#fff', border: '3px solid #bce1ce',
    borderRadius: 6, color: '#0f3d2a', fontSize: 12, outline: 'none',
    boxShadow: 'inset 2px 2px 0px #eaf6f0',
  },

  cardPanel: {
    position: 'absolute', right: 0, top: 52, bottom: 0, width: 380,
    background: '#fff', borderLeft: '4px solid #0f3d2a', borderTop: '4px solid #0f3d2a',
    display: 'flex', flexDirection: 'column', zIndex: 80,
    boxShadow: '-4px 0px 0px rgba(15,61,42,0.1)',
    animation: 'slideInRight .18s ease',
  },
  cardPanelHead: {
    padding: '10px 14px', borderBottom: '4px solid #0f3d2a',
    display: 'flex', alignItems: 'center', gap: 10,
    color: '#0f3d2a',
  },
  cardPanelBody: {
    flex: 1, overflowY: 'auto', padding: '12px 14px',
    background: '#f4f9f4', display: 'flex', flexDirection: 'column', gap: 6,
  },
  cardFieldLabel: { fontSize: 11, fontWeight: 600, color: '#0f3d2a' },
  cardFieldRow: {
    display: 'flex', alignItems: 'center', justifyContent: 'space-between',
    marginTop: 4,
  },
  cardTitleInput: {
    padding: '7px 10px', background: '#fff', border: '3px solid #bce1ce',
    borderRadius: 6, fontSize: 13, fontWeight: 600, color: '#0f3d2a',
    outline: 'none', width: '100%',
  },
  cardPreviewBox: {
    padding: '10px 12px', background: '#fff', border: '3px solid #bce1ce',
    borderRadius: 6, color: '#0f3d2a', fontSize: 12, lineHeight: 1.7,
    maxHeight: 260, overflowY: 'auto',
  },
  cardTextarea: {
    width: '100%', minHeight: 170, background: '#fff', color: '#0f3d2a',
    border: '3px solid #bce1ce', borderRadius: 6, padding: 10, fontSize: 12,
    fontFamily: 'inherit', resize: 'vertical', lineHeight: 1.6,
  },
  cardBtnRow: { display: 'flex', flexWrap: 'wrap', gap: 6, marginTop: 4 },
  cardNotice: { fontSize: 11, color: '#178351', marginTop: 2 },
  cardAISection: {
    marginTop: 10, paddingTop: 10, borderTop: '3px dashed #bce1ce',
    display: 'flex', flexDirection: 'column', gap: 6,
  },
  cardAITitle: { fontSize: 12, fontWeight: 600, color: '#0f3d2a' },
  cardChipRow: { display: 'flex', flexWrap: 'wrap', gap: 5 },
  cardChip: {
    padding: '3px 9px', fontSize: 10.5, background: '#eaf6f0', color: '#0f3d2a',
    border: '2px solid #0f3d2a', borderRadius: 99, cursor: 'pointer',
  },
  cardAIInput: {
    width: '100%', minHeight: 60, background: '#fff', color: '#0f3d2a',
    border: '3px solid #bce1ce', borderRadius: 6, padding: '7px 10px',
    fontSize: 12, fontFamily: 'inherit', resize: 'vertical',
    boxShadow: 'inset 2px 2px 0px #eaf6f0',
  },
  cardAIResult: {
    marginTop: 4, padding: '10px 12px', background: '#fff',
    border: '3px solid #0f3d2a', borderRadius: 6,
    boxShadow: '3px 3px 0px #0f3d2a',
  },

  shortcuts: {
    position: 'absolute', bottom: 8, left: '50%', transform: 'translateX(-50%)',
    fontSize: 10, color: '#0f3d2a', background: '#fff',
    padding: '4px 14px', borderRadius: 6, pointerEvents: 'none', zIndex: 90,
    border: '2px solid #0f3d2a',
  },

  summaryOverlay: {
    position: 'absolute', top: 0, left: 0, right: 0, bottom: 0,
    background: 'rgba(0,0,0,0.5)', display: 'flex', alignItems: 'center', justifyContent: 'center',
    zIndex: 100,
  },
  summaryModal: {
    width: 560, maxHeight: '70vh', background: '#fff', borderRadius: 12,
    border: '4px solid #0f3d2a', boxShadow: '8px 8px 0px #0f3d2a',
    display: 'flex', flexDirection: 'column', overflow: 'hidden',
  },
  summaryHead: {
    padding: '12px 16px', borderBottom: '4px solid #0f3d2a',
    display: 'flex', alignItems: 'center', gap: 10,
    color: '#0f3d2a',
  },
  summaryContent: {
    padding: '16px 20px', flex: 1, overflowY: 'auto', fontSize: 13, lineHeight: 1.8,
    color: '#0f3d2a',
  },
  summaryFoot: {
    padding: '12px 16px', borderTop: '4px solid #0f3d2a',
    display: 'flex', justifyContent: 'flex-end', gap: 8, background: '#fff',
  },
}

export const tbBtn = { padding: '5px 12px', fontSize: 12, border: '3px solid #0f3d2a', borderRadius: 6, cursor: 'pointer', background: '#476aed', color: '#fff', boxShadow: '2px 2px 0px #0f3d2a' }
export const tbInfo = { color: '#555', fontSize: 11 }
export const actionBtn = { fontSize: 11, padding: '2px 6px', border: '2px solid #0f3d2a', borderRadius: 4, cursor: 'pointer', background: '#fff', color: '#0f3d2a' }
export const toolBtn = { width: 32, height: 32, display: 'flex', alignItems: 'center', justifyContent: 'center', border: '3px solid #0f3d2a', borderRadius: 6, cursor: 'pointer', fontSize: 14, background: '#fff', color: '#0f3d2a', boxShadow: '2px 2px 0px #0f3d2a' }
