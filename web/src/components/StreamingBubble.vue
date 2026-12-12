<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useCorpStore } from '@/stores/corp'
import { agentColor, senderIcon } from '@/utils/agentColor'
import MarkdownRender from 'markstream-vue'
import type { StreamingEntry } from '@/types'
import { BrainCircuit, ChevronDown, ChevronRight, RefreshCw, AlertCircle, StopCircle } from 'lucide-vue-next'

/**
 * StreamingBubble renders an in-flight agent message with a 4-state lifecycle
 * (DSN_30 §5.4):
 *
 *   - streaming: normal token-by-token generation
 *   - retrying:  provider is auto-retrying; show spinner + "Retrying N/M"
 *   - failed:    retries exhausted (or non-retryable); show error banner +
 *                manual retry button (when retryable)
 *   - cancelled: (rare) silent cleanup; backend sends stream.end which deletes
 *                the entry before this state needs distinct rendering
 *
 * The component is a pure render of the `entry` prop; all state transitions
 * live in the rooms store. The manual retry button emits a `retry` event
 * carrying the agentId — P0 wires the UI only; the ChatPanel handler is a
 * stub until P1 lands the POST /retry endpoint.
 */
const { entry } = defineProps<{ entry: StreamingEntry }>()

/**
 * Emitted when the user clicks the manual retry button. Carries the agentId
 * the parent (ChatPanel) needs to call the (P1) retry API. P0 wires the UI
 * only — the parent's handler is a no-op until P1.
 */
const emit = defineEmits<{ retry: [agentId: string]; cancel: [agentId: string] }>()

const { t } = useI18n()
const corpStore = useCorpStore()
const senderName = computed(() => corpStore.agentName(entry.agentId))
const showThinking = ref(false)
const retrying = ref(false)

/** Localized error label derived from the entry's category. */
const errorMessageLabel = computed(() => {
  if (!entry.category) return t('common.error')
  return t(`chat.error.${entry.category}`)
})

/** True when the manual retry button should be disabled (e.g. max_turns). */
const retryDisabled = computed(() => !entry.retryable)

/** Cancel only this agent's in-flight generation. */
function onCancel() {
  emit('cancel', entry.agentId)
}

/** True while the agent is thinking or replying, i.e. a turn can be stopped. */
const isGenerating = computed(() => entry.status === 'streaming' || entry.status === 'retrying')

function onRetry() {
  if (retrying.value || retryDisabled.value) return
  retrying.value = true
  try {
    emit('retry', entry.agentId)
  } finally {
    // Reset on next tick so the click handler can re-fire if the parent
    // surfaces a new failure. P1's actual API call will own the loading
    // state more precisely; for P0 we just debounce double-clicks.
    setTimeout(() => {
      retrying.value = false
    }, 500)
  }
}
</script>

<template>
  <div class="flex gap-2 group">
    <div class="avatar placeholder flex-shrink-0 self-center">
      <div class="w-8 rounded-full flex items-center justify-center" :class="agentColor(entry.agentId)">
        <component :is="senderIcon(entry.agentId, corpStore.getAgent)" class="w-4 h-4" />
      </div>
    </div>
    <div class="flex flex-col max-w-[70%]">
      <div class="flex items-center gap-2 mb-0.5">
        <span class="text-xs font-medium text-base-content/50">{{ senderName }}</span>
        <!-- Status indicator: streaming -->
        <span
          v-if="entry.status === 'streaming'"
          class="inline-flex items-center gap-1 text-[10px] text-primary animate-pulse"
        >
          <span class="loading loading-dots loading-xs"></span>
          {{ t('chat.generating') }}
        </span>
        <!-- Status indicator: retrying -->
        <span
          v-else-if="entry.status === 'retrying'"
          class="inline-flex items-center gap-1 text-[10px] text-warning"
        >
          <span class="loading loading-spinner loading-xs"></span>
          {{ t('chat.retrying', { n: entry.attempt ?? 0, m: entry.maxAttempts ?? 0 }) }}
        </span>
        <!-- Status indicator: failed -->
        <span
          v-else-if="entry.status === 'failed'"
          class="inline-flex items-center gap-1 text-[10px] text-error"
        >
          <AlertCircle class="w-3 h-3" />
          {{ errorMessageLabel }}
        </span>
      </div>

      <!-- Thinking toggle (only useful in streaming / retrying — once failed
           the thinking content is irrelevant to the failure). -->
      <button
        v-if="entry.thinking && entry.status !== 'failed'"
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
        v-if="entry.thinking && showThinking && entry.status !== 'failed'"
        class="bg-base-300/50 border border-base-300 rounded-xl px-3 py-2 mb-1 text-xs text-base-content/40 whitespace-pre-wrap break-words italic"
      >
        {{ entry.thinking }}
      </div>

      <!-- Collapsed partial content for retrying / failed states.
           DSN_30 §5.4 + G5: when the bubble already accumulated some text
           before a retry or final failure, surface it under a <details> so
           the user can still see what was generated. The streaming state
           renders content live above, so this only kicks in for non-streaming
           states with non-empty content. -->
      <details
        v-if="entry.content && entry.status !== 'streaming'"
        class="mb-1"
      >
        <summary class="text-[11px] text-base-content/40 cursor-pointer hover:text-base-content/60">
          {{ t('chat.viewPartialContent') }}
        </summary>
        <div
          class="bg-base-300/30 rounded-xl px-3 py-2 mt-1 text-xs text-base-content/40 whitespace-pre-wrap break-words italic opacity-60"
        >
          <MarkdownRender
            :content="entry.content"
            :enable-mermaid="true"
            :max-live-nodes="0"
            :batch-rendering="true"
            :render-batch-size="16"
            :render-batch-delay="8"
          />
        </div>
      </details>

      <!-- Streaming / retrying live bubble -->
      <div
        v-if="entry.status === 'streaming' || entry.status === 'retrying'"
        class="rounded-2xl rounded-tl-md px-4 py-2 text-sm bg-base-200"
      >
        <MarkdownRender
          v-if="entry.content"
          :content="entry.content"
          :enable-mermaid="true"
          :max-live-nodes="0"
          :batch-rendering="true"
          :render-batch-size="16"
          :render-batch-delay="8"
        />
        <span
          v-else-if="entry.status === 'streaming'"
          class="loading loading-dots loading-sm text-base-content/30"
        ></span>
        <div v-else class="text-xs text-base-content/50 py-1">
          {{ t('chat.retryingHint') }}
        </div>
      </div>

      <!-- Failure banner with manual retry button -->
      <div
        v-if="entry.status === 'failed'"
        class="rounded-2xl rounded-tl-md px-4 py-3 text-sm bg-error/5 border border-error/20"
      >
        <div class="text-error text-xs mb-2">{{ errorMessageLabel }}</div>
        <button
          class="btn btn-error btn-xs"
          :disabled="retryDisabled || retrying"
          @click="onRetry"
        >
          <RefreshCw class="w-3 h-3" />
          {{ t('chat.retryButton') }}
        </button>
      </div>
    </div>

    <!-- Per-agent cancel sits to the right of the reply bubble -->
    <button
      v-if="isGenerating"
      data-testid="cancel-agent-stream"
      class="btn btn-ghost btn-xs btn-square self-center text-base-content/40 hover:text-error"
      :title="t('chat.cancelAgentTitle')"
      :aria-label="t('chat.cancelAgentLabel')"
      @click="onCancel"
    >
      <StopCircle class="w-3.5 h-3.5" />
    </button>
  </div>
</template>
