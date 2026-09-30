/**
 * 编排模式标签(P2 需求6)。
 *
 * 最初从已删除的 RoomDetailView.vue 移植而来;供 ChatView
 * 群聊头部等处复用。DSN_27 §4.9:房间头部只读展示编排模式,一期不支持
 * 热切换。
 */
import type { ChatOrchestrationMode } from '@/types'

/** ChatOrchestrationMode → 中文标签(与 Go 端字符串值对齐,DSN §4.3/§4.8.4)。 */
export const MODE_LABELS: Record<ChatOrchestrationMode, string> = {
  freeform: '自由涌现',
  sequential: '严格链式',
  concurrent: '并发扇出',
  handoff: '社交转交',
  groupchat: '编排主导',
}

/**
 * 编排模式 → 展示标签。
 *   - 已知 mode → 中文标签;
 *   - 未知 mode → 原样返回字符串(后端新增模式时不至于显示空白);
 *   - 空/缺省 → null(调用方据此不渲染徽章)。
 */
export function orchestrationLabel(
  mode: ChatOrchestrationMode | string | undefined | null,
): string | null {
  if (!mode) return null
  return MODE_LABELS[mode as ChatOrchestrationMode] ?? mode
}
