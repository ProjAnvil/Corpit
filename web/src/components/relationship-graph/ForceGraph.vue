<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import ForceGraph from 'force-graph'
import type { GraphNode, SocialEdge } from '@/types'
import { isServiceBound } from '@/utils/agentReadiness'

const props = defineProps<{
  nodes: GraphNode[]
  edges: SocialEdge[]
  selectedNodeId?: string | null
  selectedEdgeId?: string | null
}>()

const emit = defineEmits<{
  'node-click': [node: GraphNode]
  'edge-click': [edge: SocialEdge]
  'background-click': []
}>()

type GraphNodeObject = GraphNode & { x?: number; y?: number; vx?: number; vy?: number }
type GraphLinkObject = { id: string; source: string | GraphNodeObject; target: string | GraphNodeObject; edge: SocialEdge }
type StrengthForce = { strength: (value: number) => unknown }
type LinkForce = { distance: (value: number) => unknown; strength: (value: number) => unknown }

const container = ref<HTMLElement | null>(null)
let graph: any = null
let resizeObserver: ResizeObserver | null = null

const graphNodes = computed<GraphNodeObject[]>(() => props.nodes.map((node) => ({ ...node })))
const graphLinks = computed<GraphLinkObject[]>(() =>
  props.edges.map((edge) => ({ id: edge.id, source: edge.from_id, target: edge.to_id, edge })),
)

const edgeColors: Record<string, string> = {
  INVITED: '#10b981',
  INVITED_BY: '#14b8a6',
  MENTIONED: '#3b82f6',
  REPLIED_TO: '#06b6d4',
  CO_DISCUSSED: '#8b5cf6',
  REACTED: '#f59e0b',
  IGNORED: '#ef4444',
}

const deptColors: Record<string, string> = {
  engineering: '#570df8',
  product: '#f000b8',
  operations: '#1d99f3',
  executive: '#f5a623',
  unassigned: '#94a3b8',
}

function nodeRadius(node: GraphNode): number {
  const level = node.level?.toLowerCase()
  if (level === 'ceo') return 16
  if (level === 'vp') return 14
  if (level === 'manager') return 12
  return 10
}

function nodeColor(node: GraphNode): string {
  const key = node.department?.toLowerCase() || 'unassigned'
  return deptColors[key] ?? '#94a3b8'
}

// Readiness gate is shared with the sidebar and the member panel: an
// unassigned agent is yellow regardless of runtime status. Bound agents use
// the same status colors as the avatar dots (green / yellow / blue).
const UNASSIGNED_NODE_COLOR = '#eab308'

function statusDotColor(node: GraphNode): string {
  if (!isServiceBound(node)) return UNASSIGNED_NODE_COLOR
  const normalized = node.status?.toLowerCase()
  if (normalized === 'idle') return '#22c55e'
  if (normalized === 'thinking') return '#eab308'
  if (normalized === 'speaking' || normalized === 'working' || normalized === 'reporting') return '#38bdf8'
  if (normalized === 'offline') return '#64748b'
  return '#94a3b8'
}

function linkColor(link: GraphLinkObject): string {
  return edgeColors[link.edge.edge_type] ?? '#94a3b8'
}

function linkWidth(link: GraphLinkObject): number {
  return 1 + Math.min(4, Math.abs(link.edge.normalized_weight || link.edge.weight / 5) * 4)
}

function linkDash(link: GraphLinkObject): number[] | null {
  if (link.edge.edge_type === 'MENTIONED') return [6, 5]
  if (link.edge.edge_type === 'REACTED') return [2, 4]
  if (link.edge.edge_type === 'IGNORED') return [10, 5]
  return null
}

