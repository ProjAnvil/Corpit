<script setup lang="ts">
import { X } from 'lucide-vue-next'
import type { DecisionRecordDetail } from '@/types'
import ThinkingRadarChart from '@/components/thinking/ThinkingRadarChart.vue'

defineProps<{ record: DecisionRecordDetail | null; loading: boolean; agentName: (id: string) => string; roomName: (id: string) => string }>()
const emit = defineEmits<{ close: [] }>()
</script>

<template>
  <aside class="w-95 min-w-95 h-full border-l border-base-300 bg-base-100 flex flex-col">
    <header class="flex items-center gap-3 px-4 py-3 border-b border-base-300">
      <div class="flex-1 min-w-0">
        <h2 class="font-semibold">决策详情</h2>
        <p v-if="record" class="text-xs text-base-content/50 truncate">{{ agentName(record.agent_id) }} · {{ roomName(record.room_id) }}</p>
      </div>
      <button class="btn btn-ghost btn-sm btn-circle" @click="emit('close')">
        <X class="w-4 h-4" />
      </button>
    </header>

    <div v-if="loading" class="flex-1 flex items-center justify-center">
      <span class="loading loading-spinner text-primary"></span>
    </div>

    <div v-else-if="record" class="flex-1 overflow-y-auto p-4 space-y-4">
      <div class="flex items-center justify-between">
        <span class="badge badge-primary">{{ record.decision }}</span>
        <span class="text-xs text-base-content/45">{{ new Date(record.created_at).toLocaleString() }}</span>
      </div>

      <ThinkingRadarChart
        :graph="record.graph_score"
        :semantic="record.semantic_score"
        :topic="record.topic_score"
        :composite="record.composite_score"
      />

      <div class="grid grid-cols-2 gap-2 text-xs">
        <div class="rounded-md bg-base-200 p-3"><div class="text-base-content/40">graph</div><div class="font-semibold mt-1">{{ record.graph_score.toFixed(2) }}</div></div>
        <div class="rounded-md bg-base-200 p-3"><div class="text-base-content/40">semantic</div><div class="font-semibold mt-1">{{ record.semantic_score.toFixed(2) }}</div></div>
        <div class="rounded-md bg-base-200 p-3"><div class="text-base-content/40">topic</div><div class="font-semibold mt-1">{{ record.topic_score.toFixed(2) }}</div></div>
        <div class="rounded-md bg-base-200 p-3"><div class="text-base-content/40">composite</div><div class="font-semibold mt-1">{{ record.composite_score.toFixed(2) }}</div></div>
      </div>

      <section v-if="record.thinking_text" class="rounded-md bg-base-200 p-3">
        <h3 class="text-xs font-semibold text-base-content/50 mb-2">模型思考</h3>
        <p class="text-sm whitespace-pre-wrap">{{ record.thinking_text }}</p>
      </section>

      <section class="rounded-md bg-base-200 p-3">
        <h3 class="text-xs font-semibold text-base-content/50 mb-2">推理</h3>
        <p class="text-sm whitespace-pre-wrap">{{ record.reasoning || '无推理文本' }}</p>
      </section>

      <section class="rounded-md bg-base-200 p-3">
        <h3 class="text-xs font-semibold text-base-content/50 mb-2">行动</h3>
        <div class="text-sm">{{ record.monologue_action || '-' }} → {{ record.final_action || '-' }}</div>
      </section>

      <section v-if="record.trigger_message" class="rounded-md bg-base-200 p-3">
        <h3 class="text-xs font-semibold text-base-content/50 mb-2">触发消息</h3>
        <p class="text-sm whitespace-pre-wrap">{{ record.trigger_message.content }}</p>
      </section>
    </div>

    <div v-else class="flex-1 flex items-center justify-center text-sm text-base-content/40">
      选择一条记录查看详情
    </div>
  </aside>
</template>