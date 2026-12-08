import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { setActivePinia, createPinia } from 'pinia'
import { useRoomsStore } from '../rooms'
import type { SSEEvent } from '@/types'

vi.mock('@/api/client', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/api/client')>()
  // Anything this test does not stub explicitly becomes a vi.fn() instead
  // of the real client: a missed stub then fails loudly rather than
  // firing a real request that the store may swallow.
  const auto = Object.fromEntries(Object.keys(actual).map((k) => [k, vi.fn()]))
  return {
    ...auto,

    listRooms: vi.fn(),
    getRoom: vi.fn(),
    listMessages: vi.fn(),
    listRoomMembers: vi.fn(),
    sendMessage: vi.fn(),
    createRoom: vi.fn(),
    addRoomMember: vi.fn(),
    archiveRoom: vi.fn(),
    markRoomRead: vi.fn(),
    searchMessages: vi.fn(),
    cancelRoom: vi.fn(),
    retryAgent: vi.fn(),
    connectSSE: vi.fn(),
    resolveToolApproval: vi.fn(),
    listPendingApprovals: vi.fn(),

  }
})

import {
  connectSSE,
  getRoom,
  listMessages,
  listRoomMembers,
  listRooms as listRoomsMock,
  listPendingApprovals as listPendingApprovalsMock,
  markRoomRead,
  sendMessage as sendMessageMock,
  cancelRoom as apiCancelRoom,
} from '@/api/client'

/**
 * Per-room transient state (refactor) — behavioral spec for requirements 1 + 2.
 *
 * Background: thinkingAgents / passedAgents / waitingForReply used to live
 * only in "current room" scope (SSE handlers gated writes by
 * roomId === currentRoom.id), so background rooms lost all their transient
 * state. This spec pins down the new semantics:
 *
 *   1. SSE handlers always write to per-room structures keyed by the event's roomId;
 *   2. Old export names (thinkingAgents etc.) degrade to a computed shim of the "current room view";
 *   3. streaming / retry / failed states are also ungated; selectRoom no longer deletes entries;
 *   4. room.cancelled / cancelRoom clean up per room instead of clearing everything.
 */
describe('rooms store — per-room transient state (req 1+2)', () => {
  let onEventCb: ((evt: SSEEvent) => void) | null = null
  let onReconnectCb: (() => void) | null = null

  beforeEach(() => {
    setActivePinia(createPinia())
    onEventCb = null
    onReconnectCb = null
    vi.mocked(connectSSE).mockImplementation((opts: any) => {
      onEventCb = opts.onEvent
      onReconnectCb = opts.onReconnect
      return { close: vi.fn() } as any
    })
    vi.mocked(getRoom).mockImplementation(async (id: string) => ({
      id,
      name: id,
      purpose: '',
      room_type: 'group',
      phase: 'active',
      status: 'active',
      created_by: 'u',
      created_at: '2024-01-01T00:00:00Z',
      orchestration_mode: 'freeform',
    } as any))
    vi.mocked(listMessages).mockResolvedValue({ items: [] } as any)
    vi.mocked(listRoomMembers).mockResolvedValue({ members: [] } as any)
    vi.mocked(markRoomRead).mockResolvedValue(undefined as any)
  })

  function dispatch(evt: SSEEvent) {
    if (!onEventCb) throw new Error('SSE not started')
    onEventCb(evt)
  }

  async function enterRoom(store: ReturnType<typeof useRoomsStore>, roomId: string) {
    await store.selectRoom(roomId)
    store.startSSE()
  }

  // ------------------------------------------------------------------
  // Requirement 1: per-room thinking / passed / waiting
  // ------------------------------------------------------------------

  it('agent.thinking writes to a background room per-room set (no longer gated by currentRoom)', async () => {
    const store = useRoomsStore()
    await enterRoom(store, 'r1')

    // thinking event for background room r2 — the old implementation dropped it outright
    dispatch({
      type: 'agent.thinking',
      room_id: 'r2',
      agent_id: 'a2',
      data: { agent_id: 'a2', room_id: 'r2' },
    } as SSEEvent)

    expect(store.thinkingInRoom('r2').has('a2')).toBe(true)
    // The old API shim is a "current room view": r1's view doesn't include r2's agent
    expect(store.thinkingAgents.has('a2')).toBe(false)
  })

  it('thinkingAgents shim reflects the current room; switching rooms loses no room\'s thinking state', async () => {
    const store = useRoomsStore()
    await enterRoom(store, 'r1')

    dispatch({
      type: 'agent.thinking',
      room_id: 'r1',
      agent_id: 'a1',
      data: { agent_id: 'a1', room_id: 'r1' },
    } as SSEEvent)
    expect(store.thinkingAgents.has('a1')).toBe(true)

    // Switch to r2: r1's thinking must be kept (background); the shim switches to the r2 view
    await store.selectRoom('r2')
    expect(store.thinkingAgents.has('a1')).toBe(false)
    expect(store.thinkingInRoom('r1').has('a1')).toBe(true)
  })

  it('agent.thinking hard-timeout safety net is 10 minutes', async () => {
    vi.useFakeTimers()
    try {
      const store = useRoomsStore()
      await enterRoom(store, 'r1')

      dispatch({
        type: 'agent.thinking',
        room_id: 'r1',
        agent_id: 'a1',
        data: { agent_id: 'a1', room_id: 'r1' },
      } as SSEEvent)

      vi.advanceTimersByTime(9 * 60_000)
      expect(store.thinkingInRoom('r1').has('a1')).toBe(true)

      vi.advanceTimersByTime(60_000) // 10 minutes total
      expect(store.thinkingInRoom('r1').has('a1')).toBe(false)
    } finally {
      vi.useRealTimers()
    }
  })

  it('agent.passed writes to a background room per-room Map; the shim only sees the current room', async () => {
    const store = useRoomsStore()
    await enterRoom(store, 'r1')

    dispatch({
      type: 'agent.passed',
      room_id: 'r2',
      agent_id: 'a2',
      data: { agent_id: 'a2', room_id: 'r2' },
    } as SSEEvent)

    expect(store.passedInRoom('r2').has('a2')).toBe(true)
    expect(store.passedAgents.has('a2')).toBe(false)
  })

  it('agent.passed hint persists until the same agent thinks again', async () => {
    const store = useRoomsStore()
    await enterRoom(store, 'r1')
    vi.useFakeTimers()
    try {
      dispatch({
        type: 'agent.passed',
        room_id: 'r1',
        agent_id: 'a1',
        data: { agent_id: 'a1', room_id: 'r1' },
      } as SSEEvent)

      vi.advanceTimersByTime(10_000)
      expect(store.passedInRoom('r1').has('a1')).toBe(true)

      dispatch({
        type: 'agent.thinking',
        room_id: 'r1',
        agent_id: 'a1',
        data: { agent_id: 'a1', room_id: 'r1' },
      } as SSEEvent)
      expect(store.passedInRoom('r1').has('a1')).toBe(false)
      expect(store.thinkingInRoom('r1').has('a1')).toBe(true)
    } finally {
      vi.useRealTimers()
    }
  })

  it('send marks per-room waiting; stream.delta only clears that room\'s waiting', async () => {
    const store = useRoomsStore()
    await enterRoom(store, 'r1')
    vi.mocked(sendMessageMock).mockResolvedValue({
      id: 'm-user',
      room_id: 'r1',
      sender_id: 'user',
      type: 'text',
      content: 'hi',
      created_at: '2024-01-01T00:00:00Z',
    } as any)

    await store.send('r1', 'hi')
    expect(store.waitingIn('r1')).toBe(true)
    expect(store.waitingForReply).toBe(true)

    // A background room r2's stream.delta must not clear r1's waiting
    dispatch({
      type: 'stream.delta',
      room_id: 'r2',
      agent_id: 'a2',
      data: { message_id: 'm2', delta: 'x', block_type: 'text' },
    } as SSEEvent)
    expect(store.waitingIn('r1')).toBe(true)

    // A current-room r1 stream.delta clears r1's waiting
    dispatch({
      type: 'stream.delta',
      room_id: 'r1',
      agent_id: 'a1',
      data: { message_id: 'm1', delta: 'x', block_type: 'text' },
    } as SSEEvent)
    expect(store.waitingIn('r1')).toBe(false)
  })

  it('agent.status_change idle removes the agent from every room\'s thinking set', async () => {
    const store = useRoomsStore()
    await enterRoom(store, 'r1')

    dispatch({
      type: 'agent.thinking',
      room_id: 'r1',
      agent_id: 'a1',
      data: { agent_id: 'a1', room_id: 'r1' },
    } as SSEEvent)
    dispatch({
      type: 'agent.thinking',
      room_id: 'r2',
      agent_id: 'a1',
      data: { agent_id: 'a1', room_id: 'r2' },
    } as SSEEvent)
    expect(store.thinkingInRoom('r1').has('a1')).toBe(true)
    expect(store.thinkingInRoom('r2').has('a1')).toBe(true)

    dispatch({ type: 'agent.status_change', agent_id: 'a1', data: 'idle' } as SSEEvent)
    expect(store.thinkingInRoom('r1').has('a1')).toBe(false)
    expect(store.thinkingInRoom('r2').has('a1')).toBe(false)
  })

  it('room.message clears the sender\'s thinking state per room', async () => {
    const store = useRoomsStore()
    await enterRoom(store, 'r1')

    dispatch({
      type: 'agent.thinking',
      room_id: 'r2',
      agent_id: 'a2',
      data: { agent_id: 'a2', room_id: 'r2' },
    } as SSEEvent)

    // A message arrives for r2 (background room) — event-driven cleanup must cover background rooms too
    dispatch({
      type: 'room.message',
      room_id: 'r2',
      agent_id: 'a2',
      data: {
        id: 'msg-2',
        room_id: 'r2',
        sender_id: 'a2',
        type: 'text',
        content: 'done',
        created_at: '2024-01-01T00:00:01Z',
      },
    } as SSEEvent)

    expect(store.thinkingInRoom('r2').has('a2')).toBe(false)
  })

  // ------------------------------------------------------------------
  // Requirement 2: ungated streaming / retry / failed
  // ------------------------------------------------------------------

  it('stream.delta writes a streaming entry for a background room', async () => {
    const store = useRoomsStore()
    await enterRoom(store, 'r1')

    dispatch({
      type: 'stream.delta',
      room_id: 'r2',
      agent_id: 'a2',
      data: { message_id: 'm2', delta: 'background', block_type: 'text' },
    } as SSEEvent)

    const entry = store.streamingMessages.get('m2')
    expect(entry).toBeDefined()
    expect(entry?.roomId).toBe('r2')
    expect(entry?.content).toBe('background')
    expect(entry?.status).toBe('streaming')
  })

  it('agent.retry creates a retrying entry for a background room', async () => {
    const store = useRoomsStore()
    await enterRoom(store, 'r1')

    dispatch({
      type: 'agent.retry',
      room_id: 'r2',
      agent_id: 'a2',
      data: {
        message_id: 'm2',
        attempt: 1,
        max_attempts: 3,
        category: 'rate_limited',
        will_retry: true,
      },
    } as SSEEvent)

    const entry = store.streamingMessages.get('m2')
    expect(entry?.status).toBe('retrying')
    expect(entry?.roomId).toBe('r2')
  })

  it('agent.failed marks the failed entry for a background room', async () => {
    const store = useRoomsStore()
    await enterRoom(store, 'r1')

    dispatch({
      type: 'stream.delta',
      room_id: 'r2',
      agent_id: 'a2',
      data: { message_id: 'm2', delta: 'partial', block_type: 'text' },
    } as SSEEvent)
    dispatch({
      type: 'agent.failed',
      room_id: 'r2',
      agent_id: 'a2',
      data: { message_id: 'm2', category: 'timeout', message: 'boom', retryable: true },
    } as SSEEvent)

    const entry = store.streamingMessages.get('m2')
    expect(entry?.status).toBe('failed')
    expect(entry?.roomId).toBe('r2')
    expect(entry?.content).toBe('partial')
  })

  it('selectRoom no longer deletes any room\'s streaming entries', async () => {
    const store = useRoomsStore()
    await enterRoom(store, 'r1')

    dispatch({
      type: 'agent.failed',
      room_id: 'r1',
      agent_id: 'a1',
      data: { message_id: 'm1', category: 'unknown', message: 'x', retryable: false },
    } as SSEEvent)
    dispatch({
      type: 'stream.delta',
      room_id: 'r2',
      agent_id: 'a2',
      data: { message_id: 'm2', delta: 'live', block_type: 'text' },
    } as SSEEvent)

    await store.selectRoom('r2')

    expect(store.streamingMessages.has('m1')).toBe(true)
    expect(store.streamingMessages.has('m2')).toBe(true)
  })

  it('room.cancelled only clears that room\'s streaming/thinking/waiting; other rooms unaffected', async () => {
    const store = useRoomsStore()
    await enterRoom(store, 'r1')

    dispatch({
      type: 'stream.delta',
      room_id: 'r1',
      agent_id: 'a1',
      data: { message_id: 'm1', delta: 'x', block_type: 'text' },
    } as SSEEvent)
    dispatch({
      type: 'agent.thinking',
      room_id: 'r1',
      agent_id: 'a1',
      data: { agent_id: 'a1', room_id: 'r1' },
    } as SSEEvent)
    dispatch({
      type: 'stream.delta',
      room_id: 'r2',
      agent_id: 'a2',
      data: { message_id: 'm2', delta: 'y', block_type: 'text' },
    } as SSEEvent)
    dispatch({
      type: 'agent.thinking',
      room_id: 'r2',
      agent_id: 'a2',
      data: { agent_id: 'a2', room_id: 'r2' },
    } as SSEEvent)

    dispatch({ type: 'room.cancelled', room_id: 'r2' } as SSEEvent)

    // r2 is cleared
    expect(store.streamingMessages.has('m2')).toBe(false)
    expect(store.thinkingInRoom('r2').size).toBe(0)
    expect(store.waitingIn('r2')).toBe(false)
    // r1 is intact
    expect(store.streamingMessages.has('m1')).toBe(true)
    expect(store.thinkingInRoom('r1').has('a1')).toBe(true)
  })

  it('cancelRoom local cleanup only clears the target room\'s entries', async () => {
    vi.mocked(apiCancelRoom).mockResolvedValue({ ok: true })
    const store = useRoomsStore()
    await enterRoom(store, 'r1')

    dispatch({
      type: 'stream.delta',
      room_id: 'r1',
      agent_id: 'a1',
      data: { message_id: 'm1', delta: 'x', block_type: 'text' },
    } as SSEEvent)
    dispatch({
      type: 'stream.delta',
      room_id: 'r2',
      agent_id: 'a2',
      data: { message_id: 'm2', delta: 'y', block_type: 'text' },
    } as SSEEvent)
    dispatch({
      type: 'agent.thinking',
      room_id: 'r2',
      agent_id: 'a2',
      data: { agent_id: 'a2', room_id: 'r2' },
    } as SSEEvent)

    await store.cancelRoom('r1')

    expect(store.streamingMessages.has('m1')).toBe(false)
    expect(store.streamingMessages.has('m2')).toBe(true)
    expect(store.thinkingInRoom('r2').has('a2')).toBe(true)
  })
})

