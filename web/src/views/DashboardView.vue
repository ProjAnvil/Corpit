<script setup lang="ts">
import { computed, ref } from 'vue'
import { useRouter } from 'vue-router'
import { useCorpStore } from '@/stores/corp'
import { useRoomsStore } from '@/stores/rooms'
import CreateRoomDialog from '@/components/CreateRoomDialog.vue'
import DashboardHero from '@/components/dashboard/DashboardHero.vue'
import KpiCard from '@/components/dashboard/KpiCard.vue'
import StatusDonutChart from '@/components/dashboard/StatusDonutChart.vue'
import DistributionBar from '@/components/dashboard/DistributionBar.vue'
import DashboardCtaBar from '@/components/dashboard/DashboardCtaBar.vue'
import { Users, Zap, MessageSquare, Activity } from 'lucide-vue-next'
import {
  computeStatusDistribution,
  computeLevelDistribution,
  computeDeptDistribution,
  computeRoomTypeDistribution,
  computeActiveAgentCount,
  computeRecentActivity,
} from '@/composables/useDashboardMetrics'
import { timeAgo } from '@/utils/time'

/**
 * DashboardView — redesigned overview page (DSN_29).
 *
 * Layout: main content column (flex-1) + right sidebar (360px @ ≥xl). Stage 1 of the redesign
 * populates only the main column; the right sidebar is a placeholder div to
 * be filled by ActivityFeed / TeamTile / RoomTile in stage 2.
 *
 * Responsive breakpoints use Tailwind xl (1280px) and md (768px) per the
 * Lead audit note — daisyUI's default lg/md/sm tokens do not align with the
 * design's 1280 boundary.
 *
 * All data comes from the existing corpStore / roomsStore; zero new API
 * calls are issued on mount (DSN §5).
 */
const corpStore = useCorpStore()
const roomsStore = useRoomsStore()
const router = useRouter()
const showCreate = ref(false)

// --- Metric computations (reactive via computed) ---
const statusDist = computed(() => computeStatusDistribution(corpStore.agents))
const levelDist = computed(() => computeLevelDistribution(corpStore.agents))
const deptDist = computed(() => computeDeptDistribution(corpStore.agents, corpStore.departments))
const roomSplit = computed(() => computeRoomTypeDistribution(roomsStore.rooms))
const activeAgentCount = computed(() => computeActiveAgentCount(corpStore.agents))
const agentTotal = computed(() => corpStore.agents.length)
const lastActive = computed(() => computeRecentActivity(roomsStore.lastMessages))
const lastActiveLabel = computed(() => {
  const d = lastActive.value
  if (!d) return '—'
  return timeAgo(d.toISOString())
})

// --- KPI sub-info: level distribution as 4-segment stacked bar ---
const levelSegments = computed(() => {
  const total = levelDist.value.reduce((s, x) => s + x.count, 0)
  if (total === 0) return []
  return levelDist.value.map((s) => ({
    key: s.key,
    pct: (s.count / total) * 100,
  }))
})

// Color cycle for the level stacked bar.
const LEVEL_COLORS: Record<string, string> = {
  CEO: 'bg-primary',
  VP: 'bg-secondary',
  Manager: 'bg-accent',
  IC: 'bg-info',
}

// --- CTA handlers ---
function onRoomCreated(roomId: string) {
  router.push(`/chat/${roomId}`)
}
function onNavigate(path: string) {
  router.push(path)
}
</script>

