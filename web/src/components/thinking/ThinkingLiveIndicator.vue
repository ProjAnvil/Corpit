<script setup lang="ts">
defineProps<{
  agentName: string
  roomName: string
  triggerContent?: string
  startedAt: string
  /** Live reasoning preview accumulated from thinking stream deltas. */
  thinkingText?: string
}>()
</script>

<template>
  <div class="rounded-lg border border-warning/30 bg-warning/10 px-4 py-3">
    <div class="flex items-center gap-3">
      <span class="relative flex h-3 w-3">
        <span class="animate-ping absolute inline-flex h-full w-full rounded-full bg-warning opacity-75"></span>
        <span class="relative inline-flex rounded-full h-3 w-3 bg-warning"></span>
      </span>
      <div class="min-w-0 flex-1">
        <div class="text-sm font-semibold">{{ agentName }} 正在思考</div>
        <div class="text-xs text-base-content/50 truncate">{{ roomName }} · {{ new Date(startedAt).toLocaleTimeString() }}</div>
      </div>
    </div>
    <p v-if="triggerContent" class="mt-2 text-xs text-base-content/60 line-clamp-2">{{ triggerContent }}</p>
    <p v-if="thinkingText" class="mt-1.5 text-xs text-base-content/45 line-clamp-4 font-mono whitespace-pre-wrap">{{ thinkingText }}</p>
  </div>
</template>