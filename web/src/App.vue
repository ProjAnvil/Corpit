<script setup lang="ts">
import { computed, onMounted, onUnmounted } from 'vue'
import { useRoute } from 'vue-router'
import { useCorpStore } from '@/stores/corp'
import { useRoomsStore } from '@/stores/rooms'
import { useSettingsStore } from '@/stores/settings'
import { useThemeStore } from '@/stores/theme'
import NavRail from '@/components/NavRail.vue'
import AppSidebar from '@/components/AppSidebar.vue'
import ToastHost from '@/components/ToastHost.vue'

const corpStore = useCorpStore()
const roomsStore = useRoomsStore()
const settingsStore = useSettingsStore()
useThemeStore() // initialise theme on app startup
const route = useRoute()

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
  roomsStore.startSSE()
})

onUnmounted(() => {
  roomsStore.stopSSE()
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
