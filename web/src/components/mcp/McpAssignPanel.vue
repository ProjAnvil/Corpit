<script setup lang="ts">
/**
 * The middle column of the MCP bench: the agent-scoped "allow all" switch bar
 * (DSN_40 appendix D2) plus the per-service whitelist. allow-all keeps the
 * whitelist visible but row-disabled; non-langchain agents render an info banner
 * and a read-only view.
 */
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { Info, Plug } from 'lucide-vue-next'
import type { Agent, McpService } from '@/types'

const props = defineProps<{
  agent: Agent | null
  allowAll: boolean
  allowAllPending: boolean
  assigned: McpService[]
  pendingIds: string[]
  providerBlocked: boolean
  allEnabledCount: number
  loading?: boolean
  error?: string
  /** Whitelist names that no longer resolve to a service (deleted upstream). */
  danglingNames?: string[]
}>()

const emit = defineEmits<{
  'toggle-allow-all': [v: boolean]
  detach: [id: string]
  'create-request': []
  retry: []
}>()

const { t } = useI18n()

const allowAllDisabled = computed(() => props.providerBlocked || props.allowAllPending || !props.agent)

const hint = computed(() => {
  if (props.allowAll) {
    return t('mcp.assembly.allowAllHintOn', { n: props.allEnabledCount })
  }
  if (props.assigned.length === 0) {
    return t('mcp.assembly.allowAllHintOffEmpty', { agent: props.agent?.name ?? '' })
  }
  return t('mcp.assembly.allowAllHintOff', { n: props.assigned.length })
})
</script>

<template>
  <div class="flex flex-col h-full" data-testid="mcp-assign-panel">
    <div class="px-5 pt-4 pb-2 shrink-0 space-y-3">
      <template v-if="agent">
        <div class="text-sm font-semibold truncate">{{ agent.name }}</div>
        <div class="text-xs text-base-content/40">{{ agent.role }}</div>
      </template>

      <!-- Non-langchain engine banner -->
      <div v-if="providerBlocked && agent" class="alert alert-info py-2 px-3 text-xs">
        <Info class="w-4 h-4 shrink-0" />
        <span>{{ t('mcp.assembly.providerBanner', { name: agent.name, provider: agent.provider }) }}</span>
      </div>

      <!-- allow_all switch bar -->
      <div class="bg-base-200 rounded-xl border border-base-300/50 p-3 flex items-start gap-3">
        <label class="flex items-center gap-2 cursor-pointer select-none flex-1">
          <input
            type="checkbox"
            class="toggle toggle-primary toggle-sm"
            :checked="allowAll"
            :disabled="allowAllDisabled"
            data-testid="mcp-allow-all-toggle"
            @change="emit('toggle-allow-all', !allowAll)"
          />
          <span class="text-sm font-medium">{{ t('mcp.assembly.allowAllLabel') }}</span>
          <span v-if="allowAllPending" class="loading loading-spinner loading-xs text-primary" />
        </label>
        <div class="text-xs flex-1" :class="!allowAll && assigned.length === 0 ? 'text-warning' : 'text-base-content/50'">
          {{ hint }}
        </div>
      </div>

      <!-- allow-all notice -->
      <div v-if="allowAll && !providerBlocked" class="bg-info/10 text-info text-xs rounded-lg px-3 py-2">
        {{ t('mcp.assembly.disabledByAllowAll') }}
      </div>
    </div>

    <div class="flex-1 overflow-y-auto px-5 pb-4 space-y-2">
      <div v-if="loading" class="space-y-2" aria-busy="true">
        <div v-for="i in 2" :key="i" class="skeleton h-14 rounded-xl bg-base-200" />
      </div>

      <div v-else-if="error" class="text-center py-6 space-y-2">
        <p class="text-xs text-error">{{ error }}</p>
        <button class="btn btn-ghost btn-xs" @click="emit('retry')">{{ t('mcp.error.retry') }}</button>
      </div>

      <template v-else>
        <div class="text-xs text-base-content/40 flex items-center justify-between">
          <span>{{ t('mcp.assembly.installedTitle') }} · {{ t('mcp.assembly.installedCount', { n: assigned.length }) }}</span>
        </div>

        <div
          v-if="assigned.length === 0 && danglingNames?.length === 0"
          class="text-center py-8 px-4 rounded-xl border-2 border-dashed border-base-300/60"
          data-testid="mcp-assigned-empty"
        >
          <Plug class="w-6 h-6 text-base-content/15 mx-auto mb-1" />
          <p class="text-sm text-base-content/40">{{ t('mcp.assembly.emptyInstalled') }}</p>
        </div>

        <div
          v-for="svc in assigned"
          :key="svc.id"
          class="bg-base-200 rounded-xl p-3 border border-base-300/50 flex items-center gap-2 transition-opacity motion-reduce:transition-none"
          :class="allowAll ? 'opacity-50' : ''"
        >
          <span
            class="badge badge-sm font-mono shrink-0"
            :class="svc.transport === 'http'
              ? 'badge-outline text-info' : svc.transport === 'sse'
                ? 'badge-outline text-warning' : 'badge-ghost'"
          >{{ svc.transport.toUpperCase() }}</span>
          <div class="flex-1 min-w-0">
            <div class="text-sm truncate">{{ svc.name }}</div>
            <div v-if="!svc.enabled" class="text-[10px] text-warning">{{ t('mcp.service.notEnabledBadge') }}</div>
          </div>
          <span v-if="pendingIds.includes(svc.id)" class="loading loading-spinner loading-xs text-primary" />
          <button
            type="button"
            class="btn btn-ghost btn-xs btn-square text-base-content/40 hover:text-error hover:bg-error/10"
            :disabled="allowAll || providerBlocked"
            :aria-label="t('mcp.assembly.detach')"
            :data-mcp-detach="svc.name"
            @click="emit('detach', svc.id)"
          >✕</button>
        </div>

        <!-- Dangling whitelist entries (service deleted upstream) -->
        <div
          v-for="name in danglingNames ?? []"
          :key="name"
          class="bg-base-200/50 rounded-xl p-3 border border-dashed border-base-300/60 flex items-center gap-2 opacity-60"
        >
          <span class="badge badge-sm badge-ghost">?</span>
          <div class="flex-1 text-sm text-base-content/50">{{ name }}</div>
          <span class="text-[10px] text-base-content/30">服务已不存在</span>
          <button
            type="button"
            class="btn btn-ghost btn-xs btn-square text-base-content/40 hover:text-error"
            :disabled="allowAll || providerBlocked"
            :data-mcp-detach="name"
            @click="emit('detach', '__dangling__:' + name)"
          >✕</button>
        </div>
      </template>
    </div>
  </div>
</template>
