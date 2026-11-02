import { describe, it, expect, vi, beforeEach } from 'vitest'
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
    connectSSE: vi.fn(),

  }
})

import { connectSSE, getRoom, listMessages, listRoomMembers, markRoomRead } from '@/api/client'

/**
 * DSN_30 §5.3 — streaming bubble lifecycle tests for the rooms store.
 *
 * Each test captures the onEvent callback passed to connectSSE, then
 * dispatches synthetic SSE events through it to drive the state machine:
 *
 *   stream.delta → [streaming] --agent.retry--> [retrying] --agent.failed--> [failed]
 */
describe('rooms store — DSN_30 retry / failed UX', () => {
  let onEventCb: ((evt: SSEEvent) => void) | null = null

  beforeEach(() => {
    setActivePinia(createPinia())
    onEventCb = null
    vi.mocked(connectSSE).mockImplementation((opts: any) => {
      onEventCb = opts.onEvent
      return { close: vi.fn() } as any
    })
    vi.mocked(getRoom).mockResolvedValue({
      id: 'r1',
      name: 'R1',
      purpose: '',
      room_type: 'group',
      phase: 'active',
      status: 'active',
      created_by: 'u',
      created_at: '2024-01-01T00:00:00Z',
      orchestration_mode: 'freeform',
    } as any)
    vi.mocked(listMessages).mockResolvedValue({ items: [] } as any)
    vi.mocked(listRoomMembers).mockResolvedValue({ members: [] } as any)
    vi.mocked(markRoomRead).mockResolvedValue(undefined as any)
  })

  function dispatch(evt: SSEEvent) {
    if (!onEventCb) throw new Error('SSE not started')
    onEventCb(evt)
  }

  async function selectRoom(store: ReturnType<typeof useRoomsStore>) {
    await store.selectRoom('r1')
    store.startSSE()
  }

  it('agent.retry creates a retrying entry when no prior stream.delta fired (one-shot path)', async () => {
    const store = useRoomsStore()
    await selectRoom(store)

    dispatch({
      type: 'agent.retry',
      room_id: 'r1',
      agent_id: 'a1',
      data: {
        message_id: 'm1',
        attempt: 1,
        max_attempts: 3,
        category: 'rate_limited',
        will_retry: true,
      },
    } as SSEEvent)

    expect(store.streamingMessages.size).toBe(1)
    const entry = store.streamingMessages.get('m1')
    expect(entry).toBeDefined()
    expect(entry?.status).toBe('retrying')
    expect(entry?.attempt).toBe(1)
    expect(entry?.maxAttempts).toBe(3)
    expect(entry?.category).toBe('rate_limited')
    expect(entry?.willRetry).toBe(true)
    expect(entry?.agentId).toBe('a1')
  })

  it('agent.retry clears partial content so the retried attempt starts fresh (R2 dedup)', async () => {
    const store = useRoomsStore()
    await selectRoom(store)

    // Seed an active streaming bubble with content.
    dispatch({
      type: 'stream.delta',
      room_id: 'r1',
      agent_id: 'a1',
      data: { message_id: 'm1', delta: 'partial ', block_type: 'text' },
    } as SSEEvent)
    dispatch({
      type: 'stream.delta',
      room_id: 'r1',
      agent_id: 'a1',
      data: { message_id: 'm1', delta: 'content', block_type: 'text' },
    } as SSEEvent)
    expect(store.streamingMessages.get('m1')?.content).toBe('partial content')

    // Provider retry fires — content must be cleared per DSN_30 §5.3.2.
    dispatch({
      type: 'agent.retry',
      room_id: 'r1',
      agent_id: 'a1',
      data: {
        message_id: 'm1',
        attempt: 1,
        max_attempts: 3,
        category: 'rate_limited',
        will_retry: true,
      },
    } as SSEEvent)

    expect(store.streamingMessages.get('m1')?.content).toBe('')
    expect(store.streamingMessages.get('m1')?.status).toBe('retrying')

    // Next stream.delta should re-enter streaming state and accumulate fresh.
    dispatch({
      type: 'stream.delta',
      room_id: 'r1',
      agent_id: 'a1',
      data: { message_id: 'm1', delta: 'fresh', block_type: 'text' },
    } as SSEEvent)
    expect(store.streamingMessages.get('m1')?.content).toBe('fresh')
    expect(store.streamingMessages.get('m1')?.status).toBe('streaming')
  })

  it('agent.failed marks existing entry failed and preserves partial content (G5)', async () => {
    const store = useRoomsStore()
    await selectRoom(store)

    dispatch({
      type: 'stream.delta',
      room_id: 'r1',
      agent_id: 'a1',
      data: { message_id: 'm1', delta: 'half ', block_type: 'text' },
    } as SSEEvent)
    dispatch({
      type: 'stream.delta',
      room_id: 'r1',
      agent_id: 'a1',
      data: { message_id: 'm1', delta: 'sentence', block_type: 'text' },
    } as SSEEvent)

    dispatch({
      type: 'agent.failed',
      room_id: 'r1',
      agent_id: 'a1',
      data: {
        message_id: 'm1',
        category: 'rate_limited',
        message: 'rate limited (429)',
        retryable: true,
      },
    } as SSEEvent)

    const entry = store.streamingMessages.get('m1')
    expect(entry?.status).toBe('failed')
    expect(entry?.content).toBe('half sentence')
    expect(entry?.category).toBe('rate_limited')
    expect(entry?.errorMessage).toBe('rate limited (429)')
    expect(entry?.retryable).toBe(true)
  })

  it('agent.failed creates a failed entry when no prior entry existed (one-shot path)', async () => {
    const store = useRoomsStore()
    await selectRoom(store)

    dispatch({
      type: 'agent.failed',
      room_id: 'r1',
      agent_id: 'a1',
      data: {
        message_id: 'm1',
        category: 'max_turns',
        message: 'exceeded max turns',
        retryable: false,
      },
    } as SSEEvent)

    const entry = store.streamingMessages.get('m1')
    expect(entry).toBeDefined()
    expect(entry?.status).toBe('failed')
    expect(entry?.retryable).toBe(false)
    expect(entry?.category).toBe('max_turns')
  })

  // Refactor (per-room state): retry / failed for background rooms are no
  // longer ignored — they're written keyed by the event's room_id, and the
  // entries carry their own roomId for the render layer to filter on — so the
  // state is still there when switching back to the background room.
  it('agent.retry / agent.failed events from background rooms are recorded with their roomId', async () => {
    const store = useRoomsStore()
    await selectRoom(store)

    dispatch({
      type: 'agent.retry',
      room_id: 'other-room',
      agent_id: 'a1',
      data: {
        message_id: 'm1',
        attempt: 1,
        max_attempts: 3,
        category: 'rate_limited',
        will_retry: true,
      },
    } as SSEEvent)
    dispatch({
      type: 'agent.failed',
      room_id: 'other-room',
      agent_id: 'a2',
      data: {
        message_id: 'm2',
        category: 'unknown',
        message: 'oops',
        retryable: true,
      },
    } as SSEEvent)

    const retrying = store.streamingMessages.get('m1')
    expect(retrying?.roomId).toBe('other-room')
    expect(retrying?.status).toBe('retrying')
    const failed = store.streamingMessages.get('m2')
    expect(failed?.roomId).toBe('other-room')
    expect(failed?.status).toBe('failed')
  })

  it('stream.end on cancelled path silently deletes the entry (G8)', async () => {
    const store = useRoomsStore()
    await selectRoom(store)

    dispatch({
      type: 'stream.delta',
      room_id: 'r1',
      agent_id: 'a1',
      data: { message_id: 'm1', delta: 'partial', block_type: 'text' },
    } as SSEEvent)
    expect(store.streamingMessages.size).toBe(1)

    // Backend publishes stream.end (NOT agent.failed) on cancelled — frontend
    // deletes the entry, no failure banner ever shows.
    dispatch({
      type: 'stream.end',
      room_id: 'r1',
      agent_id: 'a1',
      data: { message_id: 'm1', content: '' },
    } as SSEEvent)

    expect(store.streamingMessages.size).toBe(0)
  })

  it('agent.retry clears the thinking indicator (one-shot retry path)', async () => {
    const store = useRoomsStore()
    await selectRoom(store)

    // After the per-room refactor thinkingAgents is a read-only shim; seed state via SSE events
    dispatch({
      type: 'agent.thinking',
      room_id: 'r1',
      agent_id: 'a1',
      data: { agent_id: 'a1', room_id: 'r1' },
    } as SSEEvent)
    expect(store.thinkingAgents.has('a1')).toBe(true)

    dispatch({
      type: 'agent.retry',
      room_id: 'r1',
      agent_id: 'a1',
      data: {
        message_id: 'm1',
        attempt: 1,
        max_attempts: 3,
        category: 'rate_limited',
        will_retry: true,
      },
    } as SSEEvent)

    expect(store.thinkingAgents.has('a1')).toBe(false)
  })
})
