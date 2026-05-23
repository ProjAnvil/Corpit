<script setup lang="ts">
import type { Room } from '@/types'
import { UsersRound, Clock } from 'lucide-vue-next'

defineProps<{
  room: Room
}>()

function phaseLabel(phase: string): string {
  switch (phase) {
    case 'planning': return '规划'
    case 'discussion': return '讨论'
    case 'execution': return '执行'
    case 'review': return '审查'
    case 'done': return '完成'
    default: return phase
  }
}

function timeAgo(dateStr: string): string {
  if (!dateStr) return ''
  const diff = Date.now() - new Date(dateStr).getTime()
  const mins = Math.floor(diff / 60000)
  if (mins < 1) return '刚刚'
  if (mins < 60) return `${mins}分钟前`
  const hours = Math.floor(mins / 60)
  if (hours < 24) return `${hours}小时前`
  return `${Math.floor(hours / 24)}天前`
}
</script>

<template>
  <div class="card card-border bg-base-200 hover:border-primary transition-colors cursor-pointer">
    <div class="card-body p-4 gap-2">
      <div class="flex items-center gap-2">
        <UsersRound class="w-4 h-4 text-primary flex-shrink-0" />
        <span class="font-semibold text-sm flex-1 truncate">{{ room.name }}</span>
        <span v-if="room.phase" class="badge badge-primary badge-sm badge-outline">
          {{ phaseLabel(room.phase) }}
        </span>
      </div>
      <p v-if="room.purpose" class="text-xs text-base-content/50 truncate">{{ room.purpose }}</p>
      <div class="flex items-center gap-1 text-xs text-base-content/40">
        <Clock class="w-3 h-3" />
        <span>{{ timeAgo(room.created_at) }}</span>
      </div>
    </div>
  </div>
</template>
