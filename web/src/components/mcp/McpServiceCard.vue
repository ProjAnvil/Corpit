<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { Check, Lock, Plug, Plus, Radio, TriangleAlert } from 'lucide-vue-next'
import type { McpService } from '@/types'

defineProps<{
  service: McpService
  installed: boolean
  pending: boolean
  attachDisabled: boolean
  attachDisabledReason: 'allow-all' | 'provider' | null
  testing: boolean
  testResult?: 'ok' | 'error'
  testMessage?: string
}>()

const emit = defineEmits<{
  attach: [id: string]
  test: [id: string]
  edit: [svc: McpService]
  'request-delete': [svc: McpService]
  'toggle-enabled': [svc: McpService, enabled: boolean]
}>()

const { t } = useI18n()

// The card body is a div (not a button) because it hosts sibling action
// buttons — nested buttons are invalid HTML (appendix §9.7).
function onCardClick(attachDisabled: boolean, installed: boolean, id: string) {
  if (attachDisabled || installed) return
  emit('attach', id)
}
</script>

<template>
  <div
    class="group bg-base-200 rounded-xl p-3 border transition-all motion-reduce:transition-none"
    :class="[
      installed ? 'bg-secondary/10 border-secondary/20' : 'border-base-300/50 hover:bg-base-300',
      pending ? 'opacity-60' : '',
      attachDisabled && !installed ? 'opacity-70' : '',
    ]"
    :data-mcp-card="service.name"
    @click="onCardClick(attachDisabled, installed, service.id)"
  >
    <div class="flex items-start gap-2.5">
      <div class="w-8 h-8 rounded-lg bg-info/15 text-info flex items-center justify-center shrink-0 mt-0.5">
        <Plug class="w-4 h-4" />
      </div>
      <div class="flex-1 min-w-0">
        <div class="text-sm font-medium truncate flex items-center gap-1.5">
          {{ service.name }}
          <span
            class="badge badge-sm shrink-0 font-mono"
            :class="service.transport === 'http'
              ? 'badge-outline text-info' : service.transport === 'sse'
                ? 'badge-outline text-warning' : 'badge-ghost'"
          >{{ service.transport.toUpperCase() }}</span>
          <span v-if="!service.enabled" class="badge badge-sm badge-ghost shrink-0">
            {{ t('mcp.service.notEnabledBadge') }}
          </span>
          <span v-if="installed" class="badge badge-sm badge-outline text-secondary shrink-0">
            {{ t('skills.assembly.installedBadge') }}
          </span>
        </div>
        <div class="text-[11px] text-base-content/40 mt-0.5 font-mono truncate" :title="service.transport === 'stdio' ? `${service.command} ${service.args.join(' ')}` : service.url">
          {{ service.transport === 'stdio'
            ? [service.command, ...service.args].join(' ')
            : service.url }}
        </div>
        <div class="text-[11px] text-base-content/30 mt-0.5">
          {{ service.used_by_count }} · {{ service.headers_configured || service.env_configured ? '🔐' : '' }}
        </div>
      </div>
      <div class="shrink-0 flex items-center gap-1">
        <label
          v-if="!installed"
          class="flex items-center gap-1 cursor-pointer text-[11px] text-base-content/40"
          :title="t('mcp.service.enabledLabel')"
          @click.stop
        >
          <input
            type="checkbox"
            class="toggle toggle-xs toggle-primary"
            :checked="service.enabled"
            :disabled="testing"
            @change="emit('toggle-enabled', service, !service.enabled)"
          />
        </label>
        <span
          v-if="installed"
          class="text-secondary"
          :title="t('skills.assembly.installedBadge')"
        ><Check class="w-4 h-4" /></span>
        <span v-else-if="pending" class="loading loading-spinner loading-xs text-primary" />
        <span
          v-else-if="attachDisabled"
          class="text-base-content/25"
          :title="attachDisabledReason === 'allow-all'
            ? t('mcp.assembly.attachLockedByAllowAll')
            : t('mcp.assembly.providerLock')"
        ><Lock class="w-4 h-4" /></span>
        <span v-else class="text-base-content/30 group-hover:text-primary" aria-hidden="true">
          <Plus class="w-4 h-4" />
        </span>
      </div>
    </div>

    <!-- Action row: independent buttons; whole row disabled while testing. -->
    <div class="flex items-center gap-1 mt-2 pt-2 border-t border-base-300/40">
      <button
        type="button"
        class="btn btn-ghost btn-xs gap-1"
        :disabled="testing"
        :data-mcp-test="service.name"
        @click.stop="emit('test', service.id)"
      >
        <span v-if="testing" class="loading loading-spinner loading-xs" />
        <Radio v-else class="w-3.5 h-3.5" />
        {{ testing ? t('mcp.service.testing') : t('mcp.service.test') }}
      </button>
      <template v-if="testResult === 'ok'">
        <span class="text-success text-xs flex items-center gap-1">
          <Check class="w-3.5 h-3.5" />{{ t('mcp.service.testOk') }}
        </span>
      </template>
      <template v-else-if="testResult === 'error'">
        <span class="text-error text-xs flex items-center gap-1" :title="testMessage">
          <TriangleAlert class="w-3.5 h-3.5" />{{ t('mcp.service.testFailed') }}
        </span>
      </template>
      <div class="flex-1" />
      <button
        type="button"
        class="btn btn-ghost btn-xs"
        :disabled="testing"
        :data-mcp-edit="service.name"
        @click.stop="emit('edit', service)"
      >{{ t('mcp.service.editButton') }}</button>
      <button
        type="button"
        class="btn btn-ghost btn-xs btn-square text-base-content/40 hover:text-error hover:bg-error/10"
        :disabled="testing"
        :aria-label="t('mcp.service.deleteConfirm')"
        :data-mcp-delete="service.name"
        @click.stop="emit('request-delete', service)"
      >✕</button>
    </div>
    <p
      v-if="testResult === 'error' && testMessage"
      class="text-[11px] text-error mt-1 break-all"
      aria-live="polite"
    >{{ testMessage }}</p>
  </div>
</template>
