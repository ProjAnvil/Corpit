<script setup lang="ts">
import { computed } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ArrowLeft, Building2, Server, Puzzle, Paintbrush, Cpu, Languages } from 'lucide-vue-next'
import type { Component } from 'vue'

const route = useRoute()
const router = useRouter()

interface MenuItem {
  id: string
  label: string
  icon: Component
  route: string
}

interface MenuGroup {
  label: string
  items: MenuItem[]
}

const menuGroups: MenuGroup[] = [
  {
    label: '组织',
    items: [
      { id: 'org', label: '概览', icon: Building2, route: '/settings/org' },
    ],
  },
  {
    label: 'AI',
    items: [
      { id: 'providers', label: '模型服务', icon: Server, route: '/settings/providers' },
      { id: 'skills', label: '技能', icon: Puzzle, route: '/settings/skills' },
      { id: 'ai', label: 'AI 行为', icon: Cpu, route: '/settings/ai' },
    ],
  },
  {
    label: '偏好设置',
    items: [
      { id: 'appearance', label: '外观', icon: Paintbrush, route: '/settings/appearance' },
      { id: 'language', label: '语言', icon: Languages, route: '/settings/language' },
    ],
  },
]

const activeId = computed(() => {
  const path = route.path
  for (const group of menuGroups) {
    for (const item of group.items) {
      if (path === item.route || path.startsWith(item.route + '/')) {
        return item.id
      }
    }
  }
  return 'org'
})

function navigateTo(item: MenuItem) {
  router.push(item.route)
}
</script>

<template>
  <div class="flex h-full">
    <!-- Settings Sidebar -->
    <aside class="w-56 min-w-56 bg-base-200 border-r border-base-300 flex flex-col h-full">
      <!-- Header -->
      <div class="flex items-center gap-2 px-4 py-3 border-b border-base-300 shrink-0">
        <button
          class="btn btn-ghost btn-xs btn-circle"
          @click="router.push('/')"
          title="返回"
        >
          <ArrowLeft class="w-4 h-4" />
        </button>
        <span class="text-sm font-bold">设置</span>
      </div>

      <!-- Menu Groups -->
      <nav class="flex-1 overflow-y-auto py-2">
        <div v-for="(group, gi) in menuGroups" :key="group.label">
          <div
            v-if="gi > 0"
            class="mx-3 my-1.5 border-t border-base-300"
          ></div>
          <div class="text-[10px] font-semibold text-base-content/30 uppercase tracking-widest px-4 pt-2 pb-1">
            {{ group.label }}
          </div>
          <button
            v-for="item in group.items"
            :key="item.id"
            class="w-full flex items-center gap-2.5 px-4 py-2 text-left text-sm transition-colors"
            :class="activeId === item.id
              ? 'bg-primary/10 text-primary font-medium'
              : 'text-base-content/60 hover:bg-base-300 hover:text-base-content'"
            @click="navigateTo(item)"
          >
            <component :is="item.icon" class="w-4 h-4 shrink-0" />
            <span>{{ item.label }}</span>
          </button>
        </div>
      </nav>
    </aside>

    <!-- Content Area -->
    <main class="flex-1 overflow-y-auto">
      <div class="max-w-2xl mx-auto px-8 py-6">
        <RouterView />
      </div>
    </main>
  </div>
</template>