/**
 * Requirement 3: viewport-gated markRead.
 *
 * When an SSE room.message arrives for the current room, apiMarkRoomRead is
 * called only if "the viewport is pinned to the bottom AND the page is
 * visible AND the viewport is tracking the current room"; otherwise take the
 * same path as background rooms and increment that room's unread_count.
 * Messages sent by send() don't count as unread.
 */
describe('rooms store — viewport-gated markRead (req 3)', () => {
  let onEventCb: ((evt: SSEEvent) => void) | null = null

  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
    onEventCb = null
    vi.mocked(connectSSE).mockImplementation((opts: any) => {
      onEventCb = opts.onEvent
      return { close: vi.fn() } as any
    })
    vi.mocked(getRoom).mockImplementation(async (id: string) => ({
      id,
      name: id,
      purpose: '',
      room_type: 'group',
      phase: 'active',
      status: 'active',
      created_by: 'u',
      created_at: '2024-01-01T00:00:00Z',
      orchestration_mode: 'freeform',
    } as any))
    vi.mocked(listMessages).mockResolvedValue({ items: [] } as any)
    vi.mocked(listRoomMembers).mockResolvedValue({ members: [] } as any)
    vi.mocked(markRoomRead).mockResolvedValue(undefined as any)
  })

  function dispatch(evt: SSEEvent) {
    if (!onEventCb) throw new Error('SSE not started')
    onEventCb(evt)
  }

  function agentMessage(roomId: string, id = 'm-agent') {
    return {
      type: 'room.message',
      room_id: roomId,
      data: {
        id,
        room_id: roomId,
        sender_id: 'a1',
        type: 'text',
        content: 'reply',
        created_at: '2024-01-01T00:00:02Z',
      },
    } as SSEEvent
  }

  async function enterRoom(store: ReturnType<typeof useRoomsStore>, roomId: string) {
    store.rooms = [
      { id: roomId, unread_count: 0 } as any,
      { id: 'other', unread_count: 0 } as any,
    ]
    await store.selectRoom(roomId)
    store.startSSE()
  }

  it('viewport starts with atBottom/visible true; setViewport supports partial updates', async () => {
    const store = useRoomsStore()
    expect(store.viewport.atBottom).toBe(true)
    expect(store.viewport.visible).toBe(true)
    expect(store.viewport.roomId).toBe('')

    store.setViewport({ roomId: 'r1', atBottom: false })
    expect(store.viewport).toEqual({ roomId: 'r1', atBottom: false, visible: true })
  })

  it('viewport at bottom and visible: current-room message triggers markRoomRead without adding unread', async () => {
    const store = useRoomsStore()
    await enterRoom(store, 'r1')
    store.setViewport({ roomId: 'r1' }) // atBottom/visible default to true

    dispatch(agentMessage('r1'))

    expect(markRoomRead).toHaveBeenCalledWith('r1')
    expect((store.rooms.find((r) => r.id === 'r1') as any).unread_count).toBe(0)
  })

  it('viewport not at bottom: current-room message skips markRead and increments that room\'s unread', async () => {
    const store = useRoomsStore()
    await enterRoom(store, 'r1')
    store.setViewport({ roomId: 'r1', atBottom: false })
    // enterRoom's selectRoom already did the "mark read on room entry"; no more calls should happen
    const callsAfterEnter = vi.mocked(markRoomRead).mock.calls.length

    dispatch(agentMessage('r1'))

    expect(vi.mocked(markRoomRead).mock.calls.length).toBe(callsAfterEnter)
    expect((store.rooms.find((r) => r.id === 'r1') as any).unread_count).toBe(1)
    // The message itself still goes into the current room's list (only the read receipt is gated)
    expect(store.messages.some((m) => m.id === 'm-agent')).toBe(true)
  })

  it('page not visible: current-room message skips markRead and increments that room\'s unread', async () => {
    const store = useRoomsStore()
    await enterRoom(store, 'r1')
    store.setViewport({ roomId: 'r1', visible: false })
    const callsAfterEnter = vi.mocked(markRoomRead).mock.calls.length

    dispatch(agentMessage('r1'))

    expect(vi.mocked(markRoomRead).mock.calls.length).toBe(callsAfterEnter)
    expect((store.rooms.find((r) => r.id === 'r1') as any).unread_count).toBe(1)
  })

  it('viewport still tracking the old room: new current room\'s message adds no read, unread+1', async () => {
    const store = useRoomsStore()
    await enterRoom(store, 'r1')
    // viewport.roomId is still r2 from before the switch (the consumer hasn't updated the viewport yet)
    store.setViewport({ roomId: 'r2' })
    const callsAfterEnter = vi.mocked(markRoomRead).mock.calls.length

    dispatch(agentMessage('r1'))

    expect(vi.mocked(markRoomRead).mock.calls.length).toBe(callsAfterEnter)
    expect((store.rooms.find((r) => r.id === 'r1') as any).unread_count).toBe(1)
  })

  it('background room message does unread+1 (existing path)', async () => {
    const store = useRoomsStore()
    await enterRoom(store, 'r1')
    const callsAfterEnter = vi.mocked(markRoomRead).mock.calls.length

    dispatch(agentMessage('other', 'm-other'))

    expect(vi.mocked(markRoomRead).mock.calls.length).toBe(callsAfterEnter)
    expect((store.rooms.find((r) => r.id === 'other') as any).unread_count).toBe(1)
  })

  it('own message in the current room with viewport not at bottom counts as no unread', async () => {
    const store = useRoomsStore()
    await enterRoom(store, 'r1')
    store.setViewport({ roomId: 'r1', atBottom: false })
    const callsAfterEnter = vi.mocked(markRoomRead).mock.calls.length

    // SSE echo of the message the user just sent
    dispatch({
      type: 'room.message',
      room_id: 'r1',
      data: {
        id: 'm-user-echo',
        room_id: 'r1',
        sender_id: 'user',
        type: 'text',
        content: 'my own msg',
        created_at: '2024-01-01T00:00:03Z',
      },
    } as SSEEvent)

    expect(vi.mocked(markRoomRead).mock.calls.length).toBe(callsAfterEnter)
    expect((store.rooms.find((r) => r.id === 'r1') as any).unread_count).toBe(0)
  })

  it('selectRoom still marks read when entering a room (not gated by viewport)', async () => {
    const store = useRoomsStore()
    store.rooms = [{ id: 'r1', unread_count: 7 } as any]
    store.setViewport({ roomId: 'other', atBottom: false, visible: false })

    await store.selectRoom('r1')

    expect(markRoomRead).toHaveBeenCalledWith('r1')
    expect((store.rooms.find((r) => r.id === 'r1') as any).unread_count).toBe(0)
  })
})

