<script setup lang="ts">
import { ref, watch } from 'vue'
import type { Agent, DecisionStats, DecisionType, Room } from '@/types'

const props = defineProps<{
  agents: Agent[]
  rooms: Room[]
  filters: { agent_id: string; room_id: string; decision: DecisionType | ''; date_from: string; date_to: string }
  stats: DecisionStats | null
}>()

const emit = defineEmits<{ 'filter-change': [filters: typeof props.filters] }>()

const local = ref({ ...props.filters })

watch(() => props.filters, (next) => {
  local.value = { ...next }
}, { deep: true })

function apply() {
  emit('filter-change', { ...local.value })
}

function reset() {
  local.value = { agent_id: '', room_id: '', decision: '', date_from: '', date_to: '' }
  apply()
}
</script>

<template>
  <aside class="w-65 min-w-65 border-r border-base-300 bg-base-200/50 h-full overflow-y-auto p-4">
    <h2 class="text-sm font-semibold mb-4">筛选</h2>
    <div class="space-y-3">
      <label class="form-control w-full">
        <span class="label-text text-xs">员工</span>
        <select v-model="local.agent_id" class="select select-sm select-bordered w-full">
          <option value="">全部员工</option>
          <option v-for="agent in agents" :key="agent.id" :value="agent.id">{{ agent.name }}</option>
        </select>
      </label>

      <label class="form-control w-full">
        <span class="label-text text-xs">房间</span>
        <select v-model="local.room_id" class="select select-sm select-bordered w-full">
          <option value="">全部房间</option>
          <option v-for="room in rooms" :key="room.id" :value="room.id">{{ room.name || room.id.slice(0, 8) }}</option>
        </select>
      </label>

      <label class="form-control w-full">
        <span class="label-text text-xs">决策</span>
        <select v-model="local.decision" class="select select-sm select-bordered w-full">
          <option value="">全部决策</option>
          <option value="REPLY_NOW">REPLY_NOW</option>
          <option value="CONSIDER">CONSIDER</option>
          <option value="SILENCE">SILENCE</option>
        </select>
      </label>

      <label class="form-control w-full">
        <span class="label-text text-xs">起始日期</span>
        <input v-model="local.date_from" type="datetime-local" class="input input-sm input-bordered w-full" />
      </label>

      <label class="form-control w-full">
        <span class="label-text text-xs">截止日期</span>
        <input v-model="local.date_to" type="datetime-local" class="input input-sm input-bordered w-full" />
      </label>

      <div class="flex gap-2 pt-1">
        <button class="btn btn-sm btn-primary flex-1" @click="apply">应用</button>
        <button class="btn btn-sm btn-ghost" @click="reset">重置</button>
      </div>
    </div>

    <div class="divider"></div>

    <div class="space-y-2 text-sm">
      <div class="flex justify-between rounded-md bg-base-100 px-3 py-2">
        <span class="text-base-content/50">总数</span>
        <span class="font-semibold">{{ stats?.total ?? 0 }}</span>
      </div>
      <div class="flex justify-between rounded-md bg-base-100 px-3 py-2">
        <span class="text-base-content/50">REPLY_NOW</span>
        <span class="font-semibold text-success">{{ stats?.reply_now ?? 0 }}</span>
      </div>
      <div class="flex justify-between rounded-md bg-base-100 px-3 py-2">
        <span class="text-base-content/50">CONSIDER</span>
        <span class="font-semibold text-warning">{{ stats?.consider ?? 0 }}</span>
      </div>
      <div class="flex justify-between rounded-md bg-base-100 px-3 py-2">
        <span class="text-base-content/50">SILENCE</span>
        <span class="font-semibold text-base-content/50">{{ stats?.silence ?? 0 }}</span>
      </div>
    </div>
  </aside>
</template>