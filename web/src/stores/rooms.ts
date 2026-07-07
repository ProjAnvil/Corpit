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
} from '@/api/client'

export interface MessagePreview {
  content: string
  sender_id: string
  created_at: string
}

export const useRoomsStore = defineStore('rooms', () => {
  const rooms = ref<Room[]>([])
  const currentRoom = ref<Room | null>(null)
  const messages = ref<Message[]>([])
  const members = ref<RoomMember[]>([])
  const loading = ref(false)
  const sseSource = ref<EventSource | null>(null)

  /** Agents currently in "thinking" state in this room (sender_ids). */
  const thinkingAgents = ref<Set<string>>(new Set())

  /** Agents that decided to pass (agent_id → timestamp for animation). */
  const passedAgents = ref<Map<string, number>>(new Map())

  /** True after user sends a message, before any agent replies. */
  const waitingForReply = ref(false)

  /** Last message preview per room, keyed by room ID. */
  const lastMessages = ref<Map<string, MessagePreview>>(new Map())

  /** SSE connection state: true = connected, false = disconnected/reconnecting */
  const sseConnected = ref(true)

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

  const sortedRooms = computed(() =>
    [...rooms.value].sort(
      (a, b) => new Date(b.created_at).getTime() - new Date(a.created_at).getTime(),
    ),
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
      // Fetch last message preview for each room in parallel
      fetchLastMessages(res.rooms.map((r) => r.id))
    } catch {
      // silent
    }
  }

  /** Fetch the most recent message for each room to populate previews. */
  async function fetchLastMessages(roomIds: string[]) {
    const batches = roomIds.map(async (roomId) => {
      try {
        const res = await listMessages(roomId, undefined, 1)
        const msgs = res.items ?? []
        const m = msgs.length > 0 ? msgs[msgs.length - 1] : undefined
        if (m) {
          lastMessages.value.set(roomId, {
            content: m.content,
            sender_id: m.sender_id,
            created_at: m.created_at,
          })
        }
      } catch {
        // silent
      }
    })
    await Promise.all(batches)
  }

  async function selectRoom(roomId: string) {
    loading.value = true
    thinkingAgents.value.clear()
    passedAgents.value.clear()
    waitingForReply.value = false
    // Bug fix: failed streaming entries persist until manual retry; without
    // cleanup, switching rooms would accumulate entries from every room the
    // user has visited (the global streamingMessages Map is not scoped per
    // room). Delete entries that belong to a room other than the one being
    // selected. Entries for the target room are preserved so in-flight
    // streaming / retrying / failed state carries over after the switch.
    for (const [msgId, entry] of streamingMessages.value) {
      if (entry.roomId !== roomId) {
        streamingMessages.value.delete(msgId)
      }
    }
    try {
      currentRoom.value = await getRoom(roomId)
      // Use Promise.allSettled to avoid losing messages if members fetch fails
      const [msgResult, memResult] = await Promise.allSettled([
        listMessages(roomId, undefined, 100),
        listRoomMembers(roomId),
      ])
      if (msgResult.status === 'fulfilled') {
        messages.value = msgResult.value.items ?? []
      } else {
        messages.value = []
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
    waitingForReply.value = true
    lastMessages.value.set(roomId, {
      content: msg.content,
      sender_id: msg.sender_id,
      created_at: msg.created_at,
    })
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
    // Immediately clear local indicators
    thinkingAgents.value.clear()
    streamingMessages.value.clear()
    waitingForReply.value = false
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
            // Agent replied — clear waiting state
            if (data.sender_id !== 'user' && data.sender_id !== 'human' && data.sender_id !== 'system') {
              waitingForReply.value = false
            }
            // Mark as read since we're in this room
            apiMarkRoomRead(data.room_id).catch(() => {})
          } else {
            // Increment unread for other rooms
            const room = rooms.value.find((r) => r.id === data.room_id)
            if (room) {
              room.unread_count = (room.unread_count ?? 0) + 1
            }
          }
          // Clear thinking state for this sender
          thinkingAgents.value.delete(data.sender_id)
        }
        if (evt.type === 'agent.thinking' && currentRoom.value) {
          const rec = asRecord(evt.data)
          if (!rec) return
          const agentId = String(rec.agent_id ?? '')
          const roomId = String(rec.room_id ?? '')
          if (roomId === currentRoom.value.id) {
            thinkingAgents.value.add(agentId)
            passedAgents.value.delete(agentId)
            // Safety net: auto-clear thinking state after 2 minutes
            setTimeout(() => {
              thinkingAgents.value.delete(agentId)
            }, 120_000)
          }
        }
        if (evt.type === 'agent.passed' && currentRoom.value) {
          const rec = asRecord(evt.data)
          if (!rec) return
          const agentId = String(rec.agent_id ?? '')
          const roomId = String(rec.room_id ?? '')
          if (roomId === currentRoom.value.id) {
            thinkingAgents.value.delete(agentId)
            passedAgents.value.set(agentId, Date.now())
            // Auto-remove pass indicator after 3 seconds
            setTimeout(() => {
              passedAgents.value.delete(agentId)
            }, 3000)
          }
        }
        if (evt.type === 'agent.status_change' && currentRoom.value) {
          const agentId = evt.agent_id ?? ''
          const status = typeof evt.data === 'string' ? evt.data : ''
          if (agentId && status === 'idle') {
            thinkingAgents.value.delete(agentId)
          }
        }
        if (evt.type === 'stream.delta' && currentRoom.value) {
          const rec = asRecord(evt.data)
          if (!rec) return
          const data = rec as unknown as StreamDeltaData
          const roomId = evt.room_id ?? ''
          if (roomId === currentRoom.value.id) {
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
            // Clear thinking indicator since we're actively streaming
            if (evt.agent_id) thinkingAgents.value.delete(evt.agent_id)
            waitingForReply.value = false
          }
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
        if (evt.type === 'agent.retry' && currentRoom.value) {
          const rec = asRecord(evt.data)
          if (!rec) return
          const data = rec as unknown as AgentRetryData
          const roomId = evt.room_id ?? ''
          if (roomId !== currentRoom.value.id) return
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
            if (evt.agent_id) thinkingAgents.value.delete(evt.agent_id)
          }
          waitingForReply.value = false
        }
        // DSN_30 §5.3.3: permanent failure → mark entry failed (if it exists)
        // or create a failed entry (one-shot path that never streamed). The
        // cancelled category is NOT delivered here (backend sends stream.end
        // silently for cancelled — §5.3.4), so we don't branch on it.
        if (evt.type === 'agent.failed' && currentRoom.value) {
          const rec = asRecord(evt.data)
          if (!rec) return
          const data = rec as unknown as AgentFailedData
          const roomId = evt.room_id ?? ''
          if (roomId !== currentRoom.value.id) return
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
          if (evt.agent_id) thinkingAgents.value.delete(evt.agent_id)
          waitingForReply.value = false
        }
        if (evt.type === 'tool.approval_needed') {
          const rec = asRecord(evt.data)
          if (!rec) return
          const data = rec as unknown as ToolApproval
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
          }
        }
        if (evt.type === 'room.cancelled' && currentRoom.value) {
          const roomId = evt.room_id ?? ''
          if (roomId === currentRoom.value.id) {
            thinkingAgents.value.clear()
            streamingMessages.value.clear()
            waitingForReply.value = false
            passedAgents.value.clear()
          }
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
      // On SSE reconnect: refresh rooms to recover any events missed during the gap
      onReconnect: () => {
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
    thinkingAgents,
    passedAgents,
    waitingForReply,
    lastMessages,
    sseConnected,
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
