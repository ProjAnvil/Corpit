<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { Network, RefreshCw } from 'lucide-vue-next'
import { useRelationshipGraph, type RelationshipFilters } from '@/composables/useRelationshipGraph'
import type { GraphNode, SocialEdge } from '@/types'
import ForceGraph from '@/components/relationship-graph/ForceGraph.vue'
import GraphFilterPanel from '@/components/relationship-graph/GraphFilterPanel.vue'
import GraphToolbar from '@/components/relationship-graph/GraphToolbar.vue'
import NodeDetailPanel from '@/components/relationship-graph/NodeDetailPanel.vue'
import EdgeDetailPanel from '@/components/relationship-graph/EdgeDetailPanel.vue'
import GraphLegend from '@/components/relationship-graph/GraphLegend.vue'

const pageRef = ref<HTMLElement | null>(null)
const graphRef = ref<InstanceType<typeof ForceGraph> | null>(null)
const selectedNode = ref<GraphNode | null>(null)
const selectedEdge = ref<SocialEdge | null>(null)

const { nodes, edges, stats, loading, error, filters, loadGraph, activate, deactivate } = useRelationshipGraph()

const relatedEdges = computed(() => {
  if (!selectedNode.value) return []
  return edges.value.filter((edge) => edge.from_id === selectedNode.value?.id || edge.to_id === selectedNode.value?.id)
})

async function handleFilterChange(next: RelationshipFilters) {
  selectedNode.value = null
  selectedEdge.value = null
  await loadGraph(next)
}

function selectNode(node: GraphNode) {
  selectedNode.value = node
  selectedEdge.value = null
}

function selectEdge(edge: SocialEdge) {
  selectedEdge.value = edge
  selectedNode.value = null
}

function clearSelection() {
  selectedNode.value = null
  selectedEdge.value = null
}

async function toggleFullscreen() {
  if (!document.fullscreenElement) {
    await pageRef.value?.requestFullscreen()
  } else {
    await document.exitFullscreen()
  }
}

onMounted(() => {
  activate()
  loadGraph()
})

onUnmounted(() => {
  deactivate()
})
</script>

<template>
  <div ref="pageRef" class="relative flex h-full bg-base-100 overflow-hidden">
    <div class="relative flex-1 min-w-0">
      <header class="absolute left-4 top-4 z-10 flex items-center gap-3 rounded-lg border border-base-300 bg-base-100/95 shadow-lg backdrop-blur px-4 py-3">
        <div class="w-9 h-9 rounded-lg bg-primary/15 text-primary flex items-center justify-center">
          <Network class="w-5 h-5" />
        </div>
        <div>
          <h1 class="font-semibold leading-tight">员工关系图谱</h1>
          <p class="text-xs text-base-content/50">
            {{ stats?.total_agents ?? 0 }} 节点 · {{ stats?.total_edges ?? 0 }} 关系 · {{ stats?.total_interactions ?? 0 }} 互动
          </p>
        </div>
        <button class="btn btn-ghost btn-sm btn-circle" title="刷新" :disabled="loading" @click="loadGraph()">
          <RefreshCw class="w-4 h-4" :class="loading ? 'animate-spin' : ''" />
        </button>
      </header>

      <div class="absolute right-4 top-4 z-10 flex flex-col gap-3 items-end">
        <GraphToolbar
          @zoom-in="graphRef?.zoomIn()"
          @zoom-out="graphRef?.zoomOut()"
          @fit="graphRef?.zoomToFit()"
          @reset="graphRef?.resetGraph()"
          @fullscreen="toggleFullscreen"
        />
        <GraphFilterPanel :filters="filters" @filter-change="handleFilterChange" />
      </div>

      <div class="absolute left-4 bottom-4 z-10" style="max-width: 35rem">
        <GraphLegend />
      </div>

      <ForceGraph
        ref="graphRef"
        :nodes="nodes"
        :edges="edges"
        :selected-node-id="selectedNode?.id"
        :selected-edge-id="selectedEdge?.id"
        @node-click="selectNode"
        @edge-click="selectEdge"
        @background-click="clearSelection"
      />

      <div v-if="loading" class="absolute inset-0 z-20 flex items-center justify-center bg-base-100/60 backdrop-blur-sm">
        <span class="loading loading-spinner loading-lg text-primary"></span>
      </div>

      <div v-else-if="error" class="absolute inset-0 z-20 flex items-center justify-center bg-base-100/80">
        <div class="rounded-lg border border-error/30 bg-error/10 px-6 py-4 text-error text-sm">{{ error }}</div>
      </div>

      <div v-else-if="nodes.length === 0" class="absolute inset-0 z-10 flex items-center justify-center pointer-events-none">
        <div class="text-center text-base-content/40">
          <Network class="w-14 h-14 mx-auto mb-3" />
          <p class="font-medium">暂无员工关系数据</p>
        </div>
      </div>
    </div>

    <NodeDetailPanel
      v-if="selectedNode"
      :node="selectedNode"
      :edges="relatedEdges"
      @close="selectedNode = null"
      @select-edge="selectEdge"
    />
    <EdgeDetailPanel v-else-if="selectedEdge" :edge="selectedEdge" @close="selectedEdge = null" />
  </div>
</template>