<template>
  <div class="h-full overflow-y-auto">
    <div class="flex flex-col xl:flex-row gap-6 p-6 max-w-400 mx-auto">
      <!-- Main content column -->
      <main class="flex-1 min-w-0 flex flex-col gap-6">
        <!-- 1. Hero -->
        <DashboardHero
          :corp="corpStore.corp"
          :agents="corpStore.agents"
          :departments="corpStore.departments"
          :status-distribution="statusDist"
          :last-messages="roomsStore.lastMessages"
        />

        <!-- 2. KPI Row -->
        <div class="grid grid-cols-2 md:grid-cols-2 xl:grid-cols-4 gap-3">
          <!-- KPI #1: total agents + level breakdown -->
          <KpiCard
            :icon="Users"
            color="primary"
            label="Agent 总数"
            :value="agentTotal"
          >
            <template #sub>
              <div v-if="levelSegments.length" class="w-full">
                <div class="flex h-2 w-full rounded-full overflow-hidden bg-base-300">
                  <div
                    v-for="seg in levelSegments"
                    :key="seg.key"
                    :class="LEVEL_COLORS[seg.key] ?? 'bg-base-content/30'"
                    :style="{ width: `${seg.pct}%` }"
                    :title="seg.key"
                  ></div>
                </div>
                <div class="flex justify-between mt-1 text-[10px] text-base-content/40 font-mono">
                  <span>CEO</span><span>VP</span><span>Mgr</span><span>IC</span>
                </div>
              </div>
              <span v-else class="text-xs text-base-content/40">—</span>
            </template>
          </KpiCard>

          <!-- KPI #2: active agents + progress bar -->
          <KpiCard
            :icon="Zap"
            color="success"
            label="活跃 Agent"
            :value="`${activeAgentCount} / ${agentTotal}`"
          >
            <template #sub>
              <div class="w-full">
                <div class="flex h-2 w-full rounded-full overflow-hidden bg-base-300">
                  <div
                    class="h-full bg-success transition-all"
                    :style="{ width: agentTotal > 0 ? `${(activeAgentCount / agentTotal) * 100}%` : '0%' }"
                  ></div>
                </div>
                <div class="flex justify-between mt-1 text-[10px] text-base-content/40 font-mono">
                  <span>idle: {{ agentTotal - activeAgentCount }}</span>
                  <span>active: {{ activeAgentCount }}</span>
                </div>
              </div>
            </template>
          </KpiCard>

          <!-- KPI #3: room count + group vs DM split bar -->
          <KpiCard
            :icon="MessageSquare"
            color="accent"
            label="群聊房间"
            :value="roomSplit.total"
          >
            <template #sub>
              <div v-if="roomSplit.total > 0" class="w-full">
                <div class="flex h-2 w-full rounded-full overflow-hidden bg-base-300">
                  <div
                    class="h-full bg-accent"
                    :style="{ width: `${(roomSplit.group / roomSplit.total) * 100}%` }"
                  ></div>
                  <div
                    class="h-full bg-accent/40"
                    :style="{ width: `${(roomSplit.direct / roomSplit.total) * 100}%` }"
                  ></div>
                </div>
                <div class="flex justify-between mt-1 text-[10px] text-base-content/40 font-mono">
                  <span>{{ roomSplit.group }} 群聊</span>
                  <span>{{ roomSplit.direct }} DM</span>
                </div>
              </div>
              <span v-else class="text-xs text-base-content/40">—</span>
            </template>
          </KpiCard>

          <!-- KPI #4: last active time (§6.1 downgrade — no today-message count) -->
          <KpiCard
            :icon="Activity"
            color="info"
            label="最近活跃"
            :value="lastActiveLabel"
          >
            <template #sub>
              <span class="text-xs text-base-content/40">基于各房间最新消息</span>
            </template>
          </KpiCard>
        </div>

        <!-- 3. Visualization Row -->
        <div class="grid grid-cols-1 md:grid-cols-2 gap-4">
          <StatusDonutChart
            :slices="statusDist.slices"
            :total="statusDist.total"
          />
          <DistributionBar
            :by-level="levelDist"
            :by-dept="deptDist"
            dept-empty-hint="暂无部门，前往设置 → 组织 创建"
          />
        </div>

        <!-- 4. CTA Bar -->
        <DashboardCtaBar
          @create="showCreate = true"
          @navigate="onNavigate"
        />
      </main>

      <!-- Right sidebar (filled in stage 2) -->
      <aside class="hidden xl:flex flex-col gap-4 w-90 shrink-0">
        <div class="bg-base-200 rounded-xl p-5 border border-base-300 border-dashed text-center">
          <p class="text-sm text-base-content/40">
            右侧栏（活动流 / 团队 / 房间 tile）
          </p>
          <p class="text-xs text-base-content/30 mt-1">阶段二实装</p>
        </div>
      </aside>
    </div>

    <!-- Create room dialog -->
    <CreateRoomDialog
      v-if="showCreate"
      @close="showCreate = false"
      @created="onRoomCreated"
    />
  </div>
</template>