function drawNode(node: GraphNodeObject, ctx: CanvasRenderingContext2D, globalScale: number) {
  const radius = nodeRadius(node) * (props.selectedNodeId === node.id ? 1.2 : 1)
  const label = node.name
  const fontSize = Math.max(9, 11 / globalScale)
  const opacity = node.status === 'offline' ? 0.45 : 1

  ctx.save()
  ctx.globalAlpha = opacity
  ctx.beginPath()
  ctx.arc(node.x ?? 0, node.y ?? 0, radius, 0, 2 * Math.PI)
  ctx.fillStyle = nodeColor(node)
  ctx.fill()
  ctx.lineWidth = props.selectedNodeId === node.id ? 3 : 2
  ctx.strokeStyle = '#0f172a'
  ctx.stroke()

  ctx.beginPath()
  ctx.arc((node.x ?? 0) + radius * 0.72, (node.y ?? 0) - radius * 0.72, 3.5, 0, 2 * Math.PI)
  ctx.fillStyle = statusDotColor(node)
  ctx.fill()
  ctx.strokeStyle = '#ffffff'
  ctx.lineWidth = 1
  ctx.stroke()

  ctx.font = `${fontSize}px ui-sans-serif, system-ui, -apple-system, BlinkMacSystemFont, sans-serif`
  ctx.textAlign = 'center'
  ctx.textBaseline = 'top'
  const labelWidth = ctx.measureText(label).width
  const labelY = (node.y ?? 0) + radius + 5
  ctx.fillStyle = 'rgba(255, 255, 255, 0.82)'
  ctx.fillRect((node.x ?? 0) - labelWidth / 2 - 4, labelY - 1, labelWidth + 8, fontSize + 4)
  ctx.fillStyle = '#334155'
  ctx.fillText(label, node.x ?? 0, labelY)
  ctx.restore()
}

function paintNodeArea(node: GraphNodeObject, color: string, ctx: CanvasRenderingContext2D) {
  const radius = nodeRadius(node) + 8
  ctx.fillStyle = color
  ctx.beginPath()
  ctx.arc(node.x ?? 0, node.y ?? 0, radius, 0, 2 * Math.PI)
  ctx.fill()
}

function applyGraphData() {
  if (!graph) return
  graph.graphData({ nodes: graphNodes.value, links: graphLinks.value })
  graph.d3ReheatSimulation()
}

function resizeGraph() {
  if (!graph || !container.value) return
  graph.width(container.value.clientWidth).height(container.value.clientHeight)
}

function zoomIn() {
  if (graph) graph.zoom(graph.zoom() * 1.25, 300)
}

function zoomOut() {
  if (graph) graph.zoom(graph.zoom() / 1.25, 300)
}

function zoomToFit() {
  if (graph) graph.zoomToFit(450, 60)
}

function resetGraph() {
  if (!graph) return
  graph.centerAt(0, 0, 450)
  graph.zoom(1, 450)
  graph.d3ReheatSimulation()
}

function configureForces() {
  const chargeForce = graph?.d3Force('charge') as StrengthForce | undefined
  chargeForce?.strength(-360)
  const linkForce = graph?.d3Force('link') as LinkForce | undefined
  linkForce?.distance(130)
  linkForce?.strength(0.04)
}

onMounted(async () => {
  await nextTick()
  if (!container.value) return
  graph = new ForceGraph<GraphNodeObject, GraphLinkObject>(container.value)
    .nodeId('id')
    .linkSource('source')
    .linkTarget('target')
    .nodeCanvasObject(drawNode)
    .nodePointerAreaPaint(paintNodeArea)
    .linkColor(linkColor)
    .linkWidth(linkWidth)
    .linkDirectionalArrowLength(6)
    .linkDirectionalArrowRelPos(1)
    .linkCurvature(0.08)
    .warmupTicks(80)
    .cooldownTicks(240)
    .d3AlphaDecay(0.015)
    .onNodeClick((node: GraphNodeObject) => emit('node-click', node))
    .onLinkClick((link: GraphLinkObject) => emit('edge-click', link.edge))
    .onBackgroundClick(() => emit('background-click'))

  configureForces()
  if (typeof graph.linkLineDash === 'function') graph.linkLineDash(linkDash)
  resizeObserver = new ResizeObserver(resizeGraph)
  resizeObserver.observe(container.value)
  resizeGraph()
  applyGraphData()
})

watch([graphNodes, graphLinks], applyGraphData, { deep: true })
watch(() => [props.selectedNodeId, props.selectedEdgeId], () => graph?.refresh())

onBeforeUnmount(() => {
  resizeObserver?.disconnect()
  resizeObserver = null
  graph?._destructor?.()
  graph = null
})

defineExpose({ zoomIn, zoomOut, zoomToFit, resetGraph })
</script>

<template>
  <div ref="container" class="w-full h-full bg-base-100"></div>
</template>