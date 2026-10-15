<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { Lock, UserRound } from 'lucide-vue-next'
import type { Agent } from '@/types'

defineProps<{
  agents: Agent[]
  selectedId: string | null
  loading?: boolean
  error?: string
  /** Agent IDs that cannot participate in this bench (e.g. non-langchain engines in the MCP bench, DSN_40). */
  lockedIds?: string[]
  /** Tooltip/aria-label explaining why a locked row is locked. */
  lockedReason?: string
}>()

const emit = defineEmits<{
  select: [id: string]
  retry: []
  'goto-agents': []
}>()

const { t } = useI18n()
</script>

<template>
  <div class="flex flex-col h-full" data-testid="agent-pick-list">
    <div class="px-3 pt-4 pb-2 shrink-0">
      <div class="text-xs font-semibold uppercase tracking-widest text-base-content/40">
        {{ t('skills.assembly.agentColumn') }}
      </div>
    </div>

    <div class="flex-1 overflow-y-auto px-2 pb-3 space-y-0.5">
      <!-- Loading skeleton -->
      <div v-if="loading" class="space-y-1.5 px-1" aria-busy="true">
        <div v-for="i in 5" :key="i" class="skeleton h-11 rounded-lg bg-base-200" />
      </div>

      <!-- Error -->
      <div v-else-if="error" class="text-center py-8 space-y-2 px-2">
        <p class="text-xs text-error">{{ error }}</p>
        <button class="btn btn-ghost btn-xs" @click="emit('retry')">
          {{ t('skills.error.retry') }}
        </button>
      </div>

      <!-- Empty -->
      <div v-else-if="agents.length === 0" class="text-center py-10 px-2 space-y-2">
        <UserRound class="w-7 h-7 text-base-content/15 mx-auto" />
        <p class="text-sm text-base-content/40">{{ t('skills.assembly.emptyAgentsTitle') }}</p>
        <p class="text-xs text-base-content/25">{{ t('skills.assembly.emptyAgentsHint') }}</p>
        <button class="btn btn-ghost btn-xs" @click="emit('goto-agents')">
          {{ t('skills.assembly.emptyAgentsAction') }}
        </button>
      </div>

      <button
        v-for="a in agents"
        v-else
        :key="a.id"
        type="button"
        class="w-full flex items-center gap-2 px-2.5 py-2 rounded-lg text-left transition-colors motion-reduce:transition-none
          focus-visible:ring-2 ring-primary ring-offset-2 ring-offset-base-100"
        :class="a.id === selectedId
          ? 'bg-primary/10 text-primary'
          : 'text-base-content/70 hover:bg-base-200'"
        :data-agent-item="a.name"
        @click="emit('select', a.id)"
      >
        <div
          class="w-7 h-7 rounded-lg flex items-center justify-center shrink-0 text-xs font-semibold"
          :class="a.id === selectedId ? 'bg-primary/15 text-primary' : 'bg-base-200 text-base-content/50'"
        >
          {{ a.name.slice(0, 1) }}
        </div>
        <div class="flex-1 min-w-0">
          <div class="text-sm truncate">{{ a.name }}</div>
          <div class="text-[11px] text-base-content/35 truncate">{{ a.role }}</div>
        </div>
        <span v-if="a.skills_count !== undefined" class="badge badge-sm badge-ghost shrink-0">
          {{ a.skills_count }}
        </span>
        <span
          v-if="lockedIds?.includes(a.id)"
          class="text-base-content/25 shrink-0"
          :title="lockedReason"
          :aria-label="lockedReason"
        ><Lock class="w-3.5 h-3.5" /></span>
      </button>
    </div>
  </div>
</template>
