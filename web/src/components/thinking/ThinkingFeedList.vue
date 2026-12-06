<script setup lang="ts">
import type { DecisionRecord } from '@/types'
import ThinkingFeedCard from '@/components/thinking/ThinkingFeedCard.vue'
import ThinkingLiveIndicator from '@/components/thinking/ThinkingLiveIndicator.vue'

defineProps<{
  records: DecisionRecord[]
  selectedId?: string
  loading: boolean
  hasMore: boolean
  liveItems: Array<{ key: string; agent_name: string; room_name: string; trigger_content: string; started_at: string; thinking_text?: string }>
  agentName: (id: string) => string
  roomName: (id: string) => string
}>()

const emit = defineEmits<{ select: [id: string]; more: [] }>()
</script>

<template>
  <section class="flex-1 min-w-0 h-full overflow-y-auto bg-base-100 p-4">
    <div class="max-w-3xl mx-auto space-y-3">
      <ThinkingLiveIndicator
        v-for="item in liveItems"
        :key="item.key"
        :agent-name="item.agent_name"
        :room-name="item.room_name"
        :trigger-content="item.trigger_content"
        :started-at="item.started_at"
        :thinking-text="item.thinking_text"
      />

      <ThinkingFeedCard
        v-for="record in records"
        :key="record.id"
        :record="record"
        :selected="record.id === selectedId"
        :agent-name="agentName(record.agent_id)"
        :room-name="roomName(record.room_id)"
        @click="emit('select', record.id)"
      />

      <div v-if="loading" class="flex justify-center py-8">
        <span class="loading loading-spinner text-primary"></span>
      </div>

      <div v-else-if="records.length === 0 && liveItems.length === 0" class="text-center text-base-content/40 py-16">
        暂无决策记录
      </div>

      <div v-if="hasMore" class="flex justify-center py-4">
        <button class="btn btn-sm btn-outline" :disabled="loading" @click="emit('more')">加载更多</button>
      </div>
    </div>
  </section>
</template>