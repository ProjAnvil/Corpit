<script setup lang="ts">
/**
 * Read-only external-MCP summary for the agent detail tools tab (DSN_40
 * appendix D8): allow-all state line + assembled service chips + deep link
 * into the assembly center's MCP tab.
 */
import { computed, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Plug, Wrench } from 'lucide-vue-next'
import { getAgentSettings, listMcpServices } from '@/api/client'
import type { McpService } from '@/types'

const props = defineProps<{ agentId: string; provider?: string }>()

const { t } = useI18n()

const services = ref<McpService[]>([])
const allowAll = ref(true)
const whitelist = ref<string[]>([])
const loading = ref(false)
const error = ref('')

const providerBlocked = computed(() => !!props.provider && props.provider !== 'claude' && props.provider !== 'langchain')
const assignedChips = computed(() => {
  if (allowAll.value) return services.value.filter((s) => s.enabled)
  return whitelist.value
    .map((name) => services.value.find((s) => s.name === name))
    .filter((s): s is McpService => !!s)
})

async function load() {
  loading.value = true
  error.value = ''
  try {
    const [svcRes, settings] = await Promise.all([listMcpServices(), getAgentSettings(props.agentId)])
    services.value = svcRes.services ?? []
    allowAll.value = settings.allow_all_mcp ?? true
    whitelist.value = settings.mcp_services ?? []
  } catch {
    error.value = t('mcp.error.loadServices')
  } finally {
    loading.value = false
  }
}

onMounted(load)
watch(() => props.agentId, load)
</script>

<template>
  <div class="space-y-3" data-testid="agent-mcp-readonly">
    <div class="flex items-center justify-between gap-2">
      <div class="flex items-center gap-2">
        <Plug class="w-4 h-4 text-info" />
        <h4 class="font-semibold text-sm">{{ t('mcp.agentsTab.title') }}</h4>
      </div>
      <router-link
        :to="`/settings/skills?tab=mcp&agent=${encodeURIComponent(agentId)}`"
        class="btn btn-ghost btn-xs text-secondary gap-1"
        data-testid="goto-mcp-bench"
      >
        <Wrench class="w-3.5 h-3.5" />
        {{ t('mcp.agentsTab.goto') }}
      </router-link>
    </div>

    <div v-if="loading" class="flex justify-center py-3" aria-busy="true">
      <span class="loading loading-spinner loading-sm text-info"></span>
    </div>

    <div v-else-if="error" class="text-center py-2 space-y-2">
      <p class="text-xs text-error">{{ error }}</p>
      <button class="btn btn-ghost btn-xs" @click="load">{{ t('mcp.error.retry') }}</button>
    </div>

    <template v-else>
      <div v-if="providerBlocked" class="text-xs text-base-content/40">
        {{ t('mcp.agentsTab.providerHint') }}
      </div>
      <div class="text-xs" :class="allowAll ? 'text-base-content/50' : 'text-base-content/50'">
        {{ allowAll ? t('mcp.agentsTab.allowAllOn') : t('mcp.agentsTab.assignedCount', { n: assignedChips.length }) }}
      </div>
      <div v-if="assignedChips.length === 0" class="text-xs text-base-content/30">
        {{ t('mcp.agentsTab.empty') }}
      </div>
      <div v-else class="flex flex-wrap gap-1.5">
        <span
          v-for="svc in assignedChips"
          :key="svc.id"
          class="badge badge-sm badge-outline gap-1 font-mono"
          :class="svc.transport === 'http'
            ? 'text-info' : svc.transport === 'sse' ? 'text-warning' : ''"
        >
          {{ svc.name }} · {{ svc.transport.toUpperCase() }}
        </span>
      </div>
    </template>
  </div>
</template>
