<script setup lang="ts">
import { ref, computed } from 'vue'
import { useRoomsStore } from '@/stores/rooms'
import { useCorpStore } from '@/stores/corp'
import {
  Plus, UserPlus, X, Check,
} from 'lucide-vue-next'
import { agentColor, roleIcon } from '@/utils/agentColor'
import { agentDotClass, agentDotTitle } from '@/utils/agentReadiness'
import type { Agent } from '@/types'

const roomsStore = useRoomsStore()
const corpStore = useCorpStore()
const showAddDialog = ref(false)
const adding = ref(false)

const memberAgents = computed(() =>
  roomsStore.members
    .map((m) => corpStore.getAgent(m.agent_id))
    .filter((a): a is Agent => !!a),
)

/** Agents not yet in the room */
const availableAgents = computed(() => {
  const memberIds = new Set(roomsStore.members.map((m) => m.agent_id))
  return corpStore.agents.filter((a) => !memberIds.has(a.id))
})

// Readiness comes from the shared utility so every agent avatar in the app
// agrees with the group-chat member panel.
async function handleAddMember(agentId: string) {
  if (!roomsStore.currentRoom || adding.value) return
  adding.value = true
  try {
    await roomsStore.addMember(roomsStore.currentRoom.id, agentId)
  } finally {
    adding.value = false
  }
}
</script>

<template>
  <aside class="w-56 min-w-56 bg-base-200 border-l border-base-300 flex flex-col h-full">
    <!-- Header -->
    <div class="flex items-center justify-between px-4 py-3 border-b border-base-300 flex-shrink-0">
      <span class="text-sm font-semibold">成员 ({{ memberAgents.length }})</span>
      <button
        class="btn btn-ghost btn-xs btn-circle"
        title="添加成员"
        @click="showAddDialog = !showAddDialog"
      >
        <Plus class="w-3.5 h-3.5" />
      </button>
    </div>

    <!-- Add member dropdown -->
    <div v-if="showAddDialog" class="border-b border-base-300 bg-base-300/30 max-h-[200px] overflow-y-auto">
      <div v-if="availableAgents.length === 0" class="text-xs text-base-content/30 p-3 text-center">
        所有成员已加入
      </div>
      <button
        v-for="agent in availableAgents"
        :key="agent.id"
        class="w-full flex items-center gap-2 px-3 py-2 hover:bg-base-300 transition-colors text-left"
        :disabled="adding"
        @click="handleAddMember(agent.id)"
      >
        <UserPlus class="w-3.5 h-3.5 text-base-content/30 flex-shrink-0" />
        <span class="text-xs font-medium flex-1 truncate">{{ agent.name }}</span>
        <span class="text-[10px] text-base-content/30">{{ agent.role }}</span>
      </button>
    </div>

    <!-- Members list -->
    <div class="flex-1 overflow-y-auto py-2">
      <div
        v-for="agent in memberAgents"
        :key="agent.id"
        class="flex items-center gap-2.5 px-4 py-1.5"
      >
        <div class="relative flex-shrink-0">
          <div class="avatar placeholder">
            <div class="w-7 rounded-full flex items-center justify-center" :class="agentColor(agent.id)">
              <component :is="roleIcon(agent.role)" class="w-3.5 h-3.5" />
            </div>
          </div>
          <div
            data-testid="status-dot"
            class="absolute -bottom-0.5 -right-0.5 w-2 h-2 rounded-full border-2 border-base-200"
            :class="agentDotClass(agent)"
            :title="agentDotTitle(agent)"
          ></div>
        </div>
        <div class="flex-1 min-w-0">
          <div class="text-xs font-medium truncate">{{ agent.name }}</div>
          <div class="text-[10px] text-base-content/30 truncate">{{ agent.role }}</div>
        </div>
      </div>

      <div v-if="memberAgents.length === 0" class="text-xs text-base-content/20 text-center p-4">
        暂无成员
      </div>
    </div>
  </aside>
</template>
