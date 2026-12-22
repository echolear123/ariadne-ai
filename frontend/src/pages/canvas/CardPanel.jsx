import { styles, actionBtn } from './canvasStyles'
import MarkdownEngine from '../../markdown/MarkdownEngine.jsx'

const QUICK_ACTIONS = [
  ['expand', '扩写'],
  ['condense', '精简'],
  ['continue', '续写'],
  ['outline', '提炼要点'],
  ['title', '起标题'],
]

// 单卡片面板：Markdown 管理 + AI 提问/改写
export default function CardPanel({
  selectedNode,
  canvas,
  cardDraft,
  setCardDraft,
  cardPreview,
  setCardPreview,
  cardInput,
  setCardInput,
  cardAIState,
  cardNotice,
  onClose,
  onSave,
  onDuplicate,
  onCopy,
  onExport,
  onSaveAsNote,
  onDelete,
  onRunAI,
  onAsk,
  onEditAI,
  onApply,
  onAppend,
}) {
  const node = canvas.nodes.find(n => n.id === selectedNode)
  if (!node || node.type === 'image') return null

  return (
    <div style={styles.cardPanel}>
      <div style={styles.cardPanelHead}>
        <span style={{ fontWeight: 600, fontSize: 13 }}>卡片详情</span>
        <span style={{ fontSize: 10.5, color: '#555' }}>Markdown</span>
        <button onClick={onClose} style={{ ...actionBtn, marginLeft: 'auto' }}>✕</button>
      </div>
      <div style={styles.cardPanelBody}>
        <div style={styles.cardFieldLabel}>标题</div>
        <input
          style={styles.cardTitleInput}
          value={cardDraft.title}
          onChange={e => setCardDraft(d => ({ ...d, title: e.target.value }))}
        />

        <div style={styles.cardFieldRow}>
          <span style={styles.cardFieldLabel}>Markdown 内容</span>
          <button style={{ ...actionBtn, padding: '2px 8px' }} onClick={() => setCardPreview(p => !p)}>
            {cardPreview ? '编辑源码' : '预览'}
          </button>
        </div>
        {cardPreview ? (
          <div style={styles.cardPreviewBox}>
            <MarkdownEngine content={cardDraft.content} variant="card" emptyText="空卡片，点「编辑源码」开始写" />
          </div>
        ) : (
          <textarea
            style={styles.cardTextarea}
            value={cardDraft.content}
            onChange={e => setCardDraft(d => ({ ...d, content: e.target.value }))}
          />
        )}

        <div style={styles.cardBtnRow}>
          <button onClick={onSave} style={{ ...actionBtn, background: '#059669', color: '#fff', padding: '5px 12px' }}>保存</button>
          <button onClick={onDuplicate} style={actionBtn}>复制卡片</button>
          <button onClick={onCopy} style={actionBtn}>复制 MD</button>
          <button onClick={onExport} style={actionBtn}>导出 .md</button>
          <button onClick={onSaveAsNote} style={actionBtn}>存为笔记</button>
          <button onClick={onDelete} style={{ ...actionBtn, color: '#dc2626' }}>删除</button>
        </div>
        {cardNotice && <div style={styles.cardNotice}>{cardNotice}</div>}

        <div style={styles.cardAISection}>
          <div style={styles.cardAITitle}>AI 操作这张卡片</div>
          <div style={styles.cardChipRow}>
            {QUICK_ACTIONS.map(([action, label]) => (
              <button key={action} style={styles.cardChip} onClick={() => onRunAI(action)}>{label}</button>
            ))}
          </div>
          <textarea
            style={styles.cardAIInput}
            placeholder="针对这张卡片提问，或写修改指令：比如「改成三个要点」「补一个例子」"
            value={cardInput}
            onChange={e => setCardInput(e.target.value)}
          />
          <div style={{ display: 'flex', gap: 6 }}>
            <button onClick={onAsk} style={{ ...actionBtn, background: '#4f46e5', color: '#fff', padding: '5px 14px' }}>提问</button>
            <button onClick={onEditAI} style={{ ...actionBtn, background: '#178351', color: '#fff', padding: '5px 14px' }}>让 AI 修改</button>
          </div>

          {cardAIState?.loading && <div style={styles.cardNotice}>AI 生成中...</div>}
          {cardAIState?.error && <div style={{ ...styles.cardNotice, color: '#dc2626' }}>{cardAIState.error}</div>}
          {cardAIState?.content && (
            <div style={styles.cardAIResult}>
              <MarkdownEngine content={cardAIState.content} variant="card" />
              <div style={styles.cardBtnRow}>
                {cardAIState.action === 'ask' ? (
                  <>
                    <button onClick={onAppend} style={{ ...actionBtn, background: '#178351', color: '#fff' }}>作为卡片段落</button>
                    <button onClick={() => navigator.clipboard.writeText(cardAIState.content)} style={actionBtn}>复制回答</button>
                  </>
                ) : cardAIState.action === 'title' ? (
                  <>
                    <button onClick={() => onApply('replace')} style={{ ...actionBtn, background: '#059669', color: '#fff' }}>应用为标题</button>
                    <button onClick={() => navigator.clipboard.writeText(cardAIState.content)} style={actionBtn}>复制</button>
                  </>
                ) : (
                  <>
                    <button onClick={() => onApply('replace')} style={{ ...actionBtn, background: '#059669', color: '#fff' }}>替换卡片</button>
                    <button onClick={() => onApply('append')} style={actionBtn}>追加到卡片</button>
                    <button onClick={() => navigator.clipboard.writeText(cardAIState.content)} style={actionBtn}>复制</button>
                  </>
                )}
              </div>
            </div>
          )}
        </div>
      </div>
    </div>
  )
}
