<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { Check, Lock, Plus, Puzzle, Trash2 } from 'lucide-vue-next'
import type { SkillLibraryItem } from '@/types'

const props = defineProps<{
  skill: SkillLibraryItem
  installed: boolean
  pending: boolean
  dragging: boolean
}>()

const emit = defineEmits<{
  attach: [name: string]
  delete: [skill: SkillLibraryItem]
  dragstart: [name: string]
  dragend: []
}>()

const { t } = useI18n()

// Disabled when the skill is switched off in the registry or an attach for it
// is already in flight. Installed cards are also non-interactive (no request
// should be fired; duplicates are caught by the composable anyway).
const disabled = computed(() => !props.skill.enabled || props.pending)
const draggable = computed(() => props.skill.enabled && !props.installed && !props.pending)
// Bundled skills ship with the binary and cannot be deleted (server rejects
// with 400 — the next Sync would re-upsert them anyway).
const deletable = computed(() => props.skill.source !== 'bundled')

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

// Keyboard activation for the card body (a11y equivalent of the former
// <button>). Enter/space pressed on an inner control (the delete button)
// must NOT trigger attach — that control activates itself natively.
function onKeydown(e: KeyboardEvent) {
  if (e.target !== e.currentTarget) return
  if (e.key === 'Enter' || e.key === ' ') {
    e.preventDefault()
    onClick()
  }
}
</script>

<template>
  <div
    role="button"
    tabindex="0"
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
    @keydown="onKeydown"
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
      <div class="shrink-0 mt-0.5 flex items-center gap-1.5">
        <button
          v-if="deletable"
          type="button"
          class="text-base-content/25 hover:text-error focus-visible:text-error p-1 -m-1 rounded-lg
            focus-visible:ring-2 ring-error ring-offset-2 ring-offset-base-100"
          :title="t('skills.assembly.deleteTooltip')"
          :aria-label="t('skills.assembly.deleteTooltip')"
          :data-delete-skill="skill.name"
          @click.stop="emit('delete', skill)"
        >
          <Trash2 class="w-3.5 h-3.5" />
        </button>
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
  </div>
</template>