/**
 * Requirement 4: approval room_id. When the tool.approval_needed SSE envelope
 * carries room_id (the same field as stream.delta), write it into
 * ToolApproval.room_id before putting it into the Map so consumers (the
 * approval center) can attribute per room; when absent, leave the field
 * unset — consumers have a fallback.
 */
describe('rooms store — approval room_id (req 4)', () => {
  let onEventCb: ((evt: SSEEvent) => void) | null = null

  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
    onEventCb = null
    vi.mocked(connectSSE).mockImplementation((opts: any) => {
      onEventCb = opts.onEvent
      return { close: vi.fn() } as any
    })
  })

  function dispatch(evt: SSEEvent) {
    if (!onEventCb) throw new Error('SSE not started')
    onEventCb(evt)
  }

  function approvalEvent(approvalId: string, roomId?: string) {
    return {
      type: 'tool.approval_needed',
      room_id: roomId,
      agent_id: 'a1',
      data: {
        approval_id: approvalId,
        agent_name: 'Alice',
        tool_name: 'Write',
        input: { path: '/tmp/x' },
        boundary_key: '/outside/A',
        created_at: '2024-01-01T00:00:00Z',
      },
    } as SSEEvent
  }

  it('SSE envelope with room_id: the approval entering the Map carries room_id', () => {
    const store = useRoomsStore()
    store.startSSE()

    dispatch(approvalEvent('ap-1', 'r9'))

    const approval = store.pendingApprovals.get('ap-1')
    expect(approval).toBeDefined()
    expect(approval?.room_id).toBe('r9')
  })

  it('SSE envelope missing room_id: approval still enters the Map with room_id empty', () => {
    const store = useRoomsStore()
    store.startSSE()

    dispatch(approvalEvent('ap-2'))

    const approval = store.pendingApprovals.get('ap-2')
    expect(approval).toBeDefined()
    expect(approval?.room_id).toBeUndefined()
  })
})

