<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { Lock, X } from 'lucide-vue-next'
import type { AgentSkillAttachment } from '@/types'

const props = defineProps<{
  skill: AgentSkillAttachment
  pending?: boolean
  /** Resolves an agentID origin to its display name (agent-to-agent grants). */
  agentNameById?: Record<string, string>
}>()

const emit = defineEmits<{
  detach: [name: string]
}>()

const { t } = useI18n()

const originLabel = computed(() => {
  switch (props.skill.origin) {
    case 'builtin':
      return t('skills.assembly.origin.builtin')
    case 'human':
      return t('skills.assembly.origin.human')
    case 'system':
    case 'migration':
      return t('skills.assembly.origin.system')
    default: {
      const name = props.agentNameById?.[props.skill.origin]
      return t('skills.assembly.origin.agent', { name: name ?? props.skill.origin })
    }
  }
})
</script>

<template>
  <div
    class="group bg-base-200 rounded-xl p-3 border border-base-300/50 flex items-start gap-2.5 transition-all motion-reduce:transition-none"
    :class="pending ? 'opacity-60' : ''"
    :data-installed-card="skill.name"
  >
    <div class="flex-1 min-w-0">
      <div class="text-sm font-medium truncate flex items-center gap-1.5">
        {{ skill.name }}
        <span v-if="skill.pinned" class="badge badge-sm badge-primary badge-outline shrink-0">
          {{ t('skills.assembly.defaultBadge') }}
        </span>
      </div>
      <div class="text-xs text-base-content/40 mt-0.5 flex items-center gap-2">
        <span
          class="badge badge-sm badge-outline shrink-0"
          :class="skill.source === 'bundled'
            ? 'text-secondary' : skill.source === 'claude' ? 'text-info' : 'text-accent'"
          :title="t(`skills.source.${skill.source}`)"
        >{{ t(`skills.source.${skill.source}`) }}</span>
        <span class="truncate" :title="originLabel">{{ originLabel }}</span>
      </div>
    </div>
    <div class="shrink-0 flex items-center gap-1 mt-0.5">
      <span v-if="pending" class="loading loading-spinner loading-xs text-primary" />
      <span
        v-if="skill.pinned"
        class="text-base-content/25"
        :title="t('skills.assembly.pinnedTooltip')"
      >
        <Lock class="w-3.5 h-3.5" />
      </span>
      <button
        v-else
        type="button"
        class="btn btn-ghost btn-xs btn-square text-base-content/40 hover:text-error hover:bg-error/10
          opacity-0 group-hover:opacity-100 focus-visible:opacity-100 transition-opacity motion-reduce:transition-none
          focus-visible:ring-2 ring-primary"
        :aria-label="t('skills.assembly.detach')"
        :data-detach="skill.name"
        @click="emit('detach', skill.name)"
      >
        <X class="w-4 h-4" />
      </button>
    </div>
  </div>
</template>
