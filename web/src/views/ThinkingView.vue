<script setup lang="ts">
import { computed, onMounted, onUnmounted } from 'vue'
import { BrainCircuit, RefreshCw } from 'lucide-vue-next'
import { useCorpStore } from '@/stores/corp'
import { useRoomsStore } from '@/stores/rooms'
import { useThinkingStore } from '@/stores/thinking'
import ThinkingFilterSidebar from '@/components/thinking/ThinkingFilterSidebar.vue'
import ThinkingFeedList from '@/components/thinking/ThinkingFeedList.vue'
import ThinkingDetailPanel from '@/components/thinking/ThinkingDetailPanel.vue'

const corpStore = useCorpStore()
const roomsStore = useRoomsStore()
const thinkingStore = useThinkingStore()

const selectedId = computed(() => thinkingStore.selectedRecord?.id ?? '')

function roomName(id: string): string {
  return roomsStore.rooms.find((room) => room.id === id)?.name || id.slice(0, 8) || '未知房间'
}

onMounted(async () => {
  if (corpStore.agents.length === 0) await corpStore.fetchAgents()
  if (roomsStore.rooms.length === 0) await roomsStore.fetchRooms()
  await thinkingStore.activate()
})

onUnmounted(() => {
  thinkingStore.deactivate()
})
</script>

<template>
  <div class="flex h-full bg-base-100 overflow-hidden">
    <ThinkingFilterSidebar
      class="hidden xl:block"
      :agents="corpStore.agents"
      :rooms="roomsStore.rooms"
      :filters="thinkingStore.filters"
      :stats="thinkingStore.stats"
      @filter-change="thinkingStore.setFilters"
    />

    <main class="flex-1 min-w-0 flex flex-col h-full">
      <header class="h-16 border-b border-base-300 px-5 flex items-center gap-3 shrink-0">
        <div class="w-9 h-9 rounded-lg bg-secondary/15 text-secondary flex items-center justify-center">
          <BrainCircuit class="w-5 h-5" />
        </div>
        <div class="min-w-0 flex-1">
          <h1 class="font-semibold leading-tight">员工思考过程</h1>
          <p class="text-xs text-base-content/50">{{ thinkingStore.stats?.total ?? 0 }} 条决策记录 · {{ thinkingStore.liveItems.length }} 个实时思考</p>
        </div>
        <button class="btn btn-ghost btn-sm btn-circle" title="刷新" :disabled="thinkingStore.loading" @click="thinkingStore.fetchRecords(true)">
          <RefreshCw class="w-4 h-4" :class="thinkingStore.loading ? 'animate-spin' : ''" />
        </button>
      </header>

      <div v-if="thinkingStore.error" class="mx-4 mt-3 rounded-md border border-error/30 bg-error/10 px-4 py-2 text-sm text-error">
        {{ thinkingStore.error }}
      </div>

      <ThinkingFeedList
        :records="thinkingStore.records"
        :live-items="thinkingStore.liveItems"
        :selected-id="selectedId"
        :loading="thinkingStore.loading"
        :has-more="thinkingStore.hasMore"
        :agent-name="corpStore.agentName"
        :room-name="roomName"
        @select="thinkingStore.selectRecord"
        @more="thinkingStore.fetchRecords(false)"
      />
    </main>

    <ThinkingDetailPanel
      class="hidden lg:flex"
      :record="thinkingStore.selectedRecord"
      :loading="thinkingStore.detailLoading"
      :agent-name="corpStore.agentName"
      :room-name="roomName"
      @close="thinkingStore.selectedRecord = null"
    />
  </div>
</template>