/**
 * Requirement 5: reconnect reconciliation onReconnect. Local transient state
 * may have drifted after a reconnect (events lost during the gap), so
 * invalidate and reset everything, and:
 *   - call listPendingApprovals (GET /tool-approvals) to rebuild pendingApprovals;
 *   - keep the existing fetchRooms + current-room message re-fetch.
 */
describe('rooms store — onReconnect reconciliation (req 5)', () => {
  let onEventCb: ((evt: SSEEvent) => void) | null = null
  let onReconnectCb: (() => void) | null = null

  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
    onEventCb = null
    onReconnectCb = null
    vi.mocked(connectSSE).mockImplementation((opts: any) => {
      onEventCb = opts.onEvent
      onReconnectCb = opts.onReconnect
      return { close: vi.fn() } as any
    })
    vi.mocked(getRoom).mockImplementation(async (id: string) => ({
      id,
      name: id,
      purpose: '',
      room_type: 'group',
      phase: 'active',
      status: 'active',
      created_by: 'u',
      created_at: '2024-01-01T00:00:00Z',
      orchestration_mode: 'freeform',
    } as any))
    vi.mocked(listMessages).mockResolvedValue({ items: [] } as any)
    vi.mocked(listRoomMembers).mockResolvedValue({ members: [] } as any)
    vi.mocked(markRoomRead).mockResolvedValue(undefined as any)
    vi.mocked(listRoomsMock).mockResolvedValue({ rooms: [] } as any)
  })

  function dispatch(evt: SSEEvent) {
    if (!onEventCb) throw new Error('SSE not started')
    onEventCb(evt)
  }

  it('clears transient state and rebuilds pendingApprovals via listPendingApprovals', async () => {
    vi.mocked(listPendingApprovalsMock).mockResolvedValue({
      approvals: [
        {
          id: 'ap-new',
          agent_id: 'a1',
          agent_name: 'Alice',
          tool_name: 'Write',
          input: {},
          created_at: '2024-01-01T00:00:00Z',
        },
      ],
    } as any)

    const store = useRoomsStore()
    await store.selectRoom('r1')
    store.startSSE()

    // Seed stale pre-reconnect state
    dispatch({
      type: 'stream.delta',
      room_id: 'r1',
      agent_id: 'a1',
      data: { message_id: 'm1', delta: 'stale', block_type: 'text' },
    } as SSEEvent)
    store.pendingApprovals.set('ap-stale', {
      id: 'ap-stale',
      agent_id: 'a1',
      agent_name: 'Alice',
      tool_name: 'Bash',
      input: {},
      created_at: '2024-01-01T00:00:00Z',
    })

    onReconnectCb!()
    // onReconnect is fire-and-forget async internally; flush microtasks
    await Promise.resolve()
    await Promise.resolve()

    expect(listPendingApprovalsMock).toHaveBeenCalledTimes(1)
    expect(store.streamingMessages.size).toBe(0)
    expect(store.thinkingByRoom.size).toBe(0)
    expect(store.passedByRoom.size).toBe(0)
    expect(store.waitingRooms.size).toBe(0)
    // Stale pending entries are replaced by the server's authoritative list
    expect(store.pendingApprovals.has('ap-stale')).toBe(false)
    expect(store.pendingApprovals.get('ap-new')?.tool_name).toBe('Write')
  })

  it('reconnect keeps fetchRooms + current-room message re-fetch', async () => {
    const store = useRoomsStore()
    await store.selectRoom('r1')
    store.startSSE()
    vi.mocked(listMessages).mockClear()

    onReconnectCb!()
    await Promise.resolve()
    await Promise.resolve()

    expect(listRoomsMock).toHaveBeenCalled()
    expect(listMessages).toHaveBeenCalledWith('r1', undefined, 100)
  })
})

