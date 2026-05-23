<script setup lang="ts">
import { ref, computed } from 'vue'
import type { Message } from '@/types'
import { useCorpStore } from '@/stores/corp'
import { agentColor, senderIcon } from '@/utils/agentColor'
import { parseTaskMeta, parseDecisionMeta, parseArtifactMeta, taskActionLabel, decisionActionLabel } from '@/utils/messageHelpers'
import {
  Settings, ChevronDown, ChevronRight, BrainCircuit,
  ClipboardList, Vote, Package,
} from 'lucide-vue-next'
import MarkdownRender from 'markstream-vue'

const { message } = defineProps<{
  message: Message
}>()

const corpStore = useCorpStore()

const senderName = corpStore.agentName(message.sender_id)
const isSystem = message.type === 'system'
const isUser = message.sender_id === 'user' || message.sender_id === 'human'
const isTask = message.type === 'task'
const isDecision = message.type === 'decision'
const isArtifact = message.type === 'artifact'
const isTyped = isTask || isDecision || isArtifact
const showThinking = ref(false)

/** Parse metadata for thinking content */
const thinkingContent = computed(() => {
  if (!message.metadata) return null
  try {
    const meta = JSON.parse(message.metadata)
    return meta.thinking || meta.reasoning || null
  } catch {
    return null
  }
})

const taskMeta = computed(() => parseTaskMeta(message))
const decisionMeta = computed(() => parseDecisionMeta(message))
const artifactMeta = computed(() => parseArtifactMeta(message))

function formatTime(dateStr: string): string {
  if (!dateStr) return ''
  const d = new Date(dateStr)
  return d.toLocaleTimeString('zh-CN', { hour: '2-digit', minute: '2-digit' })
}


</script>

<template>
  <!-- System message -->
  <div v-if="isSystem" class="flex justify-center py-2">
    <div class="flex items-center gap-1.5 text-xs text-base-content/30 bg-base-200 rounded-full px-3 py-1">
      <Settings class="w-3 h-3" />
      <span>{{ message.content }}</span>
    </div>
  </div>

  <!-- User message (right aligned) -->
  <div v-else-if="isUser" class="flex justify-end gap-2 group">
    <div class="flex flex-col items-end max-w-[70%]">
      <div class="flex items-center gap-2 mb-0.5">
        <span class="text-[10px] text-base-content/30 opacity-0 group-hover:opacity-100 transition-opacity">
          {{ formatTime(message.created_at) }}
        </span>
        <span class="text-xs font-medium text-base-content/50">{{ senderName }}</span>
      </div>
      <div class="bg-primary text-primary-content rounded-2xl rounded-tr-md px-4 py-2 text-sm whitespace-pre-wrap break-words">
        {{ message.content }}
      </div>
    </div>
    <div class="avatar placeholder flex-shrink-0 self-center">
      <div class="w-8 rounded-full flex items-center justify-center" :class="agentColor(message.sender_id)">
        <component :is="senderIcon(message.sender_id, corpStore.getAgent)" class="w-4 h-4" />
      </div>
    </div>
  </div>

  <!-- Agent message (left aligned) -->
  <div v-else class="flex gap-2 group">
    <div class="avatar placeholder flex-shrink-0 self-center">
      <div class="w-8 rounded-full flex items-center justify-center" :class="agentColor(message.sender_id)">
        <component :is="senderIcon(message.sender_id, corpStore.getAgent)" class="w-4 h-4" />
      </div>
    </div>
    <div class="flex flex-col max-w-[70%]">
      <div class="flex items-center gap-2 mb-0.5">
        <span class="text-xs font-medium text-base-content/50">{{ senderName }}</span>
        <span class="text-[10px] text-base-content/30 opacity-0 group-hover:opacity-100 transition-opacity">
          {{ formatTime(message.created_at) }}
        </span>
      </div>

      <!-- Thinking toggle (if has thinking content) -->
      <button
        v-if="thinkingContent"
        class="flex items-center gap-1 text-[11px] text-base-content/30 hover:text-base-content/50 transition-colors mb-1 w-fit"
        @click="showThinking = !showThinking"
      >
        <BrainCircuit class="w-3 h-3" />
        <span>查看思考过程</span>
        <ChevronDown v-if="showThinking" class="w-3 h-3" />
        <ChevronRight v-else class="w-3 h-3" />
      </button>

      <!-- Thinking content (expanded) -->
      <div
        v-if="thinkingContent && showThinking"
        class="bg-base-300/50 border border-base-300 rounded-xl px-3 py-2 mb-1 text-xs text-base-content/40 whitespace-pre-wrap break-words italic"
      >
        {{ thinkingContent }}
      </div>

      <!-- Typed message badge -->
      <div v-if="isTyped" class="mb-1">
        <span v-if="isTask" class="inline-flex items-center gap-1 text-[10px] font-semibold px-2 py-0.5 rounded-full bg-purple-500/15 text-purple-500">
          <ClipboardList class="w-3 h-3" />
          {{ taskMeta ? taskActionLabel(taskMeta.action) : '任务' }}
        </span>
        <span v-else-if="isDecision" class="inline-flex items-center gap-1 text-[10px] font-semibold px-2 py-0.5 rounded-full bg-blue-500/15 text-blue-500">
          <Vote class="w-3 h-3" />
          {{ decisionMeta ? decisionActionLabel(decisionMeta.action) : '决策' }}
        </span>
        <span v-else-if="isArtifact" class="inline-flex items-center gap-1 text-[10px] font-semibold px-2 py-0.5 rounded-full bg-green-500/15 text-green-500">
          <Package class="w-3 h-3" />
          {{ artifactMeta ? artifactMeta.name : '产物' }}
        </span>
      </div>

      <!-- Message bubble -->
      <div
        class="rounded-2xl rounded-tl-md px-4 py-2 text-sm break-words"
        :class="isTask ? 'bg-purple-500/5 border border-purple-500/20'
          : isDecision ? 'bg-blue-500/5 border border-blue-500/20'
          : isArtifact ? 'bg-green-500/5 border border-green-500/20'
          : 'bg-base-200'"
      >
        <MarkdownRender
          :content="message.content"
          :enable-mermaid="true"
        />
      </div>
    </div>
  </div>
</template>
