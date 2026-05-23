<script setup lang="ts">
defineProps<{
  status: string
}>()

function statusLabel(status: string): string {
  switch (status) {
    case 'idle': return '空闲'
    case 'thinking': return '思考中'
    case 'speaking': return '发言中'
    case 'offline': return '离线'
    default: return status
  }
}

function badgeClass(status: string): string {
  switch (status) {
    case 'idle': return 'badge-success'
    case 'thinking': return 'badge-warning'
    case 'speaking': return 'badge-info'
    case 'offline': return 'badge-ghost'
    default: return 'badge-ghost'
  }
}
</script>

<template>
  <span class="badge badge-sm gap-1" :class="badgeClass(status)">
    <span
      class="w-1.5 h-1.5 rounded-full"
      :class="{
        'bg-success-content': status === 'idle',
        'bg-warning-content animate-pulse': status === 'thinking',
        'bg-info-content animate-pulse': status === 'speaking',
        'bg-base-content/30': status === 'offline' || !['idle','thinking','speaking'].includes(status),
      }"
    ></span>
    {{ statusLabel(status) }}
  </span>
</template>
