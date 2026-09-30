<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { Check, Lock, Plus, Puzzle } from 'lucide-vue-next'
import type { SkillLibraryItem } from '@/types'

const props = defineProps<{
  skill: SkillLibraryItem
  installed: boolean
  pending: boolean
  dragging: boolean
}>()

const emit = defineEmits<{
  attach: [name: string]
  dragstart: [name: string]
  dragend: []
}>()

const { t } = useI18n()

// Disabled when the skill is switched off in the registry or an attach for it
// is already in flight. Installed cards are also non-interactive (no request
// should be fired; duplicates are caught by the composable anyway).
const disabled = computed(() => !props.skill.enabled || props.pending)
const draggable = computed(() => props.skill.enabled && !props.installed && !props.pending)

function onDragStart(e: DragEvent) {
  if (!draggable.value || !e.dataTransfer) return
  e.dataTransfer.setData('text/plain', props.skill.name)
  e.dataTransfer.effectAllowed = 'copy'
  emit('dragstart', props.skill.name)
}

function onClick() {
  if (props.installed || disabled.value) return
  emit('attach', props.skill.name)
}
</script>

<template>
  <button
    type="button"
    class="group w-full text-left bg-base-200 rounded-xl p-3 border transition-all motion-reduce:transition-none motion-reduce:transform-none
      focus-visible:ring-2 ring-primary ring-offset-2 ring-offset-base-100 rounded-xl"
    :class="[
      installed
        ? 'bg-secondary/10 border-secondary/20'
        : 'border-base-300/50 hover:bg-base-300',
      dragging ? 'opacity-40 ring-1 ring-primary/40' : '',
      installed || disabled ? 'cursor-default' : 'cursor-pointer',
    ]"
    :aria-disabled="installed || disabled"
    :draggable="draggable"
    :data-skill-card="skill.name"
    @dragstart="onDragStart"
    @dragend="emit('dragend')"
    @click="onClick"
    @keydown.enter.prevent="onClick"
  >
    <div class="flex items-start gap-2.5">
      <div
        class="w-8 h-8 rounded-lg flex items-center justify-center shrink-0 mt-0.5"
        :class="skill.source === 'bundled'
          ? 'bg-secondary/15 text-secondary'
          : skill.source === 'claude'
            ? 'bg-info/15 text-info'
            : 'bg-accent/15 text-accent'"
      >
        <Puzzle class="w-4 h-4" />
      </div>
      <div class="flex-1 min-w-0">
        <div class="text-sm font-medium truncate flex items-center gap-1.5">
          {{ skill.name }}
          <span
            v-if="installed"
            class="badge badge-sm badge-outline text-secondary shrink-0"
          >{{ t('skills.assembly.installedBadge') }}</span>
          <span
            v-if="!skill.enabled"
            class="badge badge-sm badge-ghost shrink-0"
          >{{ t('skills.assembly.disabledBadge') }}</span>
        </div>
        <div class="text-xs text-base-content/40 mt-0.5 line-clamp-2" :title="skill.description">
          {{ skill.description || '—' }}
        </div>
      </div>
      <div class="shrink-0 mt-0.5">
        <span v-if="installed" class="text-secondary" :title="t('skills.assembly.installedBadge')">
          <Check class="w-4 h-4" />
        </span>
        <span
          v-else-if="pending"
          class="loading loading-spinner loading-xs text-primary"
          :aria-label="t('skills.assembly.installedBadge')"
        />
        <span
          v-else-if="!skill.enabled"
          class="text-base-content/25"
          :title="t('skills.assembly.disabledTooltip')"
        >
          <Lock class="w-4 h-4" />
        </span>
        <span v-else class="text-base-content/30 group-hover:text-primary" aria-hidden="true">
          <Plus class="w-4 h-4" />
        </span>
      </div>
    </div>
  </button>
</template>
