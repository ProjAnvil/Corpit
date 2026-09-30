<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { Plug } from 'lucide-vue-next'
import type { McpService } from '@/types'
import McpServiceCard from './McpServiceCard.vue'

defineProps<{
  services: McpService[]
  installedIds: string[]
  pendingIds: string[]
  attachDisabledReason: 'allow-all' | 'provider' | null
  testingId: string | null
  testResults: Record<string, { result: 'ok' | 'error'; message?: string }>
  loading?: boolean
  error?: string
}>()

const emit = defineEmits<{
  attach: [id: string]
  test: [id: string]
  edit: [svc: McpService]
  'request-delete': [svc: McpService]
  'toggle-enabled': [svc: McpService, enabled: boolean]
  create: []
  retry: []
}>()

const { t } = useI18n()
</script>

<template>
  <div class="flex flex-col h-full" data-testid="mcp-service-panel">
    <div class="px-4 pt-4 pb-2 shrink-0 flex items-center justify-between">
      <div class="text-xs font-semibold uppercase tracking-widest text-base-content/40">
        {{ t('mcp.assembly.subtitle').split('（')[0] }}
      </div>
      <button
        class="btn btn-primary btn-xs gap-1"
        data-testid="mcp-new-service"
        @click="emit('create')"
      >
        <Plug class="w-3.5 h-3.5" />
        {{ t('mcp.service.newButton') }}
      </button>
    </div>

    <div class="flex-1 overflow-y-auto px-4 pb-4 space-y-2">
      <div v-if="loading" class="space-y-2" aria-busy="true">
        <div v-for="i in 3" :key="i" class="skeleton h-20 rounded-xl bg-base-200" />
      </div>

      <div v-else-if="error" class="text-center py-8 space-y-2">
        <p class="text-xs text-error">{{ error }}</p>
        <button class="btn btn-ghost btn-xs" @click="emit('retry')">{{ t('mcp.error.retry') }}</button>
      </div>

      <div v-else-if="services.length === 0" class="text-center py-10 space-y-2">
        <Plug class="w-8 h-8 text-base-content/15 mx-auto" />
        <p class="text-sm text-base-content/40">MCP 服务库为空</p>
        <p class="text-xs text-base-content/25">{{ t('mcp.assembly.emptyInstalledNoServices') }}</p>
        <button class="btn btn-primary btn-xs" @click="emit('create')">{{ t('mcp.service.newButton') }}</button>
      </div>

      <template v-else>
        <McpServiceCard
          v-for="svc in services"
          :key="svc.id"
          :service="svc"
          :installed="installedIds.includes(svc.id)"
          :pending="pendingIds.includes(svc.id)"
          :attach-disabled="attachDisabledReason !== null || !svc.enabled"
          :attach-disabled-reason="attachDisabledReason"
          :testing="testingId === svc.id"
          :test-result="testResults[svc.id]?.result"
          :test-message="testResults[svc.id]?.message"
          @attach="emit('attach', $event)"
          @test="emit('test', $event)"
          @edit="emit('edit', $event)"
          @request-delete="emit('request-delete', $event)"
          @toggle-enabled="(s, en) => emit('toggle-enabled', s, en)"
        />
      </template>
    </div>
  </div>
</template>
