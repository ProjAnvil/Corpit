<script setup lang="ts">
import { computed, ref } from 'vue'
import type { DistributionSlice } from '@/composables/useDashboardMetrics'

/**
 * DistributionBar — horizontal bar chart with a segmented toggle that switches
 * between "by level" and "by department" views (DSN_29 §4.3).
 *
 * Each row is a flex layout (label | bar track | count) rather than pure SVG,
 * because horizontal bars map cleanly to CSS widths and stay crisp at any DPI.
 * The bar fill uses currentColor + daisyUI text-* semantic classes so the
 * whole chart recolors with data-theme, mirroring StatusDonutChart.
 *
 * Default dimension is "level" (DSN §6.4: levels are guaranteed to have data;
 * departments may be empty for a fresh corp). When the user picks "dept" and
 * there are zero departments, an empty-state hint is shown.
 */
const props = defineProps<{
  byLevel: DistributionSlice[]
  byDept: DistributionSlice[]
  /** Optional empty-state message shown when the active dimension has no data. */
  deptEmptyHint?: string
}>()

type Dimension = 'level' | 'dept'
const dimension = ref<Dimension>('level')

const activeSlices = computed<DistributionSlice[]>(() =>
  dimension.value === 'level' ? props.byLevel : props.byDept,
)

const isEmpty = computed(() => activeSlices.value.length === 0)

const totalCount = computed(() =>
  activeSlices.value.reduce((sum, s) => sum + s.count, 0),
)

/** Cycle through daisyUI palette so each row gets a distinct, theme-aware hue. */
const ROW_COLORS = [
  'text-primary',
  'text-secondary',
  'text-accent',
  'text-info',
  'text-success',
  'text-warning',
  'text-error',
]

function rowColor(index: number): string {
  return ROW_COLORS[index % ROW_COLORS.length]!
}
</script>

<template>
  <div class="bg-base-200 rounded-xl p-5 border border-base-300 flex flex-col gap-4">
    <div class="flex items-center justify-between gap-2 flex-wrap">
      <h3 class="text-sm font-semibold text-base-content/70">组织分布</h3>
      <!-- Segmented toggle: department ↔ level -->
      <div class="join" role="group" aria-label="分布维度切换">
        <button
          class="btn btn-xs join-item"
          :class="dimension === 'dept' ? 'btn-active btn-primary' : 'btn-ghost'"
          data-testid="toggle-dept"
          @click="dimension = 'dept'"
        >
          部门
        </button>
        <button
          class="btn btn-xs join-item"
          :class="dimension === 'level' ? 'btn-active btn-primary' : 'btn-ghost'"
          data-testid="toggle-level"
          @click="dimension = 'level'"
        >
          级别
        </button>
      </div>
    </div>

    <div v-if="!isEmpty" class="flex flex-col gap-2">
      <div
        v-for="(slice, i) in activeSlices"
        :key="slice.key"
        class="flex items-center gap-3"
        :data-row-key="slice.key"
      >
        <span class="text-xs text-base-content/70 w-20 truncate flex-shrink-0">{{ slice.label }}</span>
        <div class="flex-1 min-w-0 h-2.5 rounded-full bg-base-300 overflow-hidden">
          <div
            class="h-full rounded-full transition-all"
            :class="rowColor(i).replace('text-', 'bg-')"
            :style="{ width: totalCount > 0 ? `${(slice.count / totalCount) * 100}%` : '0%' }"
          ></div>
        </div>
        <span class="text-xs font-mono tabular-nums text-base-content font-semibold w-6 text-right">
          {{ slice.count }}
        </span>
      </div>
    </div>

    <!-- Empty state -->
    <div
      v-else
      class="flex items-center justify-center py-8 text-sm text-base-content/40 text-center"
    >
      {{ dimension === 'dept' ? (deptEmptyHint ?? '暂无部门数据') : '暂无级别数据' }}
    </div>
  </div>
</template>
