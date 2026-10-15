import { computed, ref } from 'vue'
import { useRoomsStore } from '@/stores/rooms'
import { getSocialGraph, type SocialGraphParams } from '@/api/relationships'
import type { EdgeType, GraphNode, GraphStats, SocialEdge } from '@/types'

// The relationship page has no polling path, so social_graph.updated is its
// only live trigger. Bursts of interactions collapse into one refetch.
const REFETCH_DEBOUNCE_MS = 400

export const EDGE_TYPES: EdgeType[] = [
  'INVITED',
  'INVITED_BY',
  'MENTIONED',
  'REPLIED_TO',
  'CO_DISCUSSED',
  'REACTED',
  'IGNORED',
]

export interface RelationshipFilters {
  types: EdgeType[]
  minWeight: number
  sinceDays: number
}

export function useRelationshipGraph() {
  const roomsStore = useRoomsStore()
  const nodes = ref<GraphNode[]>([])
  const edges = ref<SocialEdge[]>([])
  const stats = ref<GraphStats | null>(null)
  const loading = ref(false)
  const error = ref('')
  const filters = ref<RelationshipFilters>({
    types: EDGE_TYPES.filter((type) => type !== 'IGNORED'),
    minWeight: 0,
    sinceDays: 0,
  })

  const graphData = computed(() => ({ nodes: nodes.value, edges: edges.value }))

  let unsubscribe: (() => void) | null = null
  let refetchTimer: number | null = null

  // silent skips the blocking spinner and keeps the current graph on failure:
  // a background refresh must never blank a page the user is reading.
  async function loadGraph(nextFilters: Partial<RelationshipFilters> = {}, opts: { silent?: boolean } = {}) {
    filters.value = { ...filters.value, ...nextFilters }
    const silent = opts.silent === true
    if (!silent) loading.value = true
    if (!silent) error.value = ''
    try {
      const params: SocialGraphParams = {
        types: filters.value.types,
        min_weight: filters.value.minWeight,
      }
      if (filters.value.sinceDays > 0) {
        const since = new Date(Date.now() - filters.value.sinceDays * 24 * 60 * 60 * 1000)
        params.since = since.toISOString()
      }
      const res = await getSocialGraph(params)
      nodes.value = res.nodes ?? []
      edges.value = res.edges ?? []
      stats.value = res.stats
    } catch (e) {
      if (silent) return
      error.value = (e as Error).message
      nodes.value = []
      edges.value = []
      stats.value = null
    } finally {
      if (!silent) loading.value = false
    }
  }

  function scheduleReload() {
    if (refetchTimer !== null) return // a refresh is already pending
    refetchTimer = window.setTimeout(() => {
      refetchTimer = null
      void loadGraph({}, { silent: true })
    }, REFETCH_DEBOUNCE_MS)
  }

  function activate() {
    if (unsubscribe) return
    unsubscribe = roomsStore.subscribeEvents((evt) => {
      if (evt.type !== 'social_graph.updated') return
      scheduleReload()
    })
  }

  function deactivate() {
    unsubscribe?.()
    unsubscribe = null
    if (refetchTimer !== null) {
      window.clearTimeout(refetchTimer)
      refetchTimer = null
    }
  }

  return {
    nodes,
    edges,
    stats,
    loading,
    error,
    filters,
    graphData,
    loadGraph,
    activate,
    deactivate,
  }
}