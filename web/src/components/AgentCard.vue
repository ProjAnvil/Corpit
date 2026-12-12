<script setup lang="ts">
import type { Agent } from '@/types'
import StatusBadge from '@/components/StatusBadge.vue'
import { agentColor, roleIcon } from '@/utils/agentColor'
import { isServiceBound } from '@/utils/agentReadiness'

defineProps<{
  agent: Agent
}>()
</script>

<template>
  <div class="card card-border bg-base-200 hover:border-primary transition-colors cursor-pointer">
    <div class="card-body p-3 flex-row items-center gap-3">
      <div class="avatar placeholder">
        <div class="w-10 rounded-lg flex items-center justify-center" :class="agentColor(agent.id)">
          <component :is="roleIcon(agent.role)" class="w-5 h-5" />
        </div>
      </div>
      <div class="flex-1 min-w-0">
        <div class="font-semibold text-sm">{{ agent.name }}</div>
        <div class="text-xs text-base-content/50 mt-0.5">{{ agent.role }}</div>
      </div>
      <StatusBadge :status="agent.status" :service-bound="isServiceBound(agent)" />
    </div>
  </div>
</template>
