<script setup lang="ts">
import { computed } from 'vue'
import { Building2, Users, Zap, Layers, Activity } from 'lucide-vue-next'
import type { Component } from 'vue'
import { daysSince, computeRecentActivity, type StatusDistribution } from '@/composables/useDashboardMetrics'
import { timeAgo } from '@/utils/time'
import type { Corp, Agent, Department } from '@/types'
import type { MessagePreview } from '@/stores/rooms'

/**
 * DashboardHero — brand anchor for the dashboard (DSN_29 §4.1).
 *
 * Shows corp name + mission as the primary title, a one-line "pulse" of
 * headline numbers (agents / active / departments / last-active), and a
 * status badge. Per the Lead audit note on §6.1, the pulse row does NOT
 * show "today's message count" — the data source does not support time
 * series. Instead it shows "last active N minutes ago", derived from the
 * most recent entry in roomsStore.lastMessages.
 */
const props = defineProps<{
  corp: Corp | null
  agents: Agent[]
  departments: Department[]
  statusDistribution: StatusDistribution
  lastMessages: Map<string, MessagePreview>
}>()

const corpName = computed(() => props.corp?.name?.trim() || '—')
const mission = computed(() => props.corp?.mission?.trim() || '')
const runningDays = computed(() => props.corp?.created_at ? daysSince(props.corp.created_at) : 0)
const agentCount = computed(() => props.agents.length)
const activeCount = computed(() => props.statusDistribution.total - (props.statusDistribution.slices.find(s => s.key === 'idle')?.count ?? 0))
const deptCount = computed(() => props.departments.length)

const lastActiveDate = computed(() => computeRecentActivity(props.lastMessages))
const lastActiveLabel = computed(() => {
  const d = lastActiveDate.value
  if (!d) return '暂无活动'
  return timeAgo(d.toISOString())
})

interface Pulse {
  icon: Component
  value: string | number
  label: string
}

const pulses = computed<Pulse[]>(() => [
  { icon: Users, value: agentCount.value, label: 'Agent' },
  { icon: Zap, value: activeCount.value, label: '活跃' },
  { icon: Layers, value: deptCount.value, label: '部门' },
  { icon: Activity, value: lastActiveLabel.value, label: '最近活跃' },
])

// Status badge mapping — running=success, paused=warning, others=ghost.
function badgeClass(status: string): string {
  switch (status) {
    case 'running': return 'badge-success'
    case 'paused': return 'badge-warning'
    default: return 'badge-ghost'
  }
}
function badgeLabel(status: string): string {
  switch (status) {
    case 'running': return '运行中'
    case 'paused': return '已暂停'
    default: return status || '未知'
  }
}
</script>

<template>
  <section class="bg-gradient-to-br from-base-200 to-base-300 rounded-2xl p-6 border border-base-300">
    <!-- Title block -->
    <div class="flex items-start gap-4">
      <div class="w-12 h-12 rounded-xl flex items-center justify-center flex-shrink-0 bg-primary/15 text-primary">
        <Building2 class="w-6 h-6" />
      </div>
      <div class="flex-1 min-w-0">
        <h1 class="text-3xl font-bold text-base-content leading-tight truncate">{{ corpName }}</h1>
        <p v-if="mission" class="text-sm text-base-content/60 mt-1">{{ mission }}</p>
      </div>
      <!-- Status badge -->
      <span
        class="badge badge-sm gap-1 flex-shrink-0"
        :class="badgeClass(corp?.status ?? '')"
        data-testid="hero-status-badge"
      >
        <span
          class="w-1.5 h-1.5 rounded-full"
          :class="{
            'bg-success-content': corp?.status === 'running',
            'bg-warning-content animate-pulse': corp?.status === 'paused',
            'bg-base-content/30': corp?.status !== 'running' && corp?.status !== 'paused',
          }"
        ></span>
        {{ badgeLabel(corp?.status ?? '') }}
      </span>
    </div>

    <!-- Pulse row -->
    <div class="mt-5 pt-4 border-t border-base-content/10 flex flex-wrap items-center gap-x-6 gap-y-3">
      <div
        v-for="(p, i) in pulses"
        :key="i"
        class="flex items-center gap-2"
        :data-pulse-index="i"
      >
        <component :is="p.icon" class="w-4 h-4 text-primary flex-shrink-0" />
        <span class="text-base font-mono font-semibold text-base-content tabular-nums">{{ p.value }}</span>
        <span class="text-xs text-base-content/50">{{ p.label }}</span>
      </div>
      <div class="flex-1"></div>
      <div class="text-xs text-base-content/40 font-mono">
        已运行 {{ runningDays }} 天
      </div>
    </div>
  </section>
</template>
