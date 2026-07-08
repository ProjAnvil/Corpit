<script setup lang="ts">
import { computed } from 'vue'
import type { StatusSlice } from '@/composables/useDashboardMetrics'

/**
 * StatusDonutChart — SVG ring chart of agent status distribution (DSN_29 §4.3).
 *
 * Implementation notes:
 *   - Pure SVG <circle> + stroke-dasharray/stroke-dashoffset, no canvas.
 *   - Colors bind via daisyUI semantic utility classes ("stroke-success" etc.)
 *     directly on <circle>. This works out-of-the-box under @plugin "daisyui"
 *     because Tailwind 4 generates those utilities on demand, bound to the
 *     --color-{semantic} CSS variables defined on [data-theme] — verified by
 *     the DSN_29 §9.1 spike (Level 0, no fallback needed). Switching data-theme
 *     therefore recolors the chart automatically.
 *   - The ring is drawn as N concentric <circle> tracks, each fully stroked
 *     around its own circumference; the visible "segment" effect comes from
 *     stroke-dasharray (segmentLength, gap) + stroke-dashoffset rotating each
 *     segment to its start position. This avoids hand-rolling SVG path arcs.
 *
 * Props are the precomputed slice data from useDashboardMetrics so this
 * component stays purely presentational and unit-testable.
 */
const props = defineProps<{
  slices: StatusSlice[]
  total: number
}>()

// SVG geometry (viewBox units; scales responsively via width/height 100%).
const SIZE = 200
const CENTER = SIZE / 2
const RADIUS = 70
const STROKE = 24
// stroke-dasharray works on the circle's path length = 2πr.
const CIRCUMFERENCE = 2 * Math.PI * RADIUS

interface Segment {
  slice: StatusSlice
  /** dasharray: "segmentLen gapLen" — gap fills the rest of the circle. */
  dashArray: string
  /** Offset that rotates the segment's start to the current cumulative position. */
  dashOffset: number
}

const segments = computed<Segment[]>(() => {
  let cumulativeFraction = 0
  return props.slices.map((slice) => {
    const segLen = slice.fraction * CIRCUMFERENCE
    // A tiny 0.5-unit gap avoids seams between adjacent same-color segments.
    const gapLen = Math.max(0, CIRCUMFERENCE - segLen - 0.5)
    // dashoffset shifts the segment start; negative because SVG dashoffset
    // goes counter to the drawing direction.
    const dashOffset = -cumulativeFraction * CIRCUMFERENCE
    cumulativeFraction += slice.fraction
    return {
      slice,
      dashArray: `${Math.max(0, segLen - 0.5)} ${gapLen}`,
      dashOffset,
    }
  })
})

const hasData = computed(() => props.total > 0)
</script>

<template>
  <div class="bg-base-200 rounded-xl p-5 border border-base-300 flex flex-col gap-4">
    <h3 class="text-sm font-semibold text-base-content/70">Agent 状态分布</h3>

    <div v-if="hasData" class="flex flex-col md:flex-row items-center gap-4">
      <!-- Donut -->
      <svg
        :viewBox="`0 0 ${SIZE} ${SIZE}`"
        class="w-40 h-40 flex-shrink-0"
        role="img"
        aria-label="Agent status distribution donut chart"
      >
        <!-- Background track -->
        <circle
          :cx="CENTER"
          :cy="CENTER"
          :r="RADIUS"
          fill="none"
          :stroke-width="STROKE"
          class="stroke-base-300"
        />
        <!-- One <circle> per status slice; dasharray carves out the arc. -->
        <circle
          v-for="(seg, i) in segments"
          :key="seg.slice.key"
          :cx="CENTER"
          :cy="CENTER"
          :r="RADIUS"
          fill="none"
          :stroke-width="STROKE"
          :class="seg.slice.colorClass"
          :stroke-dasharray="seg.dashArray"
          :stroke-dashoffset="seg.dashOffset"
          stroke-linecap="butt"
          :data-segment="seg.slice.key"
          :data-index="i"
        />
        <!-- Center label -->
        <text
          :x="CENTER"
          :y="CENTER - 4"
          text-anchor="middle"
          dominant-baseline="middle"
          class="fill-base-content"
          style="font-size: 28px; font-weight: 700; font-family: ui-monospace, monospace;"
        >
          {{ total }}
        </text>
        <text
          :x="CENTER"
          :y="CENTER + 20"
          text-anchor="middle"
          dominant-baseline="middle"
          class="fill-base-content/50"
          style="font-size: 11px;"
        >
          Agent
        </text>
      </svg>

      <!-- Legend -->
      <ul class="flex flex-col gap-2 flex-1 min-w-0 w-full">
        <li
          v-for="seg in segments"
          :key="seg.slice.key"
          class="flex items-center gap-2 text-xs"
        >
          <span
            class="w-2.5 h-2.5 rounded-full flex-shrink-0 inline-block"
            :class="seg.slice.colorClass.replace('stroke-', 'bg-')"
            :data-legend-dot="seg.slice.key"
          ></span>
          <span class="text-base-content/70 flex-1 truncate">{{ seg.slice.label }}</span>
          <span class="font-mono tabular-nums text-base-content font-semibold">{{ seg.slice.count }}</span>
          <span class="text-base-content/40 font-mono tabular-nums w-10 text-right">
            {{ Math.round(seg.slice.fraction * 100) }}%
          </span>
        </li>
      </ul>
    </div>

    <!-- Empty state -->
    <div v-else class="flex items-center justify-center h-40 text-sm text-base-content/40">
      暂无 Agent 数据
    </div>
  </div>
</template>
