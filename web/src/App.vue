<script setup lang="ts">
import { computed, onMounted, onUnmounted } from 'vue'
import { useRoute } from 'vue-router'
import { useCorpStore } from '@/stores/corp'
import { useRoomsStore } from '@/stores/rooms'
import { useSettingsStore } from '@/stores/settings'
import { useThemeStore } from '@/stores/theme'
import { useBootStore } from '@/stores/boot'
import NavRail from '@/components/NavRail.vue'
import AppSidebar from '@/components/AppSidebar.vue'
import ToastHost from '@/components/ToastHost.vue'
import BootStatusFeed from '@/components/BootStatusFeed.vue'

const corpStore = useCorpStore()
const roomsStore = useRoomsStore()
const settingsStore = useSettingsStore()
const bootStore = useBootStore()
useThemeStore() // initialise theme on app startup
const route = useRoute()
let removeBootListener: ReturnType<typeof roomsStore.subscribeEvents> | null = null

const isChatRoute = computed(() => {
  return route.path === '/' || route.path.startsWith('/chat')
})

const isAgentsRoute = computed(() => {
  return route.path.startsWith('/agents')
})

const showSidebar = computed(() => isChatRoute.value || isAgentsRoute.value)

onMounted(async () => {
  await corpStore.loadAll()
  await Promise.all([roomsStore.fetchRooms(), settingsStore.fetchAISettings()])
  // Read boot history first, then follow agent.boot_state over SSE. Boot may
  // finish before the stream connects, so load() also reconciles the dots.
  await bootStore.load()
  removeBootListener = roomsStore.subscribeEvents(bootStore.ingest)
  roomsStore.startSSE()
})

onUnmounted(() => {
  roomsStore.stopSSE()
  removeBootListener?.()
})
</script>

<template>
  <div class="flex h-screen overflow-hidden bg-base-100 relative">
    <NavRail />
    <AppSidebar v-if="showSidebar" />
    <main class="flex-1 min-w-0 h-full" :class="{ 'blur-sm pointer-events-none select-none': !roomsStore.sseConnected }">
      <RouterView />
    </main>

    <!-- SSE disconnected overlay -->
    <Transition name="fade">
      <div
        v-if="!roomsStore.sseConnected"
        class="absolute inset-0 z-50 flex items-center justify-center bg-base-100/60 backdrop-blur-sm"
      >
        <div class="flex flex-col items-center gap-3 bg-base-200 rounded-2xl px-8 py-6 shadow-xl border border-base-300">
          <span class="loading loading-spinner loading-lg text-primary"></span>
          <span class="text-sm font-medium text-base-content/70">正在重连服务器...</span>
        </div>
      </div>
    </Transition>

    <!-- Asynchronous agent boot progress and event feed -->
    <BootStatusFeed />

    <!-- Global toast notifications -->
    <ToastHost />
  </div>
</template>

<style scoped>
.fade-enter-active,
.fade-leave-active {
  transition: opacity 0.3s ease;
}
.fade-enter-from,
.fade-leave-to {
  opacity: 0;
}
</style>
