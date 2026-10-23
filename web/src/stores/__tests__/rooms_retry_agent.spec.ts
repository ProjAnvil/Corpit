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
    cancelRoom: vi.fn(),
    retryAgent: vi.fn(),
    connectSSE: vi.fn(),
    resolveToolApproval: vi.fn(),

  }
})

import { connectSSE, getRoom, listMessages, listRoomMembers, markRoomRead, retryAgent } from '@/api/client'

/**
 * DSN_30 §5.6 — manual retry (retryAgent store action) tests.
 *
 * Verifies that clicking the manual-retry button on a failed bubble:
 *  1. Calls POST /rooms/:id/agents/:agent_id/retry via the API client.
 *  2. Clears the old failed entry from streamingMessages (so the new
 *     stream.delta with a fresh message_id creates a new bubble).
 *  3. Leaves other agents' failed entries untouched.
 */
describe('rooms store — DSN_30 manual retry (retryAgent)', () => {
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
    vi.mocked(retryAgent).mockResolvedValue({
      ok: true,
      message_id: 'new-msg-id',
      trigger_message_id: 'trigger-1',
    })
  })

  function dispatch(evt: SSEEvent) {
    if (!onEventCb) throw new Error('SSE not started')
    onEventCb(evt)
  }

  async function selectRoom(store: ReturnType<typeof useRoomsStore>) {
    await store.selectRoom('r1')
    store.startSSE()
  }

  /** Drive a bubble to the 'failed' state via agent.failed event. */
  function driveToFailed(store: ReturnType<typeof useRoomsStore>, messageId: string, agentId: string) {
    dispatch({
      type: 'agent.failed',
      room_id: 'r1',
      agent_id: agentId,
      data: {
        message_id: messageId,
        category: 'rate_limited',
        message: 'rate limited (429)',
        retryable: true,
      },
    } as SSEEvent)
  }

  it('retryAgent calls the API with correct room + agent IDs', async () => {
    const store = useRoomsStore()
    await selectRoom(store)
    driveToFailed(store, 'm1', 'a1')

    await store.retryAgent('r1', 'a1')

    expect(retryAgent).toHaveBeenCalledWith('r1', 'a1', undefined)
  })

  it('retryAgent passes triggerMessageId when provided', async () => {
    const store = useRoomsStore()
    await selectRoom(store)
    driveToFailed(store, 'm1', 'a1')

    await store.retryAgent('r1', 'a1', 'trigger-msg-123')

    expect(retryAgent).toHaveBeenCalledWith('r1', 'a1', 'trigger-msg-123')
  })

  it('retryAgent clears the failed entry for the retried agent', async () => {
    const store = useRoomsStore()
    await selectRoom(store)
    driveToFailed(store, 'm1', 'a1')

    // Verify the failed entry exists.
    expect(store.streamingMessages.get('m1')).toBeDefined()
    expect(store.streamingMessages.get('m1')!.status).toBe('failed')

    await store.retryAgent('r1', 'a1')

    // The old failed entry should be cleared so the new stream.delta creates a fresh bubble.
    expect(store.streamingMessages.get('m1')).toBeUndefined()
  })

  it('retryAgent leaves other agents failed entries untouched', async () => {
    const store = useRoomsStore()
    await selectRoom(store)

    // Two agents fail.
    driveToFailed(store, 'm1', 'a1')
    driveToFailed(store, 'm2', 'a2')

    expect(store.streamingMessages.size).toBe(2)

    // Retry only a1.
    await store.retryAgent('r1', 'a1')

    // a1's entry cleared, a2's entry preserved.
    expect(store.streamingMessages.get('m1')).toBeUndefined()
    expect(store.streamingMessages.get('m2')).toBeDefined()
    expect(store.streamingMessages.get('m2')!.status).toBe('failed')
  })

  it('retryAgent does not clear non-failed entries for the same agent', async () => {
    const store = useRoomsStore()
    await selectRoom(store)

    // Agent a1 is currently streaming (not failed).
    dispatch({
      type: 'stream.delta',
      room_id: 'r1',
      agent_id: 'a1',
      data: { message_id: 'm1', delta: 'hello', block_type: 'text' },
    } as SSEEvent)

    expect(store.streamingMessages.get('m1')!.status).toBe('streaming')

    await store.retryAgent('r1', 'a1')

    // The streaming entry should NOT be cleared (only failed entries are cleared).
    expect(store.streamingMessages.get('m1')).toBeDefined()
    expect(store.streamingMessages.get('m1')!.status).toBe('streaming')
  })
})
