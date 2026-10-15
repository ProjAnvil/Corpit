import { ref, computed } from 'vue'
import { defineStore } from 'pinia'
import type { Room, Message, RoomMember, StreamDeltaData, StreamEndData, ToolApproval, ApprovalDecision, SSEEvent, ChatOrchestrationMode, OrchestrationConfig, StreamingEntry, AgentRetryData, AgentFailedData } from '@/types'
import {
  listRooms,
  getRoom,
  listMessages,
  listRoomMembers,
  sendMessage,
  createRoom as apiCreateRoom,
  addRoomMember as apiAddRoomMember,
  archiveRoom as apiArchiveRoom,
  markRoomRead as apiMarkRoomRead,
  searchMessages as apiSearchMessages,
  cancelRoom as apiCancelRoom,
  retryAgent as apiRetryAgent,
  connectSSE,
  resolveToolApproval as apiResolveToolApproval,
  listPendingApprovals,
} from '@/api/client'

export interface MessagePreview {
  content: string
  sender_id: string
  created_at: string
}

/** selectRoom 首屏取的消息条数(GET /rooms/:id/messages limit 上限 100)。 */
const SELECT_PAGE_SIZE = 100

/**
 * P2 需求1 — "加载更早"每页条数。
 *
 * 后端分页契约(真 before 游标):
 *  GET /rooms/:id/messages?before=<msg_id>&limit=N → PaginatedResponse<Message>
 *   - items = 严格早于 before 的紧邻 N 条,时间升序;
 *   - has_more = 是否还有更早;
 *   - next_cursor = items[0].id(下一页请求的 before 值)。
 * "加载更早"以当前已加载最旧一条的 ID 作 before 请求,响应去重后前插
 * (见 loadEarlierMessages)。
 */
const EARLIER_PAGE_SIZE = 50

