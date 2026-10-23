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
 * 瞬态状态 per-room 化(重构)—— 需求 1 + 2 的行为规格。
 *
 * 背景:thinkingAgents / passedAgents / waitingForReply 原先只活在"当前房"
 * 作用域(SSE 处理器用 roomId === currentRoom.id 门控写入),导致后台房间的
 * 瞬态状态全部丢失。本规格钉住新语义:
 *
 *   1. SSE 处理器一律按事件里的 roomId 写入 per-room 结构;
 *   2. 旧导出名(thinkingAgents 等)退化为"当前房间视图"的 computed shim;
 *   3. streaming / retry / failed 状态同样去门控,selectRoom 不再删条目;
 *   4. room.cancelled / cancelRoom 按房清理,不再 clear 全部。
 */
describe('rooms store — per-room transient state (需求1+2)', () => {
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
  // 需求 1:per-room 化 thinking / passed / waiting
  // ------------------------------------------------------------------

  it('agent.thinking 写入后台房间的 per-room 集合(不再被 currentRoom 门控)', async () => {
    const store = useRoomsStore()
    await enterRoom(store, 'r1')

    // 后台房间 r2 的 thinking 事件 —— 旧实现直接丢弃
    dispatch({
      type: 'agent.thinking',
      room_id: 'r2',
      agent_id: 'a2',
      data: { agent_id: 'a2', room_id: 'r2' },
    } as SSEEvent)

    expect(store.thinkingInRoom('r2').has('a2')).toBe(true)
    // 旧 API shim 是"当前房间视图":r1 的视图不含 r2 的 agent
    expect(store.thinkingAgents.has('a2')).toBe(false)
  })

  it('thinkingAgents shim 反映当前房间,切房不丢任何房的 thinking 状态', async () => {
    const store = useRoomsStore()
    await enterRoom(store, 'r1')

    dispatch({
      type: 'agent.thinking',
      room_id: 'r1',
      agent_id: 'a1',
      data: { agent_id: 'a1', room_id: 'r1' },
    } as SSEEvent)
    expect(store.thinkingAgents.has('a1')).toBe(true)

    // 切到 r2:r1 的 thinking 必须保留(后台),shim 切到 r2 视图
    await store.selectRoom('r2')
    expect(store.thinkingAgents.has('a1')).toBe(false)
    expect(store.thinkingInRoom('r1').has('a1')).toBe(true)
  })

  it('agent.thinking 硬超时兜底为 10 分钟', async () => {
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

      vi.advanceTimersByTime(60_000) // 累计 10 分钟
      expect(store.thinkingInRoom('r1').has('a1')).toBe(false)
    } finally {
      vi.useRealTimers()
    }
  })

  it('agent.passed 写入后台房间的 per-room Map,shim 只看当前房', async () => {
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

  it('send 标记 per-room waiting;stream.delta 只清该房的 waiting', async () => {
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

    // 后台房 r2 的 stream.delta 不应清掉 r1 的 waiting
    dispatch({
      type: 'stream.delta',
      room_id: 'r2',
      agent_id: 'a2',
      data: { message_id: 'm2', delta: 'x', block_type: 'text' },
    } as SSEEvent)
    expect(store.waitingIn('r1')).toBe(true)

    // 当前房 r1 的 stream.delta 清 r1 的 waiting
    dispatch({
      type: 'stream.delta',
      room_id: 'r1',
      agent_id: 'a1',
      data: { message_id: 'm1', delta: 'x', block_type: 'text' },
    } as SSEEvent)
    expect(store.waitingIn('r1')).toBe(false)
  })

  it('agent.status_change idle 从所有房的 thinking 集合中移除该 agent', async () => {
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

  it('room.message 按房清理发送者的 thinking 状态', async () => {
    const store = useRoomsStore()
    await enterRoom(store, 'r1')

    dispatch({
      type: 'agent.thinking',
      room_id: 'r2',
      agent_id: 'a2',
      data: { agent_id: 'a2', room_id: 'r2' },
    } as SSEEvent)

    // r2 的消息到达(后台房)—— 事件驱动清理必须覆盖后台房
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
  // 需求 2:streaming / retry / failed 去门控
  // ------------------------------------------------------------------

  it('stream.delta 写入后台房间的 streaming 条目', async () => {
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

  it('agent.retry 为后台房间创建 retrying 条目', async () => {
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

  it('agent.failed 为后台房间标记 failed 条目', async () => {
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

  it('selectRoom 不再删除任何房间的 streaming 条目', async () => {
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

  it('room.cancelled 只清对应房的 streaming/thinking/waiting,不影响其他房', async () => {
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

    // r2 被清
    expect(store.streamingMessages.has('m2')).toBe(false)
    expect(store.thinkingInRoom('r2').size).toBe(0)
    expect(store.waitingIn('r2')).toBe(false)
    // r1 完好
    expect(store.streamingMessages.has('m1')).toBe(true)
    expect(store.thinkingInRoom('r1').has('a1')).toBe(true)
  })

  it('cancelRoom 本地清理只清目标房条目', async () => {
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
 * 需求 3:viewport 门控 markRead。
 *
 * SSE room.message 到达当前房时,只有"视口正停在底部且页面可见且 viewport
 * 追踪的就是当前房"才调 apiMarkRoomRead;否则与后台房同路,该房
 * unread_count+1。send() 自己发出的消息不算未读。
 */
describe('rooms store — viewport-gated markRead (需求3)', () => {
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

  it('viewport 初始 atBottom/visible 为 true,setViewport 支持部分更新', async () => {
    const store = useRoomsStore()
    expect(store.viewport.atBottom).toBe(true)
    expect(store.viewport.visible).toBe(true)
    expect(store.viewport.roomId).toBe('')

    store.setViewport({ roomId: 'r1', atBottom: false })
    expect(store.viewport).toEqual({ roomId: 'r1', atBottom: false, visible: true })
  })

  it('视口在底部且可见时,当前房消息触发 markRoomRead 且不加未读', async () => {
    const store = useRoomsStore()
    await enterRoom(store, 'r1')
    store.setViewport({ roomId: 'r1' }) // atBottom/visible 默认 true

    dispatch(agentMessage('r1'))

    expect(markRoomRead).toHaveBeenCalledWith('r1')
    expect((store.rooms.find((r) => r.id === 'r1') as any).unread_count).toBe(0)
  })

  it('视口不在底部时,当前房消息不 markRead,该房 unread+1', async () => {
    const store = useRoomsStore()
    await enterRoom(store, 'r1')
    store.setViewport({ roomId: 'r1', atBottom: false })
    // enterRoom 的 selectRoom 已做过一次"进入房间 markRead",之后不应再有
    const callsAfterEnter = vi.mocked(markRoomRead).mock.calls.length

    dispatch(agentMessage('r1'))

    expect(vi.mocked(markRoomRead).mock.calls.length).toBe(callsAfterEnter)
    expect((store.rooms.find((r) => r.id === 'r1') as any).unread_count).toBe(1)
    // 消息本身仍要进当前房消息列表(只有已读回执被门控)
    expect(store.messages.some((m) => m.id === 'm-agent')).toBe(true)
  })

  it('页面不可见时,当前房消息不 markRead,该房 unread+1', async () => {
    const store = useRoomsStore()
    await enterRoom(store, 'r1')
    store.setViewport({ roomId: 'r1', visible: false })
    const callsAfterEnter = vi.mocked(markRoomRead).mock.calls.length

    dispatch(agentMessage('r1'))

    expect(vi.mocked(markRoomRead).mock.calls.length).toBe(callsAfterEnter)
    expect((store.rooms.find((r) => r.id === 'r1') as any).unread_count).toBe(1)
  })

  it('viewport 追踪的还是旧房时,新当前房消息不加已读、unread+1', async () => {
    const store = useRoomsStore()
    await enterRoom(store, 'r1')
    // viewport.roomId 仍是切换前的 r2(消费端尚未更新 viewport)
    store.setViewport({ roomId: 'r2' })
    const callsAfterEnter = vi.mocked(markRoomRead).mock.calls.length

    dispatch(agentMessage('r1'))

    expect(vi.mocked(markRoomRead).mock.calls.length).toBe(callsAfterEnter)
    expect((store.rooms.find((r) => r.id === 'r1') as any).unread_count).toBe(1)
  })

  it('后台房消息 unread+1(原有路径)', async () => {
    const store = useRoomsStore()
    await enterRoom(store, 'r1')
    const callsAfterEnter = vi.mocked(markRoomRead).mock.calls.length

    dispatch(agentMessage('other', 'm-other'))

    expect(vi.mocked(markRoomRead).mock.calls.length).toBe(callsAfterEnter)
    expect((store.rooms.find((r) => r.id === 'other') as any).unread_count).toBe(1)
  })

  it('自己发的消息在当前房但视口不在底部时,不计未读', async () => {
    const store = useRoomsStore()
    await enterRoom(store, 'r1')
    store.setViewport({ roomId: 'r1', atBottom: false })
    const callsAfterEnter = vi.mocked(markRoomRead).mock.calls.length

    // SSE 回显用户自己刚 send 的消息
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

  it('selectRoom 进入房间时仍然 markRead(不受 viewport 门控)', async () => {
    const store = useRoomsStore()
    store.rooms = [{ id: 'r1', unread_count: 7 } as any]
    store.setViewport({ roomId: 'other', atBottom: false, visible: false })

    await store.selectRoom('r1')

    expect(markRoomRead).toHaveBeenCalledWith('r1')
    expect((store.rooms.find((r) => r.id === 'r1') as any).unread_count).toBe(0)
  })
})

/**
 * 需求 4:审批 room_id。tool.approval_needed 的 SSE 信封带 room_id 时
 * (与 stream.delta 同一字段),写入 ToolApproval.room_id 后再入 Map,
 * 消费端(审批中心)可按房归属;缺省时不写该字段,消费端有兜底。
 */
describe('rooms store — approval room_id (需求4)', () => {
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

  it('SSE 信封带 room_id 时,入 Map 的审批带 room_id', () => {
    const store = useRoomsStore()
    store.startSSE()

    dispatch(approvalEvent('ap-1', 'r9'))

    const approval = store.pendingApprovals.get('ap-1')
    expect(approval).toBeDefined()
    expect(approval?.room_id).toBe('r9')
  })

  it('SSE 信封缺 room_id 时,审批照常入 Map 且 room_id 为空', () => {
    const store = useRoomsStore()
    store.startSSE()

    dispatch(approvalEvent('ap-2'))

    const approval = store.pendingApprovals.get('ap-2')
    expect(approval).toBeDefined()
    expect(approval?.room_id).toBeUndefined()
  })
})

/**
 * 需求 5:重连对账 onReconnect。断线重连后本地瞬态状态可能已经失真
 * (期间事件丢失),全部作废重置,并:
 *   - 调 listPendingApprovals(GET /tool-approvals)重建 pendingApprovals;
 *   - 保留既有的 fetchRooms + 当前房消息重拉。
 */
describe('rooms store — onReconnect reconciliation (需求5)', () => {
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

  it('清空瞬态状态并经 listPendingApprovals 重建 pendingApprovals', async () => {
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

    // 塞入重连前的陈旧状态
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
    // onReconnect 内部是 fire-and-forget 的 async,flush 微任务
    await Promise.resolve()
    await Promise.resolve()

    expect(listPendingApprovalsMock).toHaveBeenCalledTimes(1)
    expect(store.streamingMessages.size).toBe(0)
    expect(store.thinkingByRoom.size).toBe(0)
    expect(store.passedByRoom.size).toBe(0)
    expect(store.waitingRooms.size).toBe(0)
    // 陈旧 pending 被服务器权威列表替换
    expect(store.pendingApprovals.has('ap-stale')).toBe(false)
    expect(store.pendingApprovals.get('ap-new')?.tool_name).toBe('Write')
  })

  it('重连时保留 fetchRooms + 当前房消息重拉', async () => {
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
 * 需求 6:resolvedApprovals TTL + 上限。已决审批只用于短暂的 UI 反馈
 * (打勾/驳回动画),写入即启动 60s 定时删除;Map 超过 20 条时按插入
 * 序淘汰最旧,防止长会话内存无限增长。
 */
describe('rooms store — resolvedApprovals TTL + cap (需求6)', () => {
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

  it('已决审批 60 秒后自动删除(TTL)', async () => {
    vi.useFakeTimers()
    try {
      const store = useRoomsStore()
      store.startSSE()

      seedPending(store, 'ap-1')
      dispatch(resolveEvent('ap-1'))
      expect(store.resolvedApprovals.has('ap-1')).toBe(true)

      vi.advanceTimersByTime(59_000)
      expect(store.resolvedApprovals.has('ap-1')).toBe(true)

      vi.advanceTimersByTime(1_000) // 满 60s
      expect(store.resolvedApprovals.has('ap-1')).toBe(false)
    } finally {
      vi.useRealTimers()
    }
  })

  it('超过 20 条时按插入序淘汰最旧(上限)', async () => {
    const store = useRoomsStore()
    store.startSSE()

    for (let i = 1; i <= 21; i++) {
      const id = `ap-${i}`
      seedPending(store, id)
      dispatch(resolveEvent(id))
    }

    expect(store.resolvedApprovals.size).toBe(20)
    // 最旧的 ap-1 被淘汰,ap-2..ap-21 保留
    expect(store.resolvedApprovals.has('ap-1')).toBe(false)
    expect(store.resolvedApprovals.has('ap-2')).toBe(true)
    expect(store.resolvedApprovals.has('ap-21')).toBe(true)
  })
})

/**
 * 需求 7:sortedRooms 按活跃度排序。排序键优先取该房最后一条消息的
 * created_at(lastMessages),无预览时回退 room.created_at —— 新消息
 * 应把"创建得早"的房间顶到列表前面。
 */
describe('rooms store — sortedRooms by activity (需求7)', () => {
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

  it('最后消息时间新的房排前,即使它创建得更早', () => {
    const store = useRoomsStore()
    // old 房创建得早,但有最新消息;new 房创建得晚,但没有消息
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

  it('两房都有最后消息时,消息较新的排前', () => {
    const store = useRoomsStore()
    store.rooms = [room('a', '2024-01-01T00:00:00Z'), room('b', '2024-02-01T00:00:00Z')]
    store.lastMessages.set('a', { content: 'x', sender_id: 'a1', created_at: '2024-03-01T00:00:00Z' })
    store.lastMessages.set('b', { content: 'y', sender_id: 'a1', created_at: '2024-08-01T00:00:00Z' })

    expect(store.sortedRooms.map((r) => r.id)).toEqual(['b', 'a'])
  })

  it('无最后消息的房回退 created_at 降序', () => {
    const store = useRoomsStore()
    store.rooms = [
      room('r1', '2024-01-01T00:00:00Z'),
      room('r2', '2024-06-01T00:00:00Z'),
      room('r3', '2024-03-01T00:00:00Z'),
    ]

    expect(store.sortedRooms.map((r) => r.id)).toEqual(['r2', 'r3', 'r1'])
  })
})
