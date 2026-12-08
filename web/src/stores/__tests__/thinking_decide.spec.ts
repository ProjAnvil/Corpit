import { describe, it, expect, beforeEach, vi } from 'vitest'
import { setActivePinia, createPinia } from 'pinia'
import { useThinkingStore } from '../thinking'
import { useRoomsStore } from '../rooms'
import { useCorpStore } from '../corp'
import { listDecisions, getDecision } from '@/api/client'

vi.mock('@/api/client', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/api/client')>()
  const auto = Object.fromEntries(Object.keys(actual).map((k) => [k, vi.fn()]))
  return {
    ...auto,
    listDecisions: vi.fn(),
    getDecision: vi.fn(),
  }
})

function sse(type: string, data: unknown, agentId = '', roomId = '') {
  return { type, data, agent_id: agentId, room_id: roomId, timestamp: new Date().toISOString() }
}

function record(overrides: Record<string, unknown> = {}) {
  return {
    id: 'd1',
    event_id: 'm1',
    agent_id: 'a1',
    room_id: 'r1',
    graph_score: 0,
    semantic_score: 0,
    topic_score: 0,
    composite_score: 0,
    decision: 'CONSIDER',
    monologue_action: 'SILENCE',
    final_action: 'SILENCE',
    reasoning: 'not my scope',
    thinking_text: 'I read the thread. Bob already owns this topic.',
    created_at: '2026-12-09T02:00:00Z',
    ...overrides,
  }
}

describe('thinking store — decide-stage records', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.restoreAllMocks()
    vi.mocked(listDecisions).mockResolvedValue({
      items: [],
      next_cursor: '',
      has_more: false,
    } as never)
    vi.mocked(getDecision).mockResolvedValue(record() as never)
  })

  // Sets up the SSE handler. Tests must await store.activate() before feeding
  // events so the initial REST fetch cannot overwrite the SSE rows mid-test.
  function prepare() {
    let captured: ((evt: ReturnType<typeof sse>) => void) | null = null
    vi.spyOn(useRoomsStore(), 'subscribeEvents').mockImplementation((cb: typeof captured) => {
      captured = cb
      return () => {}
    })
    const corp = useCorpStore()
    corp.agents = [{ id: 'a1', name: 'Alice', role: '', level: '', dept_id: '', provider: '', model: '', status: '', created_at: '' }]
    const store = useThinkingStore()
    return {
      store,
      handler: (evt: ReturnType<typeof sse>) => captured!(evt),
    }
  }

  it('maps thinking_text from an agent.participation SSE record', async () => {
    const { store, handler } = prepare()
    await store.activate()

    handler(sse('agent.participation', record(), 'a1', 'r1'))

    expect(store.records).toHaveLength(1)
    expect(store.records[0]!.thinking_text).toBe('I read the thread. Bob already owns this topic.')
    expect(store.records[0]!.reasoning).toBe('not my scope')
    expect(store.records[0]!.created_at).toBe('2026-12-09T02:00:00Z')
  })

  it('accepts legacy Go-style field names from a raw repository struct', async () => {
    const { store, handler } = prepare()
    await store.activate()

    handler(sse('agent.participation', {
      ID: 'd2',
      AgentID: 'a1',
      RoomID: 'r1',
      Decision: 'CONSIDER',
      FinalAction: 'REPLY',
      Reasoning: 'I own this',
      ThinkingText: 'The question names my checklist, so I answer.',
      CreatedAt: '2026-12-09T02:05:00Z',
    }, 'a1', 'r1'))

    expect(store.records[0]!.thinking_text).toBe('The question names my checklist, so I answer.')
    expect(store.records[0]!.final_action).toBe('REPLY')
  })

  it('keeps the feed sorted by created_at desc after an SSE prepend', async () => {
    vi.mocked(listDecisions).mockResolvedValue({
      items: [
        record({ id: 'newer', created_at: '2026-12-09T03:00:00Z' }),
        record({ id: 'older', created_at: '2026-12-09T01:00:00Z' }),
      ],
      next_cursor: '',
      has_more: false,
    } as never)

    const { store, handler } = prepare()
    await store.activate()

    // Arrives between the two REST rows; a plain prepend would put it first
    // and break the reverse-chronological order.
    handler(sse('agent.participation', record({ id: 'middle', created_at: '2026-12-09T02:00:00Z' }), 'a1', 'r1'))

    expect(store.records.map((r) => r.id)).toEqual(['newer', 'middle', 'older'])
  })

  it('does not duplicate a record that arrives twice', async () => {
    const { store, handler } = prepare()
    await store.activate()

    handler(sse('agent.participation', record(), 'a1', 'r1'))
    handler(sse('agent.participation', record(), 'a1', 'r1'))

    expect(store.records).toHaveLength(1)
  })
})
