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
  cancelAgent as apiCancelAgent,
  applyRoomContext as apiApplyRoomContext,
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

/** Number of messages fetched on selectRoom first load (GET /rooms/:id/messages limit cap is 100). */
const SELECT_PAGE_SIZE = 100

/**
 * P2 requirement 1 — page size for "load earlier" requests.
 *
 * Backend pagination contract (true before-cursor):
 *  GET /rooms/:id/messages?before=<msg_id>&limit=N → PaginatedResponse<Message>
 *   - items = the N messages immediately preceding `before`, in ascending time order;
 *   - has_more = whether older messages exist;
 *   - next_cursor = items[0].id (the `before` value for the next page request).
 * "Load earlier" requests with the ID of the currently oldest loaded message as
 * `before`, then prepends the deduplicated response (see loadEarlierMessages).
 */
const EARLIER_PAGE_SIZE = 50

export const useRoomsStore = defineStore('rooms', () => {
  const rooms = ref<Room[]>([])
  const currentRoom = ref<Room | null>(null)
  const messages = ref<Message[]>([])
  const members = ref<RoomMember[]>([])
  const loading = ref(false)
  const sseSource = ref<EventSource | null>(null)

  /** P2 requirement 1: a "load earlier" request is in flight (button spinner, guards against concurrency). */
  const loadingEarlier = ref(false)
  /** P2 requirement 1: whether the current room has older unloaded messages (inferred from a full page in selectRoom). */
  const hasMoreMessages = ref(false)

  /**
   * Per-room transient state (refactor): thinking / passed / waiting no longer
   * live only in "current room" scope — SSE handlers always write keyed by the
   * roomId from the event, so background rooms keep their state after
   * switching rooms.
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
   * Message-list viewport state (requirement 3): reported by the render layer
   * (ChatPanel, to be migrated by the next agent) — tracks which room, whether
   * it is pinned to the bottom, and whether the page is visible. When an SSE
   * room.message arrives for the current room, only "viewport pinned to the
   * bottom of the current room AND page visible" counts as seen by the user,
   * in which case apiMarkRoomRead is called; otherwise the room's
   * unread_count+1 (same path as background rooms). atBottom/visible default
   * to true (optimistic default).
   */
  const viewport = ref<{ roomId: string; atBottom: boolean; visible: boolean }>({
    roomId: '',
    atBottom: true,
    visible: true,
  })

  /** Render layer reports viewport state (partial updates supported). */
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
  // Backward-compatible shim for the old API: unmigrated components keep
  // reading the same-named exports, with semantics degraded to a "current
  // room view". The shim is a read-only computed — components only ever read
  // from it anyway (e.g. ChatPanel's [...thinkingAgents]); all writes go
  // through the per-room structures inside the SSE handlers.
  // ---------------------------------------------------------------------

  /** Compat export: thinking agent set for the current room (view). */
  const thinkingAgents = computed<Set<string>>(
    () => (currentRoom.value ? thinkingByRoom.value.get(currentRoom.value.id) : undefined) ?? new Set<string>(),
  )

  /** Compat export: passed agent Map for the current room (view). */
  const passedAgents = computed<Map<string, number>>(
    () => (currentRoom.value ? passedByRoom.value.get(currentRoom.value.id) : undefined) ?? new Map<string, number>(),
  )

  /** Compat export: whether the current room is waiting for a reply (view). */
  const waitingForReply = computed<boolean>(
    () => !!currentRoom.value && waitingRooms.value.has(currentRoom.value.id),
  )

  /** Per-room accessor: thinking agent set for the given room (returns an empty Set if absent, without persisting it). */
  function thinkingInRoom(roomId: string): Set<string> {
    return thinkingByRoom.value.get(roomId) ?? new Set<string>()
  }

  /** Per-room accessor: passed agent Map for the given room (returns an empty Map if absent, without persisting it). */
  function passedInRoom(roomId: string): Map<string, number> {
    return passedByRoom.value.get(roomId) ?? new Map<string, number>()
  }

  /**
   * Decision-engine pass metadata (DSN_44): why an agent passed —
   * variant ∈ low_confidence | engine_error, with the engine's probability.
   * Lives alongside passedByRoom; both entries persist until agent.thinking
   * clears that agent's pass hint.
   */
  const passMetaByRoom = ref<Map<string, Map<string, PassMeta>>>(new Map())

  interface PassMeta {
    variant: 'low_confidence' | 'engine_error' | ''
    engine: string
    probability: number
  }

  /** Per-room accessor: pass metadata for the given room (empty Map if absent). */
  function passMetaInRoom(roomId: string): Map<string, PassMeta> {
    return passMetaByRoom.value.get(roomId) ?? new Map<string, PassMeta>()
  }

  /** Write path: get (creating if necessary) the pass metadata Map for the given room. */
  function roomPassMetaMap(roomId: string): Map<string, PassMeta> {
    let map = passMetaByRoom.value.get(roomId)
    if (!map) {
      map = new Map<string, PassMeta>()
      passMetaByRoom.value.set(roomId, map)
    }
    return map
  }

  /** Per-room accessor: whether the given room is waiting for a reply. */
  function waitingIn(roomId: string): boolean {
    return waitingRooms.value.has(roomId)
  }

  /** Write path: get (creating if necessary) the thinking set for the given room. */
  function roomThinkingSet(roomId: string): Set<string> {
    let set = thinkingByRoom.value.get(roomId)
    if (!set) {
      set = new Set<string>()
      thinkingByRoom.value.set(roomId, set)
    }
    return set
  }

  /** Write path: get (creating if necessary) the passed Map for the given room. */
  function roomPassedMap(roomId: string): Map<string, number> {
    let map = passedByRoom.value.get(roomId)
    if (!map) {
      map = new Map<string, number>()
      passedByRoom.value.set(roomId, map)
    }
    return map
  }

  /** Event-driven cleanup: an agent finished thinking in the given room (empty sets also delete the key to keep the Map from growing). */
  function stopThinking(roomId: string, agentId: string) {
    const set = thinkingByRoom.value.get(roomId)
    if (!set) return
    set.delete(agentId)
    if (set.size === 0) thinkingByRoom.value.delete(roomId)
  }

  /** Clear all transient state for a room (streaming / thinking / passed / waiting). */
  function clearRoomTransient(roomId: string) {
    waitingRooms.value.delete(roomId)
    thinkingByRoom.value.delete(roomId)
    passedByRoom.value.delete(roomId)
    passMetaByRoom.value.delete(roomId)
    for (const [msgId, entry] of streamingMessages.value) {
      if (entry.roomId === roomId) streamingMessages.value.delete(msgId)
    }
  }

  /**
   * Clear only one agent's transient state in a room. Per-agent cancel must
   * not disturb the other agents' thinking or streaming indicators.
   */
  function clearAgentTransient(roomId: string, agentId: string) {
    const thinking = thinkingByRoom.value.get(roomId)
    if (thinking) {
      thinking.delete(agentId)
      if (thinking.size === 0) thinkingByRoom.value.delete(roomId)
    }
    passedByRoom.value.get(roomId)?.delete(agentId)
    passMetaByRoom.value.get(roomId)?.delete(agentId)
    for (const [msgId, entry] of streamingMessages.value) {
      if (entry.roomId === roomId && entry.agentId === agentId) {
        streamingMessages.value.delete(msgId)
      }
    }
  }

  /**
   * Room list sorted by activity (requirement 7): prefer the created_at of the
   * room's last message (lastMessages preview, updated by both SSE and send);
   * fall back to room.created_at when there is no preview. New messages push
   * rooms that were "created earlier" toward the top.
   */
  const sortedRooms = computed(() =>
    rooms.value.toSorted((a, b) => {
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
      // Avoid N+1: each room's "last message" preview comes directly from the
      // last_message summary embedded in the listRooms response (a single
      // batched query on the backend), instead of calling listMessages per
      // room. Incremental updates afterwards are maintained by the SSE
      // room.message handler (see startSSE).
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
    // With transient state made per-room, no cleanup happens here anymore:
    //  - thinking / passed / waiting are stored per room in per-room
    //    structures; the shim (thinkingAgents etc.) is itself a "current room
    //    view", so after switching rooms it automatically shows the target
    //    room's own state, and the old room's state is kept in the background;
    //  - streamingMessages entries carry their own roomId, and the render
    //    layer (ChatPanel) already filters by entry.roomId === currentRoom.id,
    //    so the former "delete other rooms' entries on room switch" fix is no
    //    longer needed — that was exactly the root cause of background rooms
    //    losing their streaming/failed state.
    try {
      currentRoom.value = await getRoom(roomId)
      // Use Promise.allSettled to avoid losing messages if members fetch fails
      const [msgResult, memResult] = await Promise.allSettled([
        listMessages(roomId, undefined, SELECT_PAGE_SIZE),
        listRoomMembers(roomId),
      ])
      if (msgResult.status === 'fulfilled') {
        messages.value = msgResult.value.items ?? []
        // P2 requirement 1: a full page means the room has more messages than the first screen → older ones may exist; a short page means that's all.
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
   * P2 requirement 1 — load one page of older messages for the current room
   * and **prepend** it.
   *
   * Calls listMessages with the ID of the currently oldest loaded message as
   * `before` (contract documented in the EARLIER_PAGE_SIZE comment at the top
   * of the file): the response items are a strictly older, time-ascending
   * page → deduplicate by id (server version wins on the same id) and prepend
   * to the head of the list; hasMoreMessages adopts the response has_more
   * directly. `before` and `cursor` are mutually exclusive; only `before` is
   * passed here.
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
        // Prepend with dedup: fetched (server version) wins; loaded messages duplicating fetched ones are dropped.
        const fetchedIds = new Set(fetched.map((m) => m.id))
        messages.value = [...fetched, ...messages.value.filter((m) => !fetchedIds.has(m.id))]
      }
      hasMoreMessages.value = res.has_more
    } catch (err) {
      // Transient network errors don't clear hasMoreMessages — the button stays so the user can retry.
      console.error('[loadEarlierMessages] failed', roomId, err)
    } finally {
      loadingEarlier.value = false
    }
  }

  /**
   * createRoom creates a group chat room. The fourth parameter supports two
   * shapes (backward compatible):
   *   - string: treated as schedulerType (legacy behavior)
   *   - object: { schedulerType?, orchestrationMode?, orchestrationConfig? }
   *
   * The authoritative signature per DSN_27 §4.9.2 is the opts object; the
   * positional string signature exists only for compatibility.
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
    // Immediate local cleanup: only clear the target room's transient entries; leave other rooms alone (background rooms may still be running)
    clearRoomTransient(roomId)
  }

  /** Stop one agent's generation; other agents in the room keep running. */
  async function cancelAgent(roomId: string, agentId: string) {
    await apiCancelAgent(roomId, agentId)
    clearAgentTransient(roomId, agentId)
  }

  /** Apply the /clear or /compact context command and return the result. */
  async function applyContextCommand(roomId: string, action: 'clear' | 'compact') {
    return apiApplyRoomContext(roomId, action)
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
            // Viewport-gated markRead (requirement 3): being in the current
            // room ≠ having seen the message. Only "viewport pinned to the
            // bottom of the current room AND page visible" counts as "seen";
            // otherwise take the same path as background rooms with unread+1.
            // A message just sent by us (SSE echo) doesn't count as unread.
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
          // Safety net: auto-clear thinking state after 10 minutes. Primary
          // cleanup is event-driven (cleared as soon as room.message /
          // stream.delta / agent.failed arrives); this only covers lost
          // events — relaxed from 2 minutes to 10 minutes to avoid wrongly
          // clearing agents thinking for a long time in the background.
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
          // Pass indicators persist. agent.thinking removes the entry for that
          // agent when it becomes active again; no timer hides the hint.
        }
        if (evt.type === 'agent.status_change') {
          const agentId = evt.agent_id ?? ''
          const status = typeof evt.data === 'string' ? evt.data : ''
          if (agentId && status === 'idle') {
            // status_change is not guaranteed to carry room_id (the agent went
            // globally idle), so remove the agent from every room's thinking set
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
          // In SSE event data the id field is named approval_id (unlike the
          // REST DTO's id); without this step the Map key would be undefined
          if (!data.id && rec.approval_id) data.id = String(rec.approval_id)
          if (!data.id) return
          // Pass the SSE envelope's room_id through to the entity
          // (requirement 4) so approvals can be attributed per room; keep it
          // undefined when the envelope omits it — consumers have a fallback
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
          // A timeout is not a human decision. Drop the card without showing
          // the "user chose deny" resolved indicator, which would be false.
          if (pending && !rec.timed_out) {
            resolvedApprovals.value.set(approvalId, {
              decision,
              agentId: pending.agent_id,
              approval: pending,
            })
            // Resolved approvals only serve brief UI feedback (requirement
            // 6): auto-deleted after 60s; when over the cap, evict the oldest
            // by insertion order (Map iteration order) to prevent growth over
            // long sessions.
            setTimeout(() => resolvedApprovals.value.delete(approvalId), 60_000)
            while (resolvedApprovals.value.size > 20) {
              const oldest = resolvedApprovals.value.keys().next().value
              if (oldest === undefined) break
              resolvedApprovals.value.delete(oldest)
            }
          }
        }
        if (evt.type === 'room.cancelled') {
          // Only clear the transient state of the room named in the event
          // instead of clearing everything — other background rooms may still
          // be working normally
          const roomId = evt.room_id ?? ''
          if (roomId) clearRoomTransient(roomId)
        }
        if (evt.type === 'agent.cancelled') {
          // Targeted cleanup: backend stopped one agent's turn context, so
          // remove only that agent's thinking / streaming entries.
          const rec = asRecord(evt.data)
          const roomId = evt.room_id ?? String(rec?.room_id ?? '')
          const agentId = evt.agent_id ?? String(rec?.agent_id ?? '')
          if (roomId && agentId) clearAgentTransient(roomId, agentId)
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
      // On SSE reconnect: reconcile — transient events during the
      // disconnection (streaming / thinking / waiting / approvals) are no
      // longer trustworthy, so invalidate them all locally and rebuild
      // authoritative state from the server:
      //   1. Clear streaming / thinking / passed / waiting;
      //   2. Rebuild the pendingApprovals Map via listPendingApprovals;
      //   3. fetchRooms + re-fetch the current room's messages (existing behavior).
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
    // P2 requirement 1: load earlier messages
    loadingEarlier,
    hasMoreMessages,
    loadEarlierMessages,
    // Transient state: per-room structures + new accessors
    thinkingByRoom,
    passedByRoom,
    waitingRooms,
    thinkingInRoom,
    passedInRoom,
    passMetaInRoom,
    waitingIn,
    // Old API compat shim (current room view, read-only)
    thinkingAgents,
    passedAgents,
    waitingForReply,
    lastMessages,
    sseConnected,
    // Viewport state (requirement 3): reported by the render layer, gates markRead for the current room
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
    cancelAgent,
    applyContextCommand,
    clearAgentTransient,
    retryAgent,
    resolveApproval,
    findDirectRoom,
    openDirectChat,
    startSSE,
    stopSSE,
    subscribeEvents,
  }
})
