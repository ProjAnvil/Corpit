import { computed, ref } from 'vue'
import { getSocialGraph, type SocialGraphParams } from '@/api/relationships'
import type { EdgeType, GraphNode, GraphStats, SocialEdge } from '@/types'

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

  async function loadGraph(nextFilters: Partial<RelationshipFilters> = {}) {
    filters.value = { ...filters.value, ...nextFilters }
    loading.value = true
    error.value = ''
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
      error.value = (e as Error).message
      nodes.value = []
      edges.value = []
      stats.value = null
    } finally {
      loading.value = false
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
  }
}