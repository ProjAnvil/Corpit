<script setup lang="ts">
import { ref, onMounted, computed } from 'vue'
import { listLogs, type AuditLogFilters } from '@/api/client'
import type { AuditLog } from '@/types'
import { FileText, Filter, RefreshCw, Clock, User, Zap } from 'lucide-vue-next'

const logs = ref<AuditLog[]>([])
const loading = ref(false)
const filterAction = ref('')
const filterAgent = ref('')
const filterSince = ref('')

async function fetchLogs() {
  loading.value = true
  try {
    const filters: AuditLogFilters = { limit: 200 }
    if (filterAction.value) filters.action = filterAction.value
    if (filterAgent.value) filters.agent_id = filterAgent.value
    if (filterSince.value) {
      const d = new Date(filterSince.value)
      filters.since = d.toISOString()
    }
    const res = await listLogs(filters)
    logs.value = res.logs
  } catch (e) {
    console.error('Failed to fetch audit logs', e)
  } finally {
    loading.value = false
  }
}

function formatTime(ts: string) {
  if (!ts) return '-'
  return new Date(ts).toLocaleString('zh-CN')
}

function actionBadge(action: string) {
  if (action.startsWith('task.')) return 'badge-info'
  if (action.startsWith('agent.')) return 'badge-warning'
  if (action.startsWith('room.')) return 'badge-success'
  if (action.startsWith('permission.')) return 'badge-error'
  return 'badge-ghost'
}

const uniqueActions = computed(() => {
  const actions = new Set(logs.value.map(l => l.action))
  return Array.from(actions).sort()
})

onMounted(fetchLogs)
</script>

<template>
  <div class="flex flex-col gap-4 p-4 h-full overflow-y-auto">
    <!-- Header -->
    <div class="flex items-center justify-between">
      <div class="flex items-center gap-2">
        <FileText class="w-5 h-5 text-base-content/60" />
        <h2 class="text-lg font-semibold">审计日志</h2>
        <span class="badge badge-ghost badge-sm">{{ logs.length }} 条</span>
      </div>
      <button class="btn btn-ghost btn-sm" :class="{ 'loading': loading }" @click="fetchLogs">
        <RefreshCw class="w-4 h-4" />
      </button>
    </div>

    <!-- Filters -->
    <div class="flex flex-wrap gap-2 items-center">
      <Filter class="w-4 h-4 text-base-content/40" />
      <select v-model="filterAction" class="select select-sm select-bordered w-44" @change="fetchLogs">
        <option value="">全部操作</option>
        <option v-for="a in uniqueActions" :key="a" :value="a">{{ a }}</option>
      </select>
      <input
        v-model="filterAgent"
        type="text"
        placeholder="Agent ID"
        class="input input-sm input-bordered w-36"
        @change="fetchLogs"
      />
      <input
        v-model="filterSince"
        type="datetime-local"
        class="input input-sm input-bordered w-52"
        @change="fetchLogs"
      />
      <button class="btn btn-ghost btn-xs" @click="filterAction = ''; filterAgent = ''; filterSince = ''; fetchLogs()">
        清除
      </button>
    </div>

    <!-- Log list -->
    <div v-if="logs.length === 0 && !loading" class="flex-1 flex items-center justify-center text-base-content/30">
      暂无审计日志
    </div>

    <div v-else class="flex flex-col gap-1">
      <div
        v-for="log in logs"
        :key="log.id"
        class="flex items-start gap-3 p-3 rounded-lg hover:bg-base-200 transition-colors"
      >
        <!-- Icon -->
        <div class="mt-0.5">
          <Zap v-if="log.action.startsWith('task.')" class="w-4 h-4 text-info" />
          <User v-else-if="log.action.startsWith('agent.')" class="w-4 h-4 text-warning" />
          <FileText v-else-if="log.action.startsWith('room.')" class="w-4 h-4 text-success" />
          <div v-else class="w-4 h-4 rounded-full bg-base-content/20" />
        </div>

        <!-- Content -->
        <div class="flex-1 min-w-0">
          <div class="flex items-center gap-2 flex-wrap">
            <span class="badge badge-sm" :class="actionBadge(log.action)">{{ log.action }}</span>
            <span v-if="log.agent_id" class="text-xs text-base-content/50">{{ log.agent_id }}</span>
          </div>
          <p class="text-sm text-base-content/70 mt-1 truncate">
            {{ JSON.stringify(log.detail) }}
          </p>
        </div>

        <!-- Timestamp -->
        <div class="flex items-center gap-1 text-xs text-base-content/40 shrink-0">
          <Clock class="w-3 h-3" />
          {{ formatTime(log.created_at) }}
        </div>
      </div>
    </div>
  </div>
</template>
