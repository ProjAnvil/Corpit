<script setup lang="ts">
import { ref, onMounted, onUnmounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { getMetrics, type MetricsSnapshot, type ProviderMetric, type AgentMetric } from '@/api/client'
import { Activity, Cpu, Clock, AlertTriangle, Users, Zap } from 'lucide-vue-next'

const { t } = useI18n()

const metrics = ref<MetricsSnapshot | null>(null)
const loading = ref(true)
const error = ref('')
const autoRefresh = ref(true)
let refreshTimer: ReturnType<typeof setInterval> | null = null

async function fetchMetrics() {
  try {
    metrics.value = await getMetrics()
    error.value = ''
  } catch (e: any) {
    error.value = e.message || 'Failed to load metrics'
  } finally {
    loading.value = false
  }
}

function formatDuration(ms: number): string {
  if (ms === 0) return '-'
  if (ms < 1000) return `${Math.round(ms)}ms`
  return `${(ms / 1000).toFixed(1)}s`
}

function formatUptime(ms: number): string {
  const s = ms / 1000
  if (s < 60) return `${Math.round(s)}s`
  const m = s / 60
  if (m < 60) return `${Math.round(m)}m`
  const h = m / 60
  if (h < 24) return `${Math.round(h)}h`
  return `${(h / 24).toFixed(1)}d`
}

function statusColor(status: string): string {
  switch (status) {
    case 'idle': return 'text-success'
    case 'thinking': return 'text-warning'
    case 'speaking': return 'text-info'
    case 'working': return 'text-warning'
    case 'offline': return 'text-base-content/30'
    default: return 'text-base-content/50'
  }
}

function errorRateClass(rate: number): string {
  if (rate === 0) return 'text-success'
  if (rate < 0.05) return 'text-warning'
  return 'text-error'
}

onMounted(() => {
  fetchMetrics()
  refreshTimer = setInterval(() => {
    if (autoRefresh.value) fetchMetrics()
  }, 5000)
})

onUnmounted(() => {
  if (refreshTimer) clearInterval(refreshTimer)
})
</script>

<template>
  <div class="flex flex-col gap-6">
    <!-- Header -->
    <div class="flex items-center justify-between">
      <div>
        <h2 class="text-lg font-bold flex items-center gap-2">
          <Activity class="w-5 h-5 text-primary" />
          Performance Monitor
        </h2>
        <p class="text-sm text-base-content/50 mt-1">
          Real-time system performance metrics
        </p>
      </div>
      <div class="flex items-center gap-2">
        <label class="flex items-center gap-2 text-sm cursor-pointer">
          <input type="checkbox" v-model="autoRefresh" class="toggle toggle-xs toggle-primary" />
          Auto-refresh
        </label>
        <button class="btn btn-ghost btn-sm" @click="fetchMetrics" :disabled="loading">
          Refresh
        </button>
      </div>
    </div>

    <!-- Loading -->
    <div v-if="loading" class="text-center py-12 text-base-content/30">
      Loading metrics...
    </div>

    <!-- Error -->
    <div v-else-if="error" class="alert alert-error">
      <AlertTriangle class="w-5 h-5" />
      <span>{{ error }}</span>
    </div>

    <!-- Metrics Content -->
    <template v-else-if="metrics">
      <!-- System Overview -->
      <div class="grid grid-cols-4 gap-3">
        <div class="stat bg-base-200 rounded-xl p-0">
          <div class="stat-figure text-primary">
            <Zap class="w-5 h-5" />
          </div>
          <div class="stat-title text-xs">Uptime</div>
          <div class="stat-value text-xl text-primary">{{ formatUptime(metrics.system_metrics.uptime_ms) }}</div>
        </div>
        <div class="stat bg-base-200 rounded-xl p-0">
          <div class="stat-figure text-secondary">
            <Activity class="w-5 h-5" />
          </div>
          <div class="stat-title text-xs">Schedulers</div>
          <div class="stat-value text-xl text-secondary">{{ metrics.system_metrics.active_schedulers }}</div>
        </div>
        <div class="stat bg-base-200 rounded-xl p-0">
          <div class="stat-figure text-accent">
            <Cpu class="w-5 h-5" />
          </div>
          <div class="stat-title text-xs">Messages</div>
          <div class="stat-value text-xl text-accent">{{ metrics.system_metrics.total_messages }}</div>
        </div>
        <div class="stat bg-base-200 rounded-xl p-0">
          <div class="stat-figure text-info">
            <Users class="w-5 h-5" />
          </div>
          <div class="stat-title text-xs">Tasks</div>
          <div class="stat-value text-xl text-info">{{ metrics.system_metrics.total_tasks }}</div>
        </div>
      </div>

      <!-- Provider Metrics -->
      <div class="flex flex-col gap-3">
        <h3 class="text-xs font-semibold text-base-content/40 uppercase tracking-wider">
          Provider Response Times
        </h3>
        <div v-if="Object.keys(metrics.provider_metrics).length === 0"
          class="text-center text-base-content/30 text-sm py-6 bg-base-200 rounded-xl">
          No provider data yet
        </div>
        <div v-else class="overflow-x-auto">
          <table class="table table-sm bg-base-200 rounded-xl">
            <thead>
              <tr>
                <th>Provider</th>
                <th>Requests</th>
                <th>Errors</th>
                <th>Error Rate</th>
                <th>Avg</th>
                <th>P50</th>
                <th>P95</th>
                <th>P99</th>
                <th>Tokens In</th>
                <th>Tokens Out</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="(pm, name) in metrics.provider_metrics" :key="name">
                <td class="font-medium">{{ pm.name }}</td>
                <td>{{ pm.total_requests }}</td>
                <td>{{ pm.total_errors }}</td>
                <td :class="errorRateClass(pm.error_rate)">
                  {{ (pm.error_rate * 100).toFixed(1) }}%
                </td>
                <td>{{ formatDuration(pm.avg_response_time_ms) }}</td>
                <td>{{ formatDuration(pm.p50_response_time_ms) }}</td>
                <td>{{ formatDuration(pm.p95_response_time_ms) }}</td>
                <td>{{ formatDuration(pm.p99_response_time_ms) }}</td>
                <td>{{ pm.total_tokens_in.toLocaleString() }}</td>
                <td>{{ pm.total_tokens_out.toLocaleString() }}</td>
              </tr>
            </tbody>
          </table>
        </div>
      </div>

      <!-- Agent Utilization -->
      <div class="flex flex-col gap-3">
        <h3 class="text-xs font-semibold text-base-content/40 uppercase tracking-wider">
          Agent Utilization
        </h3>
        <div v-if="Object.keys(metrics.agent_metrics).length === 0"
          class="text-center text-base-content/30 text-sm py-6 bg-base-200 rounded-xl">
          No agent data yet
        </div>
        <div v-else class="grid grid-cols-1 md:grid-cols-2 xl:grid-cols-3 gap-3">
          <div v-for="(am, id) in metrics.agent_metrics" :key="id"
            class="bg-base-200 rounded-xl p-4 flex flex-col gap-2">
            <div class="flex items-center justify-between">
              <span class="font-medium text-sm">{{ am.agent_name }}</span>
              <span class="text-xs badge" :class="{
                'badge-success': am.current_status === 'idle',
                'badge-warning': am.current_status === 'thinking' || am.current_status === 'working',
                'badge-info': am.current_status === 'speaking',
                'badge-ghost': am.current_status === 'offline',
              }">
                {{ am.current_status }}
              </span>
            </div>
            <div class="grid grid-cols-2 gap-2 text-xs text-base-content/60">
              <div class="flex items-center gap-1">
                <MessageSquare class="w-3 h-3" />
                {{ am.total_chats }} chats
              </div>
              <div class="flex items-center gap-1">
                <Clock class="w-3 h-3" />
                Avg: {{ formatDuration(am.avg_think_time_ms) }}
              </div>
              <div class="flex items-center gap-1">
                <Activity class="w-3 h-3" />
                {{ am.total_work_tasks }} tasks
              </div>
              <div class="flex items-center gap-1">
                <Cpu class="w-3 h-3" />
                Total: {{ formatDuration(am.total_think_time_ms) }}
              </div>
            </div>
          </div>
        </div>
      </div>
    </template>
  </div>
</template>
