<script setup lang="ts">
import { ref, computed, onBeforeUnmount } from 'vue'
import type { Message } from '@/types'
import { useCorpStore } from '@/stores/corp'
import { agentColor, senderIcon } from '@/utils/agentColor'
import { parseTaskMeta, parseDecisionMeta, parseArtifactMeta, taskActionLabel, decisionActionLabel } from '@/utils/messageHelpers'
import { calendarDayLabel } from '@/utils/time'
import {
  Settings, ChevronDown, ChevronRight, BrainCircuit,
  ClipboardList, Vote, Package, Copy, Check,
} from 'lucide-vue-next'
import MarkdownRender from 'markstream-vue'

/**
 * P2 需求3 — prevMessage 由 ChatPanel 逐条传入(列表中的上一条),用于:
 *  - 跨天判定:与 prev 不在同一天 → 顶部居中日期条;
 *  - 发送者分组:同 sender 且 5 分钟内 → 隐藏头像与名字行。
 */
const { message, prevMessage } = defineProps<{
  message: Message
  prevMessage?: Message
}>()

/** 同 sender 连续消息归为一组的最大时间间隔。 */
const GROUP_WINDOW_MS = 5 * 60_000

const corpStore = useCorpStore()

const senderName = corpStore.agentName(message.sender_id)
const isSystem = message.type === 'system'
const isUser = message.sender_id === 'user' || message.sender_id === 'human'
const isTask = message.type === 'task'
const isDecision = message.type === 'decision'
const isArtifact = message.type === 'artifact'
const isTyped = isTask || isDecision || isArtifact
const showThinking = ref(false)

/** P2 需求3 — 日期条标签(空串表示无效时间,不渲染日期条)。 */
const dateLabel = computed(() => calendarDayLabel(message.created_at))

/** P2 需求3 — 与 prev 跨天(或为首条)→ 显示日期分隔条;系统消息不显示。 */
const showDateDivider = computed(() => {
  if (isSystem || !dateLabel.value) return false
  if (!prevMessage) return true
  return dateLabel.value !== calendarDayLabel(prevMessage.created_at)
})

/**
 * P2 需求3 — 与 prev 同 sender、5 分钟内、且双方都是普通消息
 * (系统/typed 不分组)→ 隐藏头像与名字行。
 */
const groupedWithPrev = computed(() => {
  if (isSystem || isTyped || !prevMessage) return false
  if (prevMessage.type === 'system') return false
  if (prevMessage.sender_id !== message.sender_id) return false
  const dt = new Date(message.created_at).getTime() - new Date(prevMessage.created_at).getTime()
  if (isNaN(dt)) return false
  return Math.abs(dt) <= GROUP_WINDOW_MS
})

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

/** Copy the raw markdown source of the message, with an execCommand fallback */
const copied = ref(false)
let copyResetTimer: ReturnType<typeof setTimeout> | undefined

onBeforeUnmount(() => {
  if (copyResetTimer) clearTimeout(copyResetTimer)
})

function fallbackCopyText(text: string): boolean {
  const textarea = document.createElement('textarea')
  textarea.value = text
  textarea.setAttribute('readonly', '')
  textarea.style.position = 'fixed'
  textarea.style.top = '-9999px'
  textarea.style.opacity = '0'
  document.body.appendChild(textarea)
  textarea.focus()
  textarea.select()
  try {
    return document.execCommand('copy')
  } catch {
    return false
  } finally {
    document.body.removeChild(textarea)
  }
}

