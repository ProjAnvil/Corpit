import { describe, it, expect, vi, beforeEach } from 'vitest'
import { setActivePinia, createPinia } from 'pinia'
import { useRoomsStore } from '../rooms'
import type { SSEEvent } from '@/types'

vi.mock('@/api/client', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/api/client')>()
  const auto = Object.fromEntries(Object.keys(actual).map((k) => [k, vi.fn()]))
  return { ...auto, connectSSE: vi.fn(), cancelAgent: vi.fn(), applyRoomContext: vi.fn() }
})

import { connectSSE, cancelAgent, applyRoomContext } from '@/api/client'

const mockCancelAgent = vi.mocked(cancelAgent)
const mockApplyRoomContext = vi.mocked(applyRoomContext)

function streamEntry(agentId: string, roomId = 'r1') {
  return {
    agentId,
    roomId,
    content: 'partial',
    thinking: '',
    status: 'streaming' as const,
  }
}

describe('rooms store — per-agent cancel and context commands', () => {
  let onEventCb: ((evt: SSEEvent) => void) | null = null

  beforeEach(() => {
    setActivePinia(createPinia())
    onEventCb = null
    vi.clearAllMocks()
    vi.mocked(connectSSE).mockImplementation((opts: any) => {
      onEventCb = opts.onEvent
      return { close: vi.fn() } as any
    })
    mockCancelAgent.mockResolvedValue({ ok: true, agent_id: 'a1', cancelled: true })
    mockApplyRoomContext.mockResolvedValue({
      ok: true,
      action: 'clear',
      boundary_message_id: 'm2',
      messages_compacted: 0,
      summary_present: false,
    })
  })

  function dispatch(evt: SSEEvent) {
    if (!onEventCb) throw new Error('SSE not started')
    onEventCb(evt)
  }

  function seedTwoAgents(store: ReturnType<typeof useRoomsStore>) {
    store.streamingMessages.set('s1', streamEntry('a1'))
    store.streamingMessages.set('s2', streamEntry('a2'))
    store.thinkingByRoom.set('r1', new Set(['a1', 'a2']))
    store.passedByRoom.set('r1', new Map([['a1', 1], ['a2', 2]]))
  }

  it('cancelAgent calls the targeted endpoint', async () => {
    const store = useRoomsStore()
    await store.cancelAgent('r1', 'a1')
    expect(mockCancelAgent).toHaveBeenCalledWith('r1', 'a1')
  })

  it('cancelAgent clears only that agent streaming entry', async () => {
    const store = useRoomsStore()
    seedTwoAgents(store)
    await store.cancelAgent('r1', 'a1')
    expect(store.streamingMessages.has('s1')).toBe(false)
    expect(store.streamingMessages.has('s2')).toBe(true)
  })

  it('cancelAgent keeps other agents thinking', async () => {
    const store = useRoomsStore()
    seedTwoAgents(store)
    await store.cancelAgent('r1', 'a1')
    expect([...store.thinkingInRoom('r1')]).toEqual(['a2'])
    expect(store.passedInRoom('r1').has('a2')).toBe(true)
  })

  it('agent.cancelled SSE event performs the same targeted cleanup', () => {
    const store = useRoomsStore()
    store.startSSE()
    seedTwoAgents(store)
    dispatch({
      type: 'agent.cancelled',
      timestamp: '',
      room_id: 'r1',
      agent_id: 'a1',
      data: { room_id: 'r1', agent_id: 'a1', cancelled: 'true' },
    })
    expect(store.streamingMessages.has('s1')).toBe(false)
    expect(store.streamingMessages.has('s2')).toBe(true)
    expect([...store.thinkingInRoom('r1')]).toEqual(['a2'])
  })

  it('room.cancelled still clears the whole room', () => {
    const store = useRoomsStore()
    store.startSSE()
    seedTwoAgents(store)
    dispatch({ type: 'room.cancelled', timestamp: '', room_id: 'r1' })
    expect(store.streamingMessages.size).toBe(0)
    expect(store.thinkingInRoom('r1').size).toBe(0)
  })

  it('applyContextCommand forwards the action to the API', async () => {
    const store = useRoomsStore()
    const result = await store.applyContextCommand('r1', 'compact')
    expect(mockApplyRoomContext).toHaveBeenCalledWith('r1', 'compact')
    expect(result.action).toBe('clear')
  })
})
