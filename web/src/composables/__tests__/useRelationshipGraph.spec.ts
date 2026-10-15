import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { useRelationshipGraph } from '../useRelationshipGraph'
import { getSocialGraph } from '@/api/relationships'
import { useRoomsStore } from '@/stores/rooms'
import type { SSEEvent } from '@/types'

vi.mock('@/api/relationships', () => ({
  getSocialGraph: vi.fn(),
}))

const mockedGetSocialGraph = vi.mocked(getSocialGraph)

function graphResponse(edgeCount: number) {
  return {
    nodes: [{ id: 'a1', name: 'A', role: 'r', level: 'IC', department: 'd', dept_id: '', status: 'idle' }],
    edges: Array.from({ length: edgeCount }, (_, i) => ({
      id: `e${i}`,
      from_id: 'a1',
      to_id: 'a2',
      from_name: 'A',
      to_name: 'B',
      edge_type: 'MENTIONED',
      weight: 0.6,
      event_count: 1,
      normalized_weight: 0.12,
      last_update: '',
      created_at: '',
    })),
    stats: { total_agents: 2, total_edges: edgeCount, total_interactions: edgeCount, edge_type_counts: {} },
  }
}

function dispatch(listeners: Set<(e: SSEEvent) => void>, evt: SSEEvent) {
  for (const listener of listeners) listener(evt)
}

// Stands in for roomsStore.subscribeEvents so the test can drive SSE by hand.
function captureListeners(): Set<(e: SSEEvent) => void> {
  const listeners = new Set<(e: SSEEvent) => void>()
  const rooms = useRoomsStore()
  vi.spyOn(rooms, 'subscribeEvents').mockImplementation((listener) => {
    listeners.add(listener)
    return () => listeners.delete(listener)
  })
  return listeners
}

describe('useRelationshipGraph live refresh', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
    mockedGetSocialGraph.mockResolvedValue(graphResponse(0) as never)
  })

  it('refetches when social_graph.updated arrives', async () => {
    const listeners = captureListeners()
    const graph = useRelationshipGraph()
    graph.activate()
    await graph.loadGraph()

    mockedGetSocialGraph.mockResolvedValue(graphResponse(3) as never)
    dispatch(listeners, { type: 'social_graph.updated', timestamp: '', data: { version: 1 } })

    await vi.waitFor(() => {
      expect(graph.edges.value).toHaveLength(3)
    })
  })

  it('collapses a burst of updates into one refetch', async () => {
    const listeners = captureListeners()
    const graph = useRelationshipGraph()
    graph.activate()
    await graph.loadGraph()
    mockedGetSocialGraph.mockClear()

    dispatch(listeners, { type: 'social_graph.updated', timestamp: '' })
    dispatch(listeners, { type: 'social_graph.updated', timestamp: '' })
    dispatch(listeners, { type: 'social_graph.updated', timestamp: '' })

    await vi.waitFor(() => {
      expect(mockedGetSocialGraph).toHaveBeenCalledTimes(1)
    })
  })

  it('ignores unrelated event types', async () => {
    const listeners = captureListeners()
    const graph = useRelationshipGraph()
    graph.activate()
    await graph.loadGraph()
    mockedGetSocialGraph.mockClear()

    dispatch(listeners, { type: 'room.message', timestamp: '' })

    await new Promise((resolve) => setTimeout(resolve, 600))
    expect(mockedGetSocialGraph).not.toHaveBeenCalled()
  })

  it('stops listening after deactivate', async () => {
    const listeners = captureListeners()
    const graph = useRelationshipGraph()
    graph.activate()
    await graph.loadGraph()
    graph.deactivate()
    mockedGetSocialGraph.mockClear()

    dispatch(listeners, { type: 'social_graph.updated', timestamp: '' })

    await new Promise((resolve) => setTimeout(resolve, 600))
    expect(mockedGetSocialGraph).not.toHaveBeenCalled()
  })
})