/**
 * Requirement 6: resolvedApprovals TTL + cap. Resolved approvals only serve
 * brief UI feedback (approved/denied animation); writing one starts a 60s
 * deletion timer; when the Map exceeds 20 entries, evict the oldest by
 * insertion order to prevent unbounded memory growth over long sessions.
 */
describe('rooms store — resolvedApprovals TTL + cap (req 6)', () => {
  let onEventCb: ((evt: SSEEvent) => void) | null = null

  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
    onEventCb = null
    vi.mocked(connectSSE).mockImplementation((opts: any) => {
      onEventCb = opts.onEvent
      return { close: vi.fn() } as any
    })
  })

  function dispatch(evt: SSEEvent) {
    if (!onEventCb) throw new Error('SSE not started')
    onEventCb(evt)
  }

  function seedPending(store: ReturnType<typeof useRoomsStore>, id: string) {
    store.pendingApprovals.set(id, {
      id,
      agent_id: 'a1',
      agent_name: 'Alice',
      tool_name: 'Write',
      input: {},
      created_at: '2024-01-01T00:00:00Z',
    })
  }

  function resolveEvent(approvalId: string) {
    return {
      type: 'tool.approval_resolved',
      data: { approval_id: approvalId, decision: 'allow' },
    } as SSEEvent
  }

  it('drops a timed-out approval without claiming the human denied it', () => {
    const store = useRoomsStore()
    store.startSSE()
    seedPending(store, 'ap-timeout')

    dispatch({
      type: 'tool.approval_resolved',
      data: { approval_id: 'ap-timeout', decision: 'deny', timed_out: true },
    } as SSEEvent)

    expect(store.pendingApprovals.has('ap-timeout')).toBe(false)
    expect(store.resolvedApprovals.has('ap-timeout')).toBe(false)
  })

  it('resolved approval auto-deletes after 60 seconds (TTL)', async () => {
    vi.useFakeTimers()
    try {
      const store = useRoomsStore()
      store.startSSE()

      seedPending(store, 'ap-1')
      dispatch(resolveEvent('ap-1'))
      expect(store.resolvedApprovals.has('ap-1')).toBe(true)

      vi.advanceTimersByTime(59_000)
      expect(store.resolvedApprovals.has('ap-1')).toBe(true)

      vi.advanceTimersByTime(1_000) // full 60s
      expect(store.resolvedApprovals.has('ap-1')).toBe(false)
    } finally {
      vi.useRealTimers()
    }
  })

  it('evicts the oldest by insertion order past 20 entries (cap)', async () => {
    const store = useRoomsStore()
    store.startSSE()

    for (let i = 1; i <= 21; i++) {
      const id = `ap-${i}`
      seedPending(store, id)
      dispatch(resolveEvent(id))
    }

    expect(store.resolvedApprovals.size).toBe(20)
    // Oldest ap-1 evicted; ap-2..ap-21 kept
    expect(store.resolvedApprovals.has('ap-1')).toBe(false)
    expect(store.resolvedApprovals.has('ap-2')).toBe(true)
    expect(store.resolvedApprovals.has('ap-21')).toBe(true)
  })
})

