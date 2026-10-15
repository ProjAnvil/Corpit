<script setup lang="ts">
import { computed } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { ArrowLeft, Building2, Server, Puzzle, Paintbrush, Cpu, Languages, ShieldCheck, ShieldAlert, Database, Package, Scale } from 'lucide-vue-next'
import type { Component } from 'vue'

const route = useRoute()
const router = useRouter()
const { t } = useI18n()

interface MenuItem {
  id: string
  labelKey: string
  icon: Component
  route: string
}

interface MenuGroup {
  labelKey: string
  items: MenuItem[]
}

const menuGroups: MenuGroup[] = [
  {
    labelKey: 'settings.organization',
    items: [
      { id: 'org', labelKey: 'settings.overview', icon: Building2, route: '/settings/org' },
    ],
  },
  {
    labelKey: 'settings.ai',
    items: [
      { id: 'providers', labelKey: 'settings.modelServices', icon: Server, route: '/settings/providers' },
      { id: 'memory', labelKey: 'settings.memory', icon: Database, route: '/settings/memory' },
      { id: 'decision', labelKey: 'settings.decision', icon: Scale, route: '/settings/decision' },
      { id: 'security', labelKey: 'settings.security', icon: ShieldCheck, route: '/settings/security' },
      { id: 'permissions', labelKey: 'settings.permissionBoundary', icon: ShieldAlert, route: '/settings/permissions' },
      { id: 'skills', labelKey: 'settings.skills', icon: Puzzle, route: '/settings/skills' },
      { id: 'python-bridge', labelKey: 'settings.pythonBridge', icon: Package, route: '/settings/python-bridge' },
      { id: 'ai', labelKey: 'settings.aiBehavior', icon: Cpu, route: '/settings/ai' },
    ],
  },
  {
    labelKey: 'settings.preferences',
    items: [
      { id: 'appearance', labelKey: 'settings.appearance', icon: Paintbrush, route: '/settings/appearance' },
      { id: 'language', labelKey: 'settings.language', icon: Languages, route: '/settings/language' },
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
          :title="t('settings.back')"
        >
          <ArrowLeft class="w-4 h-4" />
        </button>
        <span class="text-sm font-bold">{{ t('settings.title') }}</span>
      </div>

      <!-- Menu Groups -->
      <nav class="flex-1 overflow-y-auto py-2">
        <div v-for="(group, gi) in menuGroups" :key="group.labelKey">
          <div
            v-if="gi > 0"
            class="mx-3 my-1.5 border-t border-base-300"
          ></div>
          <div class="text-[10px] font-semibold text-base-content/30 uppercase tracking-widest px-4 pt-2 pb-1">
            {{ t(group.labelKey) }}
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
            <span>{{ t(item.labelKey) }}</span>
          </button>
        </div>
      </nav>
    </aside>

    <!-- Content Area: the skills center (DSN_39) is a wide three-column work
         bench, so its route widens the container; every other setting page
         keeps the narrow centered column. -->
    <main class="flex-1 overflow-y-auto" :class="route.name === 'settings-skills' ? 'flex' : ''">
      <div
        :class="route.name === 'settings-skills'
          ? 'w-full max-w-[1400px] mx-auto px-6 py-6 flex-1 flex flex-col min-h-0'
          : 'max-w-2xl mx-auto px-8 py-6'"
      >
        <RouterView />
      </div>
    </main>
  </div>
</template>
