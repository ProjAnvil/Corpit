import type { ToolApproval, StreamingEntry } from '@/types'

/**
 * 审批可见性 / 房间 attention 的纯函数核心(需求:审批可见性 + 侧边栏
 * attention 指示)。组件层只负责把 rooms store 的状态投影成
 * RoomAttentionContext,归属与聚合逻辑全部在这里 —— 无副作用、可单测。
 */
export interface RoomAttentionContext {
  /** 待决审批:approval_id → ToolApproval */
  pendingApprovals: Map<string, ToolApproval>
  /** 各房正在 thinking 的 agent:roomId → agentId 集合(rooms store 同名结构)。 */
  thinkingByRoom: Map<string, Set<string>>
  /** 各房正在流式输出的 agent:roomId → agentId 集合(由 streamingMessages 派生)。 */
  streamingByRoom: Map<string, Set<string>>
  /** 房间成员兜底归属:roomId → agentId 列表。 */
  membersByRoom: Map<string, string[]>
  /** 流式条目:message_id → StreamingEntry(failures / active 信号源)。 */
  streamingMessages: Map<string, StreamingEntry>
}

/** 单个房间的 attention 汇总。 */
export interface RoomAttention {
  pendingApprovals: number
  failures: number
  active: boolean
}

/**
 * 计算一条审批归属到哪些房间。优先级(高 → 低):
 *   1. approval.room_id 非空 → 只归属该房(SSE 信封透传,最权威);
 *   2. 该 agent 当前 thinking / streaming 的房间(后端事件缺 room_id 时的
 *      精确推断 —— 审批必然产生于 agent 正在工作的房);
 *   3. 该 agent 是成员的所有房间(最坏情况,可能多归属)。
 */
export function attributedRooms(
  approval: ToolApproval,
  ctx: RoomAttentionContext,
): string[] {
  // 1. 显式 room_id 最优先。
  if (approval.room_id) return [approval.room_id]

  // 2. thinking / streaming 的房,去重合并。
  const live = new Set<string>()
  for (const [roomId, agents] of ctx.thinkingByRoom) {
    if (agents.has(approval.agent_id)) live.add(roomId)
  }
  for (const [roomId, agents] of ctx.streamingByRoom) {
    if (agents.has(approval.agent_id)) live.add(roomId)
  }
  if (live.size > 0) return [...live]

  // 3. 成员房兜底。
  const memberRooms: string[] = []
  for (const [roomId, agentIds] of ctx.membersByRoom) {
    if (agentIds.includes(approval.agent_id)) memberRooms.push(roomId)
  }
  return memberRooms
}

/**
 * 汇总单个房间的 attention 信号:
 *   - pendingApprovals:归属到该房的待决审批数;
 *   - failures:该房 status==='failed' 的流式条目数;
 *   - active:该房有 thinking agent,或有 streaming / retrying 条目。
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
