<script setup lang="ts">
import { computed } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { BrainCircuit, Building2, ListTodo, MessageSquare, Network, Settings, Users } from 'lucide-vue-next'

const route = useRoute()
const router = useRouter()

const navItems = [
  { id: 'chat', icon: MessageSquare, label: '聊天', path: '/' },
  { id: 'agents', icon: Users, label: '团队', path: '/agents' },
  { id: 'tasks', icon: ListTodo, label: '任务', path: '/tasks' },
  { id: 'relationships', icon: Network, label: '关系', path: '/relationships' },
  { id: 'thinking', icon: BrainCircuit, label: '思考', path: '/thinking' },
]

const activeTab = computed(() => {
  if (route.path.startsWith('/settings')) return 'settings'
  if (route.path.startsWith('/agents')) return 'agents'
  if (route.path.startsWith('/tasks')) return 'tasks'
  if (route.path.startsWith('/relationships')) return 'relationships'
  if (route.path.startsWith('/thinking')) return 'thinking'
  return 'chat'
})
</script>

<template>
  <nav class="w-14 min-w-14 bg-base-300 border-r border-base-300 flex flex-col items-center h-full">
    <!-- Brand -->
    <div class="pt-3 pb-4">
      <div class="w-9 h-9 rounded-xl bg-primary/20 flex items-center justify-center">
        <Building2 class="w-5 h-5 text-primary" />
      </div>
    </div>

    <!-- Nav items -->
    <div class="flex-1 flex flex-col items-center gap-1">
      <button
        v-for="item in navItems"
        :key="item.id"
        class="flex flex-col items-center gap-0.5 w-11 py-1.5 rounded-lg transition-colors"
        :class="activeTab === item.id
          ? 'bg-primary/15 text-primary'
          : 'text-base-content/40 hover:text-base-content/70 hover:bg-base-content/5'"
        @click="router.push(item.path)"
      >
        <component :is="item.icon" class="w-4.5 h-4.5" />
        <span class="text-[10px] leading-tight">{{ item.label }}</span>
      </button>
    </div>

    <!-- Settings at bottom -->
    <div class="pb-3">
      <button
        class="flex flex-col items-center gap-0.5 w-11 py-1.5 rounded-lg transition-colors"
        :class="activeTab === 'settings'
          ? 'bg-primary/15 text-primary'
          : 'text-base-content/40 hover:text-base-content/70 hover:bg-base-content/5'"
        @click="router.push('/settings')"
      >
        <Settings class="w-4.5 h-4.5" />
        <span class="text-[10px] leading-tight">设置</span>
      </button>
    </div>
  </nav>
</template>
