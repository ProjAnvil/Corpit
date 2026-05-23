<script setup lang="ts">
import { computed, ref } from 'vue'
import { useCorpStore } from '@/stores/corp'
import { agentColor, senderIcon } from '@/utils/agentColor'
import MarkdownRender from 'markstream-vue'
import { BrainCircuit, ChevronDown, ChevronRight } from 'lucide-vue-next'

const { agentId, content, thinking } = defineProps<{
  agentId: string
  content: string
  thinking: string
}>()

const corpStore = useCorpStore()
const senderName = computed(() => corpStore.agentName(agentId))
const showThinking = ref(false)
</script>

<template>
  <div class="flex gap-2 group">
    <div class="avatar placeholder flex-shrink-0 self-center">
      <div class="w-8 rounded-full flex items-center justify-center" :class="agentColor(agentId)">
        <component :is="senderIcon(agentId, corpStore.getAgent)" class="w-4 h-4" />
      </div>
    </div>
    <div class="flex flex-col max-w-[70%]">
      <div class="flex items-center gap-2 mb-0.5">
        <span class="text-xs font-medium text-base-content/50">{{ senderName }}</span>
        <span class="inline-flex items-center gap-1 text-[10px] text-primary animate-pulse">
          <span class="loading loading-dots loading-xs"></span>
          生成中
        </span>
      </div>

      <!-- Thinking toggle -->
      <button
        v-if="thinking"
        class="flex items-center gap-1 text-[11px] text-base-content/30 hover:text-base-content/50 transition-colors mb-1 w-fit"
        @click="showThinking = !showThinking"
      >
        <BrainCircuit class="w-3 h-3" />
        <span>查看思考过程</span>
        <ChevronDown v-if="showThinking" class="w-3 h-3" />
        <ChevronRight v-else class="w-3 h-3" />
      </button>

      <!-- Thinking content -->
      <div
        v-if="thinking && showThinking"
        class="bg-base-300/50 border border-base-300 rounded-xl px-3 py-2 mb-1 text-xs text-base-content/40 whitespace-pre-wrap break-words italic"
      >
        {{ thinking }}
      </div>

      <!-- Streaming markdown bubble -->
      <div class="rounded-2xl rounded-tl-md px-4 py-2 text-sm bg-base-200">
        <MarkdownRender
          v-if="content"
          :content="content"
          :enable-mermaid="true"
          :max-live-nodes="0"
          :batch-rendering="true"
          :render-batch-size="16"
          :render-batch-delay="8"
        />
        <span v-else class="loading loading-dots loading-sm text-base-content/30"></span>
      </div>
    </div>
  </div>
</template>
