import type { ToolApproval, StreamingEntry } from '@/types'

/**
 * Pure-function core of approval visibility / room attention (requirements:
 * approval visibility + sidebar attention indicators). The component layer is
 * only responsible for projecting the rooms store state into a
 * RoomAttentionContext; attribution and aggregation logic all live here —
 * side-effect free and unit-testable.
 */
export interface RoomAttentionContext {
  /** Pending approvals: approval_id → ToolApproval */
  pendingApprovals: Map<string, ToolApproval>
  /** Agents currently thinking, per room: roomId → agentId set (same structure as the rooms store). */
  thinkingByRoom: Map<string, Set<string>>
  /** Agents currently streaming, per room: roomId → agentId set (derived from streamingMessages). */
  streamingByRoom: Map<string, Set<string>>
  /** Fallback attribution via room membership: roomId → agentId list. */
  membersByRoom: Map<string, string[]>
  /** Streaming entries: message_id → StreamingEntry (source of failures / active signals). */
  streamingMessages: Map<string, StreamingEntry>
}

/** Attention summary for a single room. */
export interface RoomAttention {
  pendingApprovals: number
  failures: number
  active: boolean
}

/**
 * Computes which rooms an approval is attributed to. Priority (high → low):
 *   1. approval.room_id non-empty → attributed to that room only (SSE
 *      envelope passthrough, most authoritative);
 *   2. rooms where the agent is currently thinking / streaming (precise
 *      inference when the backend event lacks room_id — an approval always
 *      originates in a room where the agent is working);
 *   3. every room the agent is a member of (worst case, may attribute to multiple rooms).
 */
export function attributedRooms(
  approval: ToolApproval,
  ctx: RoomAttentionContext,
): string[] {
  // 1. Explicit room_id wins first.
  if (approval.room_id) return [approval.room_id]

  // 2. Rooms where thinking / streaming, merged and deduplicated.
  const live = new Set<string>()
  for (const [roomId, agents] of ctx.thinkingByRoom) {
    if (agents.has(approval.agent_id)) live.add(roomId)
  }
  for (const [roomId, agents] of ctx.streamingByRoom) {
    if (agents.has(approval.agent_id)) live.add(roomId)
  }
  if (live.size > 0) return [...live]

  // 3. Member rooms as fallback.
  const memberRooms: string[] = []
  for (const [roomId, agentIds] of ctx.membersByRoom) {
    if (agentIds.includes(approval.agent_id)) memberRooms.push(roomId)
  }
  return memberRooms
}

/**
 * Aggregates the attention signals for a single room:
 *   - pendingApprovals: number of pending approvals attributed to the room;
 *   - failures: number of the room's streaming entries with status==='failed';
 *   - active: the room has a thinking agent, or has streaming / retrying entries.
 */
export function roomAttention(roomId: string, ctx: RoomAttentionContext): RoomAttention {
  let pendingApprovals = 0
  for (const approval of ctx.pendingApprovals.values()) {
    if (attributedRooms(approval, ctx).includes(roomId)) pendingApprovals++
  }

  let failures = 0
  let active = false
  for (const entry of ctx.streamingMessages.values()) {
    if (entry.roomId !== roomId) continue
    if (entry.status === 'failed') {
      failures++
    } else if (entry.status === 'streaming' || entry.status === 'retrying') {
      active = true
    }
  }
  if ((ctx.thinkingByRoom.get(roomId)?.size ?? 0) > 0) active = true

  return { pendingApprovals, failures, active }
}
