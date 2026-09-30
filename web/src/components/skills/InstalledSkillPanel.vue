<script setup lang="ts">
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { MousePointerClick } from 'lucide-vue-next'
import type { Agent, AgentSkillAttachment } from '@/types'
import InstalledSkillCard from './InstalledSkillCard.vue'

const props = defineProps<{
  agent: Agent | null
  skills: AgentSkillAttachment[]
  pendingNames: string[]
  draggingName: string | null
  loading?: boolean
  error?: string
  agentNameById?: Record<string, string>
}>()

const emit = defineEmits<{
  detach: [name: string]
  drop: [name: string]
  retry: []
}>()

const { t } = useI18n()

// Drop-target highlight + duplicate shake (appendix §5.1).
const dragOver = ref(false)
const shaking = ref(false)
let shakeTimer: ReturnType<typeof setTimeout> | undefined

const wouldDuplicate = (name: string) => props.skills.some((s) => s.name === name)

function onDragOver(e: DragEvent) {
  if (!props.draggingName) return
  e.preventDefault()
  if (e.dataTransfer) e.dataTransfer.dropEffect = 'copy'
  dragOver.value = true
}

function onDragLeave() {
  dragOver.value = false
}

function onDrop(e: DragEvent) {
  dragOver.value = false
  const name = props.draggingName
  if (!name) return
  e.preventDefault()
  if (wouldDuplicate(name)) {
    // Front-end duplicate guard: no request, shake + info toast (via composable).
    shaking.value = true
    clearTimeout(shakeTimer)
    shakeTimer = setTimeout(() => (shaking.value = false), 300)
    return
  }
  emit('drop', name)
}
</script>

<template>
  <div
    class="flex-1 min-w-0 flex flex-col rounded-xl border-2 border-dashed transition-all motion-reduce:transition-none h-full"
    :class="[
      dragOver && draggingName && !wouldDuplicate(draggingName)
        ? 'border-primary bg-primary/5'
        : 'border-transparent',
      shaking ? 'animate-[shake_0.3s_ease-in-out]' : '',
    ]"
    data-testid="installed-panel"
    @dragover="onDragOver"
    @dragleave="onDragLeave"
    @drop="onDrop"
  >
    <div class="px-5 pt-4 pb-2 shrink-0">
      <template v-if="agent">
        <div class="text-sm font-semibold truncate">{{ agent.name }}</div>
        <div class="text-xs text-base-content/40 mt-0.5 flex items-center gap-2">
          <span>{{ agent.role }}</span>
          <span class="text-base-content/20">·</span>
          <span>{{ t('skills.assembly.installedTitle') }}</span>
          <span class="text-base-content/20">·</span>
          <span>{{ t('skills.assembly.installedCount', { n: skills.length }) }}</span>
        </div>
      </template>
    </div>

    <div class="flex-1 overflow-y-auto px-5 pb-4 space-y-2">
      <!-- Loading skeleton -->
      <div v-if="loading" class="space-y-2" aria-busy="true">
        <div v-for="i in 3" :key="i" class="skeleton h-14 rounded-xl bg-base-200" />
      </div>

      <!-- Error -->
      <div v-else-if="error" class="text-center py-8 space-y-2">
        <p class="text-xs text-error">{{ error }}</p>
        <button class="btn btn-ghost btn-xs" @click="emit('retry')">
          {{ t('skills.error.retry') }}
        </button>
      </div>

      <!-- Empty -->
      <div
        v-else-if="skills.length === 0"
        class="text-center py-12 px-4 rounded-xl border-2 border-dashed border-base-300/60"
        data-testid="installed-empty"
      >
        <MousePointerClick class="w-7 h-7 text-base-content/15 mx-auto mb-2" />
        <p class="text-sm text-base-content/40">{{ t('skills.assembly.emptyInstalled') }}</p>
        <p
          v-if="draggingName && agent"
          class="text-xs text-primary mt-1"
        >{{ t('skills.assembly.dropHint', { agent: agent.name }) }}</p>
      </div>

      <template v-else>
        <InstalledSkillCard
          v-for="sk in skills"
          :key="sk.name"
          :skill="sk"
          :pending="pendingNames.includes(sk.name)"
          :agent-name-by-id="agentNameById"
          @detach="emit('detach', $event)"
        />
        <p
          v-if="dragOver && draggingName && wouldDuplicate(draggingName)"
          class="text-xs text-warning text-center pt-1"
        >{{ t('skills.toast.duplicate', { agent: agent?.name ?? '', skill: draggingName }) }}</p>
      </template>
    </div>
  </div>
</template>

<style scoped>
@keyframes shake {
  0%, 100% { transform: translateX(0); }
  25% { transform: translateX(-4px); }
  75% { transform: translateX(4px); }
}
</style>
