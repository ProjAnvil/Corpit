<script setup lang="ts">
import { onMounted, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useRoomsStore } from '@/stores/rooms'
import { useCorpStore } from '@/stores/corp'
import ChatPanel from '@/components/ChatPanel.vue'
import StatusBadge from '@/components/StatusBadge.vue'
import { ArrowLeft, Loader2 } from 'lucide-vue-next'
import type { ChatOrchestrationMode } from '@/types'

const route = useRoute()
const router = useRouter()
const roomsStore = useRoomsStore()
const corpStore = useCorpStore()

onMounted(() => {
  const id = route.params.id as string
  roomsStore.selectRoom(id)
})

watch(
  () => route.params.id,
  (id) => {
    if (id) roomsStore.selectRoom(id as string)
  },
)

function memberAgent(agentId: string) {
  return corpStore.getAgent(agentId)
}

/**
 * DSN_27 §4.9：房间头部只读展示编排模式。
 * 一期不支持热切换（DSN §2.3 明确不做）。
 */
const MODE_LABELS: Record<ChatOrchestrationMode, string> = {
  freeform: '自由涌现',
  sequential: '严格链式',
  concurrent: '并发扇出',
  handoff: '社交转交',
  groupchat: '编排主导',
}

function orchestrationLabel(mode: ChatOrchestrationMode | undefined): string | null {
  if (!mode) return null
  return MODE_LABELS[mode] ?? mode
}
</script>

<template>
  <div v-if="roomsStore.currentRoom" class="flex h-full -m-6 overflow-hidden">
    <!-- Main chat area -->
    <div class="flex-1 flex flex-col min-w-0">
      <!-- Room header -->
      <div class="flex items-center gap-3 px-4 py-3 border-b border-base-300 bg-base-200">
        <button class="btn btn-ghost btn-sm btn-circle" @click="router.push('/rooms')">
          <ArrowLeft class="w-4 h-4" />
        </button>
        <div class="flex-1 min-w-0">
          <h2 class="text-base font-semibold">{{ roomsStore.currentRoom.name }}</h2>
          <span v-if="roomsStore.currentRoom.purpose" class="text-xs text-base-content/40">
            {{ roomsStore.currentRoom.purpose }}
          </span>
        </div>
        <span class="badge badge-primary badge-sm badge-outline">{{ roomsStore.currentRoom.phase }}</span>
        <span
          v-if="orchestrationLabel(roomsStore.currentRoom.orchestration_mode)"
          class="badge badge-sm badge-outline whitespace-nowrap"
          :title="`编排模式：${orchestrationLabel(roomsStore.currentRoom.orchestration_mode)}`"
        >
          编排：{{ orchestrationLabel(roomsStore.currentRoom.orchestration_mode) }}
        </span>
      </div>

      <!-- Chat area -->
      <ChatPanel :room-id="roomsStore.currentRoom.id" />
    </div>

    <!-- Members sidebar -->
    <div class="w-56 border-l border-base-300 bg-base-200 flex flex-col overflow-y-auto">
      <h4 class="px-4 py-3 text-xs font-semibold text-base-content/40 uppercase tracking-wider border-b border-base-300">
        成员 ({{ roomsStore.members.length }})
      </h4>
      <div class="flex flex-col p-2 gap-0.5">
        <div
          v-for="m in roomsStore.members"
          :key="m.agent_id"
          class="flex items-center gap-2 px-2 py-1.5 rounded-lg hover:bg-base-300 transition-colors"
        >
          <div class="avatar placeholder">
            <div class="w-7 rounded-full bg-primary/20 text-primary text-[11px] flex items-center justify-center">
              <span>{{ (memberAgent(m.agent_id)?.name ?? '?')[0] }}</span>
            </div>
          </div>
          <div class="flex-1 min-w-0 flex flex-col">
            <span class="text-xs font-medium truncate">{{ corpStore.agentName(m.agent_id) }}</span>
            <template v-if="memberAgent(m.agent_id)">
              <span class="text-[10px] text-base-content/40">
                {{ memberAgent(m.agent_id)?.role }}
              </span>
            </template>
          </div>
          <StatusBadge
            v-if="memberAgent(m.agent_id)"
            :status="memberAgent(m.agent_id)?.status ?? 'idle'"
          />
        </div>
      </div>
    </div>
  </div>

  <div v-else class="flex items-center justify-center h-full">
    <Loader2 class="w-6 h-6 animate-spin text-base-content/30" />
  </div>
</template>
