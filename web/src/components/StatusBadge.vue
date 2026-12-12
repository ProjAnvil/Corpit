<script setup lang="ts">
import { computed } from 'vue'
import { statusBadgeClass, statusBadgeLabel } from '@/utils/agentReadiness'

const props = withDefaults(defineProps<{
  status: string
  /** False when no model service is bound. Defaults to true for callers that
   *  render a bare runtime status without readiness data. */
  serviceBound?: boolean
}>(), { serviceBound: true })

const badge = computed(() => statusBadgeClass(props.status, props.serviceBound))
const label = computed(() => statusBadgeLabel(props.status, props.serviceBound))
const pulses = computed(() =>
  props.serviceBound && (props.status === 'thinking' || props.status === 'speaking'),
)
</script>

<template>
  <span class="badge badge-sm gap-1" :class="badge">
    <span
      class="w-1.5 h-1.5 rounded-full"
      :class="[
        status === 'booting' || !serviceBound ? 'bg-warning-content'
          : status === 'idle' ? 'bg-success-content'
          : status === 'thinking' ? 'bg-warning-content'
          : status === 'speaking' ? 'bg-info-content'
          : 'bg-base-content/30',
        pulses ? 'animate-pulse' : '',
      ]"
    ></span>
    {{ label }}
  </span>
</template>
