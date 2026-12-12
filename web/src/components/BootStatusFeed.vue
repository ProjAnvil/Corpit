<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { ChevronDown, ChevronUp } from 'lucide-vue-next'
import { useBootStore } from '@/stores/boot'

const { t } = useI18n()
const bootStore = useBootStore()
const expanded = ref(true)

const visible = computed(
  () => bootStore.loaded && (bootStore.running || bootStore.events.length > 0),
)

const headline = computed(() => {
  if (bootStore.running) return t('boot.running')
  if (bootStore.hasFailures) return t('boot.failures', { n: bootStore.failed })
  return t('boot.done')
})

const headlineClass = computed(() => {
  if (bootStore.running) return 'text-warning'
  if (bootStore.hasFailures) return 'text-error'
  return 'text-success'
})

function phaseLabel(phase: string): string {
  switch (phase) {
    case 'booting': return t('boot.booting')
    case 'ready': return t('boot.ready')
    case 'failed': return t('boot.failed')
    case 'complete': return t('boot.complete')
    default: return phase
  }
}

function phaseClass(phase: string): string {
  switch (phase) {
    case 'booting': return 'text-warning'
    case 'ready': return 'text-success'
    case 'failed': return 'text-error'
    case 'complete': return 'text-info'
    default: return 'text-base-content/60'
  }
}

function clock(ts: string): string {
  const d = new Date(ts)
  return Number.isNaN(d.getTime()) ? '' : d.toLocaleTimeString()
}

function eventName(ev: { agent_name: string; phase: string }): string {
  return ev.agent_name || phaseLabel(ev.phase)
}
</script>

<template>
  <div
    v-if="visible"
    data-testid="boot-feed"
    class="absolute bottom-20 right-4 z-[60] w-80 rounded-xl border border-base-300 bg-base-100/95 shadow-xl backdrop-blur"
  >
    <div class="flex items-center gap-2 px-3 py-2">
      <span
        class="w-2 h-2 rounded-full shrink-0"
        :class="[
          bootStore.running ? 'bg-warning animate-pulse'
            : bootStore.hasFailures ? 'bg-error' : 'bg-success',
        ]"
      ></span>
      <span class="text-xs font-semibold shrink-0">{{ t('boot.title') }}</span>
      <span class="text-xs truncate" :class="headlineClass">{{ headline }}</span>
      <span data-testid="boot-progress" class="text-xs text-base-content/60 ml-auto shrink-0">
        {{ bootStore.progress }}
      </span>
      <button
        data-testid="boot-toggle"
        class="btn btn-ghost btn-xs btn-square shrink-0"
        :aria-label="expanded ? t('boot.hide') : t('boot.show')"
        :title="expanded ? t('boot.hide') : t('boot.show')"
        @click="expanded = !expanded"
      >
        <ChevronUp v-if="expanded" class="w-3.5 h-3.5" />
        <ChevronDown v-else class="w-3.5 h-3.5" />
      </button>
    </div>

    <div v-if="expanded" class="border-t border-base-300 max-h-48 overflow-y-auto px-3 py-2">
      <div v-if="bootStore.feed.length === 0" class="text-xs text-base-content/50">
        {{ t('boot.noEvents') }}
      </div>
      <div
        v-for="(ev, i) in bootStore.feed"
        :key="`${ev.timestamp}-${ev.agent_id}-${ev.phase}-${i}`"
        data-testid="boot-event"
        class="flex flex-wrap items-start gap-x-2 py-1 text-xs"
      >
        <span class="text-base-content/40 tabular-nums shrink-0">{{ clock(ev.timestamp) }}</span>
        <span class="truncate flex-1">{{ eventName(ev) }}</span>
        <span class="shrink-0 font-medium" :class="phaseClass(ev.phase)">
          {{ phaseLabel(ev.phase) }}
        </span>
        <span v-if="ev.error" class="w-full text-error/80 break-words pl-12">{{ ev.error }}</span>
      </div>
    </div>
  </div>
</template>