export const useRoomsStore = defineStore('rooms', () => {
  const rooms = ref<Room[]>([])
  const currentRoom = ref<Room | null>(null)
  const messages = ref<Message[]>([])
  const members = ref<RoomMember[]>([])
  const loading = ref(false)
  const sseSource = ref<EventSource | null>(null)

  /** P2 需求1:"加载更早"请求进行中(按钮转圈、防并发)。 */
  const loadingEarlier = ref(false)
  /** P2 需求1:当前房是否还有未加载的更早消息(selectRoom 按满页推断)。 */
  const hasMoreMessages = ref(false)

  /**
   * 瞬态状态 per-room 化(重构):thinking / passed / waiting 不再只活在
   * "当前房"作用域 —— SSE 处理器一律按事件里的 roomId 写入,后台房间的
   * 状态在切房后依然保留。
   */

  /** Agents currently in "thinking" state, per room (roomId → agent ids). */
  const thinkingByRoom = ref<Map<string, Set<string>>>(new Map())

  /** Agents that decided to pass, per room (roomId → agent_id → timestamp for animation). */
  const passedByRoom = ref<Map<string, Map<string, number>>>(new Map())

  /** Rooms where the user sent a message and no agent has replied yet (roomIds). */
  const waitingRooms = ref<Set<string>>(new Set())

  /** Last message preview per room, keyed by room ID. */
  const lastMessages = ref<Map<string, MessagePreview>>(new Map())

  /** SSE connection state: true = connected, false = disconnected/reconnecting */
  const sseConnected = ref(true)

  /**
   * 消息列表视口状态(需求3):由渲染层(ChatPanel,下一个 agent 迁移)
   * 上报 —— 追踪哪个房、是否停在底部、页面是否可见。SSE room.message
   * 到达当前房时,只有"视口正停在当前房底部且页面可见"才算用户已看到,
   * 才调 apiMarkRoomRead;否则该房 unread_count+1(与后台房同路)。
   * 初始 atBottom/visible 为 true(乐观默认)。
   */
  const viewport = ref<{ roomId: string; atBottom: boolean; visible: boolean }>({
    roomId: '',
    atBottom: true,
    visible: true,
  })

  /** 渲染层上报视口状态(支持部分更新)。 */
  function setViewport(partial: Partial<{ roomId: string; atBottom: boolean; visible: boolean }>) {
    viewport.value = { ...viewport.value, ...partial }
  }

  /**
   * Active streaming messages: message_id → StreamingEntry.
   *
   * DSN_30 §5.3.1: the entry shape now carries a status field that drives the
   * StreamingBubble's 4-state render (streaming / retrying / failed / cancelled).
   * The streaming/retrying states render the in-progress content; the failed
   * state renders an error banner with a manual retry button. New entries
   * default to status='streaming' to preserve the pre-DSN_30 happy-path
   * behavior for stream.delta events.
   */
  const streamingMessages = ref<Map<string, StreamingEntry>>(new Map())

  /** Pending tool approvals: approval_id → ToolApproval */
  const pendingApprovals = ref<Map<string, ToolApproval>>(new Map())

  /** Resolved tool approvals: approval_id → { decision, agentId, approval } */
  const resolvedApprovals = ref<Map<string, { decision: ApprovalDecision; agentId: string; approval: ToolApproval }>>(new Map())

  const eventListeners = new Set<(event: SSEEvent) => void>()

  // ---------------------------------------------------------------------
  // 旧 API 的向后兼容 shim:未迁移的组件继续读同名导出,语义退化为
  // "当前房间视图"。shim 是只读 computed —— 组件侧本来也只做读操作
  // (ChatPanel 的 [...thinkingAgents] 等);写入一律走 SSE 处理器内部的
  // per-room 结构。
  // ---------------------------------------------------------------------

  /** 兼容导出:当前房的 thinking agent 集合(视图)。 */
  const thinkingAgents = computed<Set<string>>(
    () => (currentRoom.value ? thinkingByRoom.value.get(currentRoom.value.id) : undefined) ?? new Set<string>(),
  )

  /** 兼容导出:当前房的 passed agent Map(视图)。 */
  const passedAgents = computed<Map<string, number>>(
    () => (currentRoom.value ? passedByRoom.value.get(currentRoom.value.id) : undefined) ?? new Map<string, number>(),
  )

  /** 兼容导出:当前房是否处于等待回复状态(视图)。 */
  const waitingForReply = computed<boolean>(
    () => !!currentRoom.value && waitingRooms.value.has(currentRoom.value.id),
  )

  /** per-room 访问器:指定房的 thinking agent 集合(无则返回空 Set,不落库)。 */
  function thinkingInRoom(roomId: string): Set<string> {
    return thinkingByRoom.value.get(roomId) ?? new Set<string>()
  }

  /** per-room 访问器:指定房的 passed agent Map(无则返回空 Map,不落库)。 */
  function passedInRoom(roomId: string): Map<string, number> {
    return passedByRoom.value.get(roomId) ?? new Map<string, number>()
  }

  /**
   * Decision-engine pass metadata (DSN_44): why an agent passed —
   * variant ∈ low_confidence | engine_error, with the engine's probability.
   * Lives alongside passedByRoom with the same 3s lifetime.
   */
  const passMetaByRoom = ref<Map<string, Map<string, PassMeta>>>(new Map())

  interface PassMeta {
    variant: 'low_confidence' | 'engine_error' | ''
    engine: string
    probability: number
  }

  /** per-room 访问器:指定房的 pass 元数据(无则空 Map)。 */
  function passMetaInRoom(roomId: string): Map<string, PassMeta> {
    return passMetaByRoom.value.get(roomId) ?? new Map<string, PassMeta>()
  }

  /** 写路径:取(必要时创建)指定房的 pass 元数据 Map。 */
  function roomPassMetaMap(roomId: string): Map<string, PassMeta> {
    let map = passMetaByRoom.value.get(roomId)
    if (!map) {
      map = new Map<string, PassMeta>()
      passMetaByRoom.value.set(roomId, map)
    }
    return map
  }

  /** per-room 访问器:指定房是否在等待回复。 */
  function waitingIn(roomId: string): boolean {
    return waitingRooms.value.has(roomId)
  }

  /** 写路径:取(必要时创建)指定房的 thinking 集合。 */
  function roomThinkingSet(roomId: string): Set<string> {
    let set = thinkingByRoom.value.get(roomId)
    if (!set) {
      set = new Set<string>()
      thinkingByRoom.value.set(roomId, set)
    }
    return set
  }

  /** 写路径:取(必要时创建)指定房的 passed Map。 */
  function roomPassedMap(roomId: string): Map<string, number> {
    let map = passedByRoom.value.get(roomId)
    if (!map) {
      map = new Map<string, number>()
      passedByRoom.value.set(roomId, map)
    }
    return map
  }

  /** 事件驱动清理:某 agent 在指定房结束 thinking(空集顺手删 key 防 Map 膨胀)。 */
  function stopThinking(roomId: string, agentId: string) {
    const set = thinkingByRoom.value.get(roomId)
    if (!set) return
    set.delete(agentId)
    if (set.size === 0) thinkingByRoom.value.delete(roomId)
  }

  /** 按房清理该房全部瞬态状态(streaming / thinking / passed / waiting)。 */
  function clearRoomTransient(roomId: string) {
    waitingRooms.value.delete(roomId)
    thinkingByRoom.value.delete(roomId)
    passedByRoom.value.delete(roomId)
    for (const [msgId, entry] of streamingMessages.value) {
      if (entry.roomId === roomId) streamingMessages.value.delete(msgId)
    }
  }

  /**
   * 房间列表按活跃度排序(需求7):优先取该房最后一条消息的 created_at
   * (lastMessages 预览,SSE / send 都会更新),无预览时回退 room.created_at。
   * 新消息会把"创建得早"的房顶到前面。
   */
  const sortedRooms = computed(() =>
    [...rooms.value].sort((a, b) => {
      const aTime = new Date(lastMessages.value.get(a.id)?.created_at ?? a.created_at).getTime()
      const bTime = new Date(lastMessages.value.get(b.id)?.created_at ?? b.created_at).getTime()
      return bTime - aTime
    }),
  )

  /** Rooms created as direct 1-on-1 chats */
  const directRooms = computed(() =>
    rooms.value.filter((r) => r.room_type === 'direct'),
  )

  /** Group rooms */
  const groupRooms = computed(() =>
    sortedRooms.value.filter((r) => r.room_type !== 'direct'),
  )

  /** Check if current room is a group chat */
  const isGroupChat = computed(() =>
    currentRoom.value ? currentRoom.value.room_type !== 'direct' : false,
  )

  /** Find an existing direct room for a given agent. */
  function findDirectRoom(agentId: string): Room | undefined {
    return rooms.value.find(
      (r) => r.room_type === 'direct' && r.purpose === `direct:${agentId}`,
    )
  }

  /** Open or create a 1-on-1 chat room with an agent. Returns the room. */
  async function openDirectChat(agentId: string): Promise<Room> {
    const existing = findDirectRoom(agentId)
    if (existing) return existing
    // Create a new direct room
    const room = await apiCreateRoom(``, `direct:${agentId}`, [agentId], 'auto')
    rooms.value.unshift(room)
    return room
  }

  async function fetchRooms() {
    try {
      const res = await listRooms()
      rooms.value = res.rooms
      // 去 N+1:各房"最后一条消息"预览直接取自 listRooms 响应内嵌的
      // last_message 摘要(后端单条批量查询),不再逐房调 listMessages。
      // 之后的增量更新由 SSE room.message 处理器维护(见 startSSE)。
      for (const room of res.rooms) {
        if (room.last_message) {
          lastMessages.value.set(room.id, {
            content: room.last_message.content,
            sender_id: room.last_message.sender_id,
            created_at: room.last_message.created_at,
          })
        }
      }
    } catch {
      // silent
    }
  }

  async function selectRoom(roomId: string) {
    loading.value = true
    // 瞬态状态 per-room 化后,这里不再做任何清理:
    //  - thinking / passed / waiting 按 room 存放在 per-room 结构里,shim
    //    (thinkingAgents 等)本身就是"当前房视图",切房后自动显示目标房
    //    自己的状态,旧房的状态在后台保留;
    //  - streamingMessages 条目自带 roomId,渲染层(ChatPanel)已按
    //    entry.roomId === currentRoom.id 过滤,曾经的"切房删其他房条目"
    //    修复不再需要 —— 那正是后台房流式/失败状态丢失的根因。
    try {
      currentRoom.value = await getRoom(roomId)
      // Use Promise.allSettled to avoid losing messages if members fetch fails
      const [msgResult, memResult] = await Promise.allSettled([
        listMessages(roomId, undefined, SELECT_PAGE_SIZE),
        listRoomMembers(roomId),
      ])
      if (msgResult.status === 'fulfilled') {
        messages.value = msgResult.value.items ?? []
        // P2 需求1:满页说明房间消息多于首屏 → 可能还有更早;短页即全部。
        hasMoreMessages.value = messages.value.length === SELECT_PAGE_SIZE
      } else {
        messages.value = []
        hasMoreMessages.value = false
        console.error('[selectRoom] failed to load messages', msgResult.reason)
      }
      if (memResult.status === 'fulfilled') {
        members.value = memResult.value.members
      } else {
        console.error('[selectRoom] failed to load members', memResult.reason)
      }
      console.log('[selectRoom]', roomId, 'loaded', messages.value.length, 'messages')

      // Mark as read & clear local unread count
      apiMarkRoomRead(roomId).catch(() => {})
      const room = rooms.value.find((r) => r.id === roomId)
      if (room) room.unread_count = 0
    } catch (err) {
      console.error('[selectRoom] error loading room', roomId, err)
    } finally {
      loading.value = false
    }
  }

  async function send(roomId: string, content: string) {
    const msg = await sendMessage(roomId, 'user', content)
    // Avoid duplicates — the SSE handler may have already pushed this message.
    if (!messages.value.some((m) => m.id === msg.id)) {
      messages.value.push(msg)
    }
    waitingRooms.value.add(roomId)
    lastMessages.value.set(roomId, {
      content: msg.content,
      sender_id: msg.sender_id,
      created_at: msg.created_at,
    })
  }

  /**
   * P2 需求1 — 加载当前房更早的一页消息并**前插**。
   *
   * 以当前已加载最旧一条的 ID 作 before 调 listMessages(契约见文件头
   * EARLIER_PAGE_SIZE 注释):响应 items 是严格更早、时间升序的一页 →
   * 按 id 去重(同 id 以服务端版本为准)前插到列表头;hasMoreMessages
   * 直接采用响应 has_more。before 与 cursor 互斥,这里只传 before。
   */
  async function loadEarlierMessages(roomId: string): Promise<void> {
    if (loadingEarlier.value) return
    if (!currentRoom.value || currentRoom.value.id !== roomId) return
    const oldest = messages.value[0]
    if (!oldest) return

    loadingEarlier.value = true
    try {
      const res = await listMessages(roomId, undefined, EARLIER_PAGE_SIZE, oldest.id)
      const fetched = res.items ?? []
      if (fetched.length > 0) {
        // 前插去重:fetched(服务端版本)优先,已加载中与 fetched 重复的丢弃。
        const fetchedIds = new Set(fetched.map((m) => m.id))
        messages.value = [...fetched, ...messages.value.filter((m) => !fetchedIds.has(m.id))]
      }
      hasMoreMessages.value = res.has_more
    } catch (err) {
      // 瞬时网络错误不清 hasMoreMessages —— 按钮保留,用户可重试。
      console.error('[loadEarlierMessages] failed', roomId, err)
    } finally {
      loadingEarlier.value = false
    }
  }

  /**
   * createRoom 创建群聊房间。第四个参数支持两种形态（向后兼容）：
   *   - 字符串：视为 schedulerType（旧行为）
   *   - 对象：{ schedulerType?, orchestrationMode?, orchestrationConfig? }
   *
   * DSN_27 §4.9.2 的权威签名是 opts 对象；位置字符串签名仅作兼容。
   */
  async function createRoom(
    name: string,
    purpose: string,
    agentIds: string[],
    optsOrSchedulerType:
      | string
      | {
          schedulerType?: string
          orchestrationMode?: ChatOrchestrationMode
          orchestrationConfig?: OrchestrationConfig
        } = {},
  ) {
    const opts =
      typeof optsOrSchedulerType === 'string'
        ? { schedulerType: optsOrSchedulerType }
        : optsOrSchedulerType
    const schedulerType = opts.schedulerType ?? 'event_driven'
    const room = await apiCreateRoom(name, purpose, agentIds, schedulerType, {
      mode: opts.orchestrationMode,
      config: opts.orchestrationConfig,
    })
    rooms.value.unshift(room)
    return room
  }

  async function addMember(roomId: string, agentId: string) {
    await apiAddRoomMember(roomId, agentId)
    // Refresh members
    const res = await listRoomMembers(roomId)
    members.value = res.members
  }

  async function deleteRoom(roomId: string) {
    await apiArchiveRoom(roomId)
    rooms.value = rooms.value.filter((r) => r.id !== roomId)
    if (currentRoom.value?.id === roomId) {
      currentRoom.value = null
      messages.value = []
      members.value = []
    }
  }

  async function searchInRoom(roomId: string, query: string) {
    const res = await apiSearchMessages(roomId, query)
    return res.messages
  }

  /** Cancel all agent work in a room (thinking, streaming, etc.) */
  async function cancelRoom(roomId: string) {
    await apiCancelRoom(roomId)
    // 本地即时清理:只清目标房的瞬态条目,不动其他房(后台房可能仍在跑)
    clearRoomTransient(roomId)
  }

  /**
   * Retry a single agent's reply (DSN_30 §5.6 manual retry).
   *
   * Calls POST /rooms/:id/agents/:agent_id/retry, then clears any failed
   * streamingMessages entries for this agent so the new stream.delta (arriving
   * with a new message_id from the backend) creates a fresh streaming bubble.
   *
   * We clear by agentId rather than message_id because the frontend doesn't
   * know which failed entry maps to the retry until the new stream.delta
   * arrives. Clearing all failed entries for the agent is safe: the user
   * clicked retry on a specific bubble, and the new stream will create a new
   * entry with its own message_id.
   */
  async function retryAgent(roomId: string, agentId: string, triggerMessageId?: string) {
    await apiRetryAgent(roomId, agentId, triggerMessageId)
    // Clear old failed entries for this agent so the new stream.delta creates
    // a fresh streaming bubble instead of appending to a failed one.
    for (const [msgId, entry] of streamingMessages.value) {
      if (entry.agentId === agentId && entry.status === 'failed') {
        streamingMessages.value.delete(msgId)
      }
    }
  }

  /** Resolve a pending tool approval */
  async function resolveApproval(approvalId: string, decision: ApprovalDecision) {
    await apiResolveToolApproval(approvalId, decision)
  }

  /** Safely cast unknown SSE data to a record for property access. */
  function asRecord(val: unknown): Record<string, unknown> | undefined {
    return val != null && typeof val === 'object' ? (val as Record<string, unknown>) : undefined
  }

  function startSSE() {
    if (sseSource.value) return
    sseSource.value = connectSSE({
      onConnect: () => {
        sseConnected.value = true
      },
      onDisconnect: () => {
        sseConnected.value = false
      },
      onEvent: (evt: SSEEvent) => {
        for (const listener of eventListeners) {
          try {
            listener(evt)
          } catch (error) {
            console.error('[roomsStore] SSE listener error', error)
          }
        }
        if (evt.type === 'room.message') {
          const rec = asRecord(evt.data)
          if (!rec) return
          const data = rec as unknown as Message
          // Always update last message preview
          lastMessages.value.set(data.room_id, {
            content: data.content,
            sender_id: data.sender_id,
            created_at: data.created_at,
          })

          if (currentRoom.value && data.room_id === currentRoom.value.id) {
            // Avoid duplicates
            if (!messages.value.some((m) => m.id === data.id)) {
              messages.value.push(data)
            }
            // Agent replied — clear that room's waiting state
            if (data.sender_id !== 'user' && data.sender_id !== 'human' && data.sender_id !== 'system') {
              waitingRooms.value.delete(data.room_id)
            }
            // viewport 门控 markRead(需求3):在当前房 ≠ 看到消息。只有
            // 视口停在当前房底部且页面可见才算"看到";否则与后台房同路
            // unread+1。自己刚 send 的消息(SSE 回显)不算未读。
            const isOwnMessage = data.sender_id === 'user' || data.sender_id === 'human'
            const seen =
              viewport.value.roomId === data.room_id && viewport.value.atBottom && viewport.value.visible
            if (seen) {
              apiMarkRoomRead(data.room_id).catch(() => {})
            } else if (!isOwnMessage) {
              const room = rooms.value.find((r) => r.id === data.room_id)
              if (room) {
                room.unread_count = (room.unread_count ?? 0) + 1
              }
            }
          } else {
            // Increment unread for other rooms
            const room = rooms.value.find((r) => r.id === data.room_id)
            if (room) {
              room.unread_count = (room.unread_count ?? 0) + 1
            }
          }
          // Clear thinking state for this sender in THAT room (per-room, no gating)
          stopThinking(data.room_id, data.sender_id)
        }
        if (evt.type === 'agent.thinking') {
          const rec = asRecord(evt.data)
          if (!rec) return
          const agentId = String(rec.agent_id ?? evt.agent_id ?? '')
          const roomId = String(evt.room_id ?? rec.room_id ?? '')
          if (!agentId || !roomId) return
          roomThinkingSet(roomId).add(agentId)
          roomPassedMap(roomId).delete(agentId)
          // Safety net: auto-clear thinking state after 10 minutes. 主清理是
          // 事件驱动的(room.message / stream.delta / agent.failed 到达即清),
          // 这里只兜底事件丢失的情况 —— 从 2 分钟放宽到 10 分钟,避免后台
          // 长思考的 agent 被误清。
          setTimeout(() => stopThinking(roomId, agentId), 600_000)
        }
        if (evt.type === 'agent.passed') {
          const rec = asRecord(evt.data)
          if (!rec) return
          const agentId = String(rec.agent_id ?? evt.agent_id ?? '')
          const roomId = String(evt.room_id ?? rec.room_id ?? '')
          if (!agentId || !roomId) return
          stopThinking(roomId, agentId)
          roomPassedMap(roomId).set(agentId, Date.now())
          // DSN_44: keep the decision-engine pass reason for the chip label.
          roomPassMetaMap(roomId).set(agentId, {
            variant: (String(rec.variant ?? '') as PassMeta['variant']) ?? '',
            engine: String(rec.engine ?? ''),
            probability: Number(rec.probability ?? 0) || 0,
          })
          // Auto-remove pass indicator after 3 seconds
          setTimeout(() => {
            const map = passedByRoom.value.get(roomId)
            if (!map) return
            map.delete(agentId)
            if (map.size === 0) passedByRoom.value.delete(roomId)
            const metaMap = passMetaByRoom.value.get(roomId)
            if (!metaMap) return
            metaMap.delete(agentId)
            if (metaMap.size === 0) passMetaByRoom.value.delete(roomId)
          }, 3000)
        }
        if (evt.type === 'agent.status_change') {
          const agentId = evt.agent_id ?? ''
          const status = typeof evt.data === 'string' ? evt.data : ''
          if (agentId && status === 'idle') {
            // status_change 不保证携带 room_id(agent 全局空闲),从所有房的
            // thinking 集合中移除该 agent
            for (const roomId of [...thinkingByRoom.value.keys()]) {
              stopThinking(roomId, agentId)
            }
          }
        }
        if (evt.type === 'stream.delta') {
          const rec = asRecord(evt.data)
          if (!rec) return
          const data = rec as unknown as StreamDeltaData
          const roomId = evt.room_id ?? ''
          const existing = streamingMessages.value.get(data.message_id)
          if (existing) {
            // DSN_30 §5.3.2: if we receive a stream.delta while the entry
            // is in 'retrying' state, the provider has started a new
            // attempt. Clear the partial content so the new attempt's
            // deltas don't append to (and duplicate) the previous attempt's
            // text. The status transitions back to 'streaming'.
            const isFirstDeltaOfNewAttempt = existing.status === 'retrying'
            const baseContent = isFirstDeltaOfNewAttempt ? '' : existing.content
            const baseThinking = isFirstDeltaOfNewAttempt ? '' : existing.thinking
            streamingMessages.value.set(data.message_id, {
              agentId: existing.agentId,
              roomId: existing.roomId,
              content: data.block_type !== 'thinking' ? baseContent + data.delta : baseContent,
              thinking: data.block_type === 'thinking' ? baseThinking + data.delta : baseThinking,
              status: 'streaming',
            })
          } else {
            const entry: StreamingEntry = {
              agentId: evt.agent_id ?? '',
              roomId,
              content: data.block_type === 'text' ? data.delta : '',
              thinking: data.block_type === 'thinking' ? data.delta : '',
              status: 'streaming',
            }
            streamingMessages.value.set(data.message_id, entry)
          }
          // Clear thinking indicator since we're actively streaming (per-room)
          if (evt.agent_id) stopThinking(roomId, evt.agent_id)
          waitingRooms.value.delete(roomId)
        }
        if (evt.type === 'stream.end') {
          const rec = asRecord(evt.data)
          if (!rec) return
          const data = rec as unknown as StreamEndData
          // Remove streaming entry; the final message will arrive via room.message.
          // DSN_30 §5.3.4: stream.end is also used for silent cleanup on
          // cancelled errors (the backend does NOT publish agent.failed for
          // cancelled — it relies on this branch to delete the entry).
          streamingMessages.value.delete(data.message_id)
        }
        // DSN_30 §5.3.3: provider retry attempt → mark entry retrying.
        // The 'retrying' state tells StreamingBubble to show a "Retrying N/M"
        // spinner and, on the next stream.delta, clear partial content so the
        // retried attempt's text replaces the previous one (§5.3.2 dedup).
        if (evt.type === 'agent.retry') {
          const rec = asRecord(evt.data)
          if (!rec) return
          const data = rec as unknown as AgentRetryData
          const roomId = evt.room_id ?? ''
          const messageId = data.message_id
          if (!messageId) return
          const existing = streamingMessages.value.get(messageId)
          if (existing) {
            streamingMessages.value.set(messageId, {
              ...existing,
              status: 'retrying',
              attempt: data.attempt,
              maxAttempts: data.max_attempts,
              category: data.category,
              willRetry: data.will_retry,
              // Clear content so the next stream.delta starts fresh — this is
              // the R2 mitigation: provider mid-stream retry may re-emit
              // deltas already sent in the previous attempt; clearing here
              // prevents visible duplication.
              content: '',
            })
          } else {
            // One-shot path: no stream.delta ever fired for this message_id.
            // Create a retrying entry so the UI is uniform with the streaming
            // path (the thinking bubble is replaced by a retrying bubble).
            const entry: StreamingEntry = {
              agentId: evt.agent_id ?? '',
              roomId,
              content: '',
              thinking: '',
              status: 'retrying',
              attempt: data.attempt,
              maxAttempts: data.max_attempts,
              category: data.category,
              willRetry: data.will_retry,
            }
            streamingMessages.value.set(messageId, entry)
            if (evt.agent_id) stopThinking(roomId, evt.agent_id)
          }
          waitingRooms.value.delete(roomId)
        }
        // DSN_30 §5.3.3: permanent failure → mark entry failed (if it exists)
        // or create a failed entry (one-shot path that never streamed). The
        // cancelled category is NOT delivered here (backend sends stream.end
        // silently for cancelled — §5.3.4), so we don't branch on it.
        if (evt.type === 'agent.failed') {
          const rec = asRecord(evt.data)
          if (!rec) return
          const data = rec as unknown as AgentFailedData
          const roomId = evt.room_id ?? ''
          const messageId = data.message_id
          if (!messageId) return
          const existing = streamingMessages.value.get(messageId)
          if (existing) {
            // Preserve content so the StreamingBubble can render it in a
            // collapsed "view partial content" section (DSN_30 G5).
            streamingMessages.value.set(messageId, {
              ...existing,
              status: 'failed',
              category: data.category,
              errorMessage: data.message,
              retryable: data.retryable,
            })
          } else {
            // One-shot failure: no entry ever existed. Create a failed entry
            // (empty content + failure banner) so the user sees something.
            const entry: StreamingEntry = {
              agentId: evt.agent_id ?? '',
              roomId,
              content: '',
              thinking: '',
              status: 'failed',
              category: data.category,
              errorMessage: data.message,
              retryable: data.retryable,
            }
            streamingMessages.value.set(messageId, entry)
          }
          if (evt.agent_id) stopThinking(roomId, evt.agent_id)
          waitingRooms.value.delete(roomId)
        }
        if (evt.type === 'tool.approval_needed') {
          const rec = asRecord(evt.data)
          if (!rec) return
          const data = rec as unknown as ToolApproval
          // SSE 事件 data 的 id 字段名是 approval_id(与 REST DTO 的 id
          // 不同),缺了这步 Map 的 key 会是 undefined
          if (!data.id && rec.approval_id) data.id = String(rec.approval_id)
          if (!data.id) return
          // SSE 信封的 room_id 透传到实体上(需求4),让审批可按房归属;
          // 信封缺省时保持 undefined,消费端有兜底
          if (evt.room_id) data.room_id = evt.room_id
          pendingApprovals.value.set(data.id, data)
        }
        if (evt.type === 'tool.approval_resolved') {
          const rec = asRecord(evt.data)
          if (!rec) return
          const approvalId = String(rec.approval_id ?? '')
          const decision = String(rec.decision ?? '') as ApprovalDecision
          const pending = pendingApprovals.value.get(approvalId)
          pendingApprovals.value.delete(approvalId)
          if (pending) {
            resolvedApprovals.value.set(approvalId, {
              decision,
              agentId: pending.agent_id,
              approval: pending,
            })
            // 已决审批只服务于短暂的 UI 反馈(需求6):60s 后自动删除;
            // 超过上限时按插入序(Map 迭代序)淘汰最旧,防长会话膨胀。
            setTimeout(() => resolvedApprovals.value.delete(approvalId), 60_000)
            while (resolvedApprovals.value.size > 20) {
              const oldest = resolvedApprovals.value.keys().next().value
              if (oldest === undefined) break
              resolvedApprovals.value.delete(oldest)
            }
          }
        }
        if (evt.type === 'room.cancelled') {
          // 按事件里的 roomId 只清该房的瞬态状态,不再 clear 全部 —— 后台
          // 其他房间可能仍在正常工作
          const roomId = evt.room_id ?? ''
          if (roomId) clearRoomTransient(roomId)
        }
        if (evt.type === 'room.created') {
          fetchRooms()
        }
        if (
          (evt.type === 'agent.joined_room' || evt.type === 'agent.left_room') &&
          currentRoom.value &&
          evt.room_id === currentRoom.value.id
        ) {
          // Refresh member list for the current room
          listRoomMembers(currentRoom.value.id)
            .then((res) => {
              members.value = res.members
            })
            .catch(() => {})
        }
      },
      // On SSE reconnect: 对账 —— 断线期间的瞬态事件(流式/思考/等待/
      // 审批)已不可信,本地全部作废,再从服务器拉权威状态重建:
      //   1. 清空 streaming / thinking / passed / waiting;
      //   2. listPendingApprovals 重建 pendingApprovals Map;
      //   3. fetchRooms + 当前房消息重拉(既有行为)。
      onReconnect: () => {
        streamingMessages.value.clear()
        thinkingByRoom.value.clear()
        passedByRoom.value.clear()
        waitingRooms.value.clear()
        listPendingApprovals()
          .then((res) => {
            const next = new Map<string, ToolApproval>()
            for (const approval of res.approvals ?? []) {
              next.set(approval.id, approval)
            }
            pendingApprovals.value = next
          })
          .catch(() => {})
        fetchRooms()
        if (currentRoom.value) {
          // Re-fetch current room messages to catch up
          listMessages(currentRoom.value.id, undefined, 100).then((res) => {
            messages.value = res.items ?? []
          }).catch(() => {})
        }
      },
    })
  }

  function stopSSE() {
    sseSource.value?.close()
    sseSource.value = null
  }

  function subscribeEvents(listener: (event: SSEEvent) => void): () => void {
    eventListeners.add(listener)
    return () => eventListeners.delete(listener)
  }

  return {
    rooms,
    sortedRooms,
    directRooms,
    groupRooms,
    isGroupChat,
    currentRoom,
    messages,
    members,
    loading,
    // P2 需求1:加载更早消息
    loadingEarlier,
    hasMoreMessages,
    loadEarlierMessages,
    // 瞬态状态:per-room 结构 + 新访问器
    thinkingByRoom,
    passedByRoom,
    waitingRooms,
    thinkingInRoom,
    passedInRoom,
    passMetaInRoom,
    waitingIn,
    // 旧 API 兼容 shim(当前房间视图,只读)
    thinkingAgents,
    passedAgents,
    waitingForReply,
    lastMessages,
    sseConnected,
    // 视口状态(需求3):渲染层上报,门控当前房 markRead
    viewport,
    setViewport,
    streamingMessages,
    pendingApprovals,
    resolvedApprovals,
    fetchRooms,
    selectRoom,
    send,
    createRoom,
    addMember,
    deleteRoom,
    searchInRoom,
    cancelRoom,
    retryAgent,
    resolveApproval,
    findDirectRoom,
    openDirectChat,
    startSSE,
    stopSSE,
    subscribeEvents,
  }
})
