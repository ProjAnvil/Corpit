<script setup lang="ts">
/**
 * Assembly Center shell (DSN_39 + DSN_40 appendix D1): in-page tabs —
 * skills assembly | MCP assembly | skill library scan. The shell owns only
 * tab state (synced with ?tab=, legacy "assembly" → skills) and the shared
 * ?agent= deep link; each bench owns its data.
 */
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import AssemblyBench from '@/components/skills/AssemblyBench.vue'
import ScanPanel from '@/components/skills/ScanPanel.vue'
import McpBench from '@/components/mcp/McpBench.vue'

type Tab = 'skills' | 'mcp' | 'scan'

const { t } = useI18n()
const route = useRoute()
const router = useRouter()

function initialTab(): Tab {
  const q = route.query.tab
  if (q === 'mcp') return 'mcp'
  if (q === 'scan') return 'scan'
  if (q === 'skills' || q === 'assembly' || !q) return 'skills' // legacy "assembly"
  return 'skills'
}

const activeTab = ref<Tab>(initialTab())
const skillsBench = ref<InstanceType<typeof AssemblyBench> | null>(null)
const mcpBench = ref<InstanceType<typeof McpBench> | null>(null)

watch(activeTab, (tab) => {
  void router.replace({ query: { ...route.query, tab: tab === 'skills' ? undefined : tab } })
})

const preselectAgentId = typeof route.query.agent === 'string' ? route.query.agent : undefined
</script>

<template>
  <div class="flex flex-col h-full min-h-0">
    <div class="shrink-0 pb-4">
      <h2 class="text-lg font-bold">{{ t('skills.assembly.title') }}</h2>
      <p class="text-sm text-base-content/50 mt-1">{{ t('skills.assembly.subtitle') }}</p>
      <div role="tablist" class="tabs tabs-box mt-3 w-fit">
        <button
          v-for="tab in (['skills', 'mcp', 'scan'] as Tab[])"
          :key="tab"
          role="tab"
          class="tab"
          :class="activeTab === tab ? 'tab-active' : ''"
          :aria-selected="activeTab === tab"
          :data-testid="`tab-${tab}`"
          @click="activeTab = tab"
        >{{ t(`skills.tabs.${tab}`) }}</button>
      </div>
    </div>

    <div class="flex-1 min-h-0">
      <div v-show="activeTab === 'skills'" role="tabpanel" class="h-full">
        <AssemblyBench ref="skillsBench" @scan-request="activeTab = 'scan'" />
      </div>
      <div v-show="activeTab === 'mcp'" role="tabpanel" class="h-full">
        <McpBench ref="mcpBench" />
      </div>
      <div v-if="activeTab === 'scan'" role="tabpanel" class="overflow-y-auto h-full">
        <ScanPanel @scanned="skillsBench?.refreshLibrary(); mcpBench?.refreshServices()" />
      </div>
    </div>
  </div>
</template>