/**
 * Requirement 7: sortedRooms ordered by activity. The sort key prefers the
 * created_at of the room's last message (lastMessages), falling back to
 * room.created_at when there's no preview — new messages should push
 * "earlier-created" rooms toward the top of the list.
 */
describe('rooms store — sortedRooms by activity (req 7)', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
  })

  function room(id: string, createdAt: string) {
    return {
      id,
      name: id,
      purpose: '',
      room_type: 'group',
      phase: 'active',
      status: 'active',
      created_by: 'u',
      created_at: createdAt,
      orchestration_mode: 'freeform',
    } as any
  }

  it('room with a newer last message sorts first, even if created earlier', () => {
    const store = useRoomsStore()
    // "old" was created earlier but has the newest message; "new" was created later but has no messages
    store.rooms = [
      room('old-but-active', '2024-01-01T00:00:00Z'),
      room('new-but-quiet', '2024-06-01T00:00:00Z'),
    ]
    store.lastMessages.set('old-but-active', {
      content: 'fresh',
      sender_id: 'a1',
      created_at: '2024-09-01T00:00:00Z',
    })

    expect(store.sortedRooms.map((r) => r.id)).toEqual(['old-but-active', 'new-but-quiet'])
  })

  it('when both rooms have last messages, the newer message sorts first', () => {
    const store = useRoomsStore()
    store.rooms = [room('a', '2024-01-01T00:00:00Z'), room('b', '2024-02-01T00:00:00Z')]
    store.lastMessages.set('a', { content: 'x', sender_id: 'a1', created_at: '2024-03-01T00:00:00Z' })
    store.lastMessages.set('b', { content: 'y', sender_id: 'a1', created_at: '2024-08-01T00:00:00Z' })

    expect(store.sortedRooms.map((r) => r.id)).toEqual(['b', 'a'])
  })

  it('rooms without a last message fall back to created_at descending', () => {
    const store = useRoomsStore()
    store.rooms = [
      room('r1', '2024-01-01T00:00:00Z'),
      room('r2', '2024-06-01T00:00:00Z'),
      room('r3', '2024-03-01T00:00:00Z'),
    ]

    expect(store.sortedRooms.map((r) => r.id)).toEqual(['r2', 'r3', 'r1'])
  })
})