async function copyRawContent(): Promise<void> {
  const text = message.content
  let ok = false
  const clipboard = typeof navigator !== 'undefined' ? navigator.clipboard : undefined
  if (clipboard?.writeText) {
    try {
      await clipboard.writeText(text)
      ok = true
    } catch {
      ok = false
    }
  }
  if (!ok) {
    try {
      ok = fallbackCopyText(text)
    } catch {
      ok = false
    }
  }
  if (!ok) return
  copied.value = true
  if (copyResetTimer) clearTimeout(copyResetTimer)
  copyResetTimer = setTimeout(() => {
    copied.value = false
  }, 1500)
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

  <!-- User / agent message (with optional date separator, P2 需求3) -->
  <div v-else class="w-full">
    <!-- 日期分隔条:与 prev 跨天或首条时出现 -->
    <div v-if="showDateDivider" data-testid="date-divider" class="flex justify-center py-2">
      <span class="text-[11px] text-base-content/40 bg-base-200/70 rounded-full px-3 py-0.5 select-none">
        {{ dateLabel }}
      </span>
    </div>

    <!-- User message (right aligned) -->
    <div v-if="isUser" class="flex justify-end gap-2 group">
      <div class="flex flex-col items-end max-w-[70%]">
        <div v-if="!groupedWithPrev" class="flex items-center gap-2 mb-0.5">
          <span class="text-[10px] text-base-content/30">
            {{ formatTime(message.created_at) }}
          </span>
          <span class="text-xs font-medium text-base-content/50">{{ senderName }}</span>
        </div>
        <div class="bg-primary text-primary-content rounded-2xl rounded-tr-md px-4 py-2 text-sm whitespace-pre-wrap break-words">
          {{ message.content }}
        </div>
      </div>
      <!-- 分组时隐形占位,保持气泡右缘对齐(P2 需求3) -->
      <div v-if="groupedWithPrev" class="w-8 shrink-0 self-center" aria-hidden="true"></div>
      <div v-else class="avatar placeholder flex-shrink-0 self-center">
        <div class="w-8 rounded-full flex items-center justify-center" :class="agentColor(message.sender_id)">
          <component :is="senderIcon(message.sender_id, corpStore.getAgent)" class="w-4 h-4" />
        </div>
      </div>
    </div>

    <!-- Agent message (left aligned) -->
    <div v-else class="flex gap-2 group">
      <!-- 分组时隐形占位,保持气泡左缘对齐(P2 需求3) -->
      <div v-if="groupedWithPrev" class="w-8 shrink-0" aria-hidden="true"></div>
      <div v-else class="avatar placeholder flex-shrink-0 self-center">
        <div class="w-8 rounded-full flex items-center justify-center" :class="agentColor(message.sender_id)">
          <component :is="senderIcon(message.sender_id, corpStore.getAgent)" class="w-4 h-4" />
        </div>
      </div>
      <div class="flex flex-col max-w-[70%]">
        <div v-if="!groupedWithPrev" class="flex items-center gap-2 mb-0.5">
          <span class="text-xs font-medium text-base-content/50">{{ senderName }}</span>
          <span class="text-[10px] text-base-content/30">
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
        class="relative rounded-2xl rounded-tl-md px-4 py-2 text-sm break-words"
        :class="isTask ? 'bg-purple-500/5 border border-purple-500/20'
          : isDecision ? 'bg-blue-500/5 border border-blue-500/20'
          : isArtifact ? 'bg-green-500/5 border border-green-500/20'
          : 'bg-base-200'"
      >
        <MarkdownRender
          :content="message.content"
          :enable-mermaid="true"
        />
        <!-- Copy raw markdown (hover reveal, bubble top-right) -->
        <button
          class="btn btn-ghost btn-xs btn-circle absolute top-1 right-1 z-[1] opacity-0 group-hover:opacity-100 focus-visible:opacity-100 transition-opacity text-base-content/40 hover:text-base-content/80"
          :aria-label="copied ? '已复制' : '复制 Markdown 原文'"
          :title="copied ? '已复制' : '复制 Markdown 原文'"
          @click="copyRawContent"
        >
          <Check v-if="copied" class="w-3.5 h-3.5 text-success" />
          <Copy v-else class="w-3.5 h-3.5" />
        </button>
      </div>
    </div>
  </div>
  </div>
</template>
