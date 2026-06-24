<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { useCorpStore } from '@/stores/corp'
import { useRoomsStore } from '@/stores/rooms'
import AgentCard from '@/components/AgentCard.vue'
import RoomCard from '@/components/RoomCard.vue'
import CreateRoomDialog from '@/components/CreateRoomDialog.vue'
import { ref } from 'vue'
import { useRouter } from 'vue-router'
import { Plus, Users, Building, MessageSquare, Activity, ArrowRight } from 'lucide-vue-next'

const { t } = useI18n()
const corpStore = useCorpStore()
const roomsStore = useRoomsStore()
const router = useRouter()
const showCreate = ref(false)

function onRoomCreated(roomId: string) {
  router.push(`/chat/${roomId}`)
}
</script>

<template>
  <div class="flex flex-col gap-6">
    <!-- Stats row -->
    <div class="grid grid-cols-4 gap-3">
      <div class="stat bg-base-200 rounded-xl p-0">
        <div class="stat-figure text-primary">
          <Users class="w-5 h-5" />
        </div>
        <div class="stat-title text-xs">{{ t('dashboard.agents') }}</div>
        <div class="stat-value text-xl text-primary">{{ corpStore.agents.length }}</div>
      </div>
      <div class="stat bg-base-200 rounded-xl p-0">
        <div class="stat-figure text-secondary">
          <Building class="w-5 h-5" />
        </div>
        <div class="stat-title text-xs">{{ t('dashboard.departments') }}</div>
        <div class="stat-value text-xl text-secondary">{{ corpStore.departments.length }}</div>
      </div>
      <div class="stat bg-base-200 rounded-xl p-0">
        <div class="stat-figure text-accent">
          <MessageSquare class="w-5 h-5" />
        </div>
        <div class="stat-title text-xs">{{ t('dashboard.groupChats') }}</div>
        <div class="stat-value text-xl text-accent">{{ roomsStore.rooms.length }}</div>
      </div>
      <div class="stat bg-base-200 rounded-xl p-0">
        <div class="stat-figure text-info">
          <Activity class="w-5 h-5" />
        </div>
        <div class="stat-title text-xs">{{ t('dashboard.status') }}</div>
        <div class="stat-value text-xl text-info">{{ corpStore.corp?.status ?? '-' }}</div>
      </div>
    </div>

    <!-- Quick actions -->
    <div class="flex flex-col gap-3">
      <h3 class="text-xs font-semibold text-base-content/40 uppercase tracking-wider">{{ t('dashboard.quickActions') }}</h3>
      <div class="flex gap-2">
        <button class="btn btn-primary btn-sm gap-1" @click="showCreate = true">
          <Plus class="w-4 h-4" />
          {{ t('dashboard.createGroupChat') }}
        </button>
        <button class="btn btn-ghost btn-sm" @click="router.push('/agents')">{{ t('dashboard.viewTeam') }}</button>
        <button class="btn btn-ghost btn-sm" @click="router.push('/tasks')">{{ t('dashboard.viewTasks') }}</button>
      </div>
    </div>

    <!-- Recent rooms -->
    <div class="flex flex-col gap-3">
      <div class="flex items-center justify-between">
        <h3 class="text-xs font-semibold text-base-content/40 uppercase tracking-wider">{{ t('dashboard.recentGroupChats') }}</h3>
        <button class="btn btn-ghost btn-xs gap-1" @click="router.push('/chat')">
          {{ t('dashboard.viewAll') }} <ArrowRight class="w-3 h-3" />
        </button>
      </div>
      <div class="grid grid-cols-1 md:grid-cols-2 xl:grid-cols-3 gap-3">
        <RoomCard
          v-for="room in roomsStore.sortedRooms.slice(0, 6)"
          :key="room.id"
          :room="room"
          @click="router.push(`/chat/${room.id}`)"
        />
        <div v-if="roomsStore.rooms.length === 0" class="col-span-full text-center text-base-content/30 text-sm py-8">
          {{ t('dashboard.noGroupChats') }}
        </div>
      </div>
    </div>

    <!-- Agent overview -->
    <div class="flex flex-col gap-3">
      <div class="flex items-center justify-between">
        <h3 class="text-xs font-semibold text-base-content/40 uppercase tracking-wider">{{ t('dashboard.teamMembers') }}</h3>
        <button class="btn btn-ghost btn-xs gap-1" @click="router.push('/agents')">
          {{ t('dashboard.viewAll') }} <ArrowRight class="w-3 h-3" />
        </button>
      </div>
      <div class="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-3 xl:grid-cols-4 gap-3">
        <AgentCard
          v-for="agent in corpStore.agents.slice(0, 8)"
          :key="agent.id"
          :agent="agent"
        />
      </div>
    </div>

    <CreateRoomDialog
      v-if="showCreate"
      @close="showCreate = false"
      @created="onRoomCreated"
    />
  </div>
</template>
