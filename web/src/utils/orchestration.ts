/**
 * Orchestration mode labels (P2 requirement 6).
 *
 * Originally ported from the retired RoomDetailView.vue; reused by the
 * ChatView group header and elsewhere. DSN_27 §4.9: the room header displays
 * the orchestration mode read-only; hot-switching is not supported in v1.
 */
import type { ChatOrchestrationMode } from '@/types'

/** ChatOrchestrationMode → Chinese label (aligned with Go-side string values, DSN §4.3/§4.8.4). */
export const MODE_LABELS: Record<ChatOrchestrationMode, string> = {
  freeform: '自由涌现',
  sequential: '严格链式',
  concurrent: '并发扇出',
  handoff: '社交转交',
  groupchat: '编排主导',
}

/**
 * Orchestration mode → display label.
 *   - known mode → Chinese label;
 *   - unknown mode → returned as-is (so newly added backend modes don't render blank);
 *   - empty/missing → null (callers skip rendering the badge).
 */
export function orchestrationLabel(
  mode: ChatOrchestrationMode | string | undefined | null,
): string | null {
  if (!mode) return null
  return MODE_LABELS[mode as ChatOrchestrationMode] ?? mode
}
