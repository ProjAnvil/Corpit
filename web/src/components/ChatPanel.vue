<script setup lang="ts">
import { ref, nextTick, watch, computed, onMounted } from 'vue'
import { useRoomsStore } from '@/stores/rooms'
import { useCorpStore } from '@/stores/corp'
import MessageBubble from '@/components/MessageBubble.vue'
import StreamingBubble from '@/components/StreamingBubble.vue'
import ToolApprovalCard from '@/components/ToolApprovalCard.vue'
import EmojiPicker from '@/components/EmojiPicker.vue'
import MentionDropdown from '@/components/MentionDropdown.vue'
import { agentColor, senderIcon } from '@/utils/agentColor'
import { SendHorizontal, Smile, StopCircle } from 'lucide-vue-next'
import type { ApprovalDecision, ToolApproval } from '@/types'

const { roomId } = defineProps<{
  roomId: string
}>()

const roomsStore = useRoomsStore()
const corpStore = useCorpStore()
const input = ref('')
const messagesEnd = ref<HTMLElement | null>(null)
const sending = ref(false)
const showEmoji = ref(false)
const textareaRef = ref<HTMLTextAreaElement | null>(null)
const mentionRef = ref<InstanceType<typeof MentionDropdown> | null>(null)

// --- @ mention state ---
const mentionVisible = ref(false)
const mentionQuery = ref('')
const mentionStartPos = ref(-1) // caret position right after '@'

/** Agents in the current room (for group chats) */
const roomAgents = computed(() =>
  roomsStore.members
    .map((m) => corpStore.getAgent(m.agent_id))
    .filter((a): a is NonNullable<typeof a> => !!a),
)

/** Agents currently thinking, with resolved info */
const thinkingAgentList = computed(() =>
  [...roomsStore.thinkingAgents]
    .map((id) => ({ id, name: corpStore.agentName(id) }))
    .filter((a) => !!a.name),
)

/** Agents that decided to pass, with resolved info */
const passedAgentList = computed(() =>
  [...roomsStore.passedAgents.keys()]
    .map((id) => ({ id, name: corpStore.agentName(id) }))
    .filter((a) => !!a.name),
)

/** Show status indicators when agents are thinking or recently passed */
const showThinking = computed(() =>
  roomsStore.waitingForReply || thinkingAgentList.value.length > 0 || passedAgentList.value.length > 0,
)

/**
 * Streaming messages for the current room only (Bug fix).
 *
 * roomsStore.streamingMessages is a global Map keyed by message_id; without
 * filtering by roomId, failed entries (which persist until manual retry,
 * unlike streaming entries that stream.end removes) would render in every
 * room's chat panel. Filter here so only entries belonging to the current
 * room are shown. selectRoom also clears non-current entries on room switch;
 * this computed is the second layer of defense.
 */
const currentRoomStreamingMessages = computed(() =>
  [...roomsStore.streamingMessages.entries()].filter(
    ([, entry]) => entry.roomId === roomId,
  ),
)

/** True when any agent is actively thinking or streaming in this room */
const isAgentWorking = computed(() =>
  thinkingAgentList.value.length > 0 || roomsStore.streamingMessages.size > 0,
)

/** All approval cards to show: pending + recently resolved (for current room members) */
const approvalCards = computed(() => {
  const memberIds = new Set(roomsStore.members.map((m) => m.agent_id))
  const cards: { id: string; approval: ToolApproval; resolved: ApprovalDecision | null }[] = []

  // Pending approvals for agents in this room
  for (const [id, approval] of roomsStore.pendingApprovals) {
    if (memberIds.has(approval.agent_id)) {
      cards.push({ id, approval, resolved: null })
    }
  }

  // Recently resolved approvals for agents in this room
  for (const [id, { decision, approval }] of roomsStore.resolvedApprovals) {
    if (memberIds.has(approval.agent_id)) {
      cards.push({ id, approval, resolved: decision })
    }
  }

  return cards
})

const cancelling = ref(false)

async function handleCancel() {
  if (cancelling.value) return
  cancelling.value = true
  try {
    await roomsStore.cancelRoom(roomId)
  } finally {
    cancelling.value = false
  }
}

async function handleSend() {
  const text = input.value.trim()
  if (!text || sending.value) return
  sending.value = true
  input.value = ''
  try {
    await roomsStore.send(roomId, text)
    await nextTick()
    scrollToBottom()
  } catch {
    input.value = text
  } finally {
    sending.value = false
  }
}

function handleKeydown(e: KeyboardEvent) {
  // When mention dropdown is open, intercept navigation keys
  if (mentionVisible.value) {
    if (e.key === 'ArrowUp') {
      e.preventDefault()
      mentionRef.value?.moveUp()
      return
    }
    if (e.key === 'ArrowDown') {
      e.preventDefault()
      mentionRef.value?.moveDown()
      return
    }
    if (e.key === 'Enter' || e.key === 'Tab') {
      e.preventDefault()
      mentionRef.value?.confirm()
      return
    }
    if (e.key === 'Escape') {
      e.preventDefault()
      closeMention()
      return
    }
  }

  if (e.key === 'Enter' && !e.shiftKey) {
    e.preventDefault()
    handleSend()
  }
}

function handleInput() {
  const el = textareaRef.value
  if (!el) return
  const pos = el.selectionStart
  const text = el.value

  // Check if we are in an @-mention context
  // Walk backwards from cursor to find an unmatched '@'
  let i = pos - 1
  while (i >= 0 && text[i] !== '@' && text[i] !== ' ' && text[i] !== '\n') {
    i--
  }
  if (i >= 0 && text[i] === '@' && (i === 0 || /\s/.test(text[i - 1]))) {
    mentionStartPos.value = i + 1
    mentionQuery.value = text.slice(i + 1, pos)
    mentionVisible.value = roomsStore.isGroupChat
  } else {
    closeMention()
  }
}

function selectMention(agent: { id: string; name: string }) {
  const el = textareaRef.value
  if (!el) return
  const before = input.value.slice(0, mentionStartPos.value - 1) // before '@'
  const after = input.value.slice(el.selectionStart)
  input.value = `${before}@${agent.name} ${after}`
  closeMention()
  nextTick(() => {
    const newPos = before.length + 1 + agent.name.length + 1
    el.setSelectionRange(newPos, newPos)
    el.focus()
  })
}

function closeMention() {
  mentionVisible.value = false
  mentionQuery.value = ''
  mentionStartPos.value = -1
}

function scrollToBottom() {
  messagesEnd.value?.scrollIntoView({ behavior: 'smooth' })
}

function insertEmoji(emoji: string) {
  input.value += emoji
  showEmoji.value = false
  textareaRef.value?.focus()
}

// Scroll to bottom when component mounts (room opened with existing messages)
onMounted(() => {
  nextTick(() => scrollToBottom())
})

// Scroll to bottom when roomId prop changes (room switch without remount)
watch(
  () => roomId,
  () => {
    nextTick(() => scrollToBottom())
  },
)

// Scroll to bottom when new messages arrive
watch(
  () => roomsStore.messages.length,
  () => {
    if (document.visibilityState === 'visible') {
      nextTick(() => scrollToBottom())
    }
  },
)

// Scroll to bottom when streaming messages appear, disappear, or content grows
watch(
  () => {
    // Track both the Map size and the concatenation of all streaming content
    // so that v-for re-renders (from Map.set with new object) also trigger scroll.
    let contentFingerprint = ''
    for (const [, s] of roomsStore.streamingMessages) {
      contentFingerprint += s.content.length
    }
    return `${roomsStore.streamingMessages.size}:${contentFingerprint}`
  },
  () => {
    if (document.visibilityState === 'visible') {
      nextTick(() => scrollToBottom())
    }
  },
)

/**
 * handleStreamingRetry is the manual-retry click handler wired to
 * StreamingBubble's @retry emit (DSN_30 §5.5). P0 wires the UI only — the
 * actual POST /rooms/:id/agents/:agent_id/retry call is P1 work tracked in
 * DSN_30 §9 P1. Until P1 lands, the handler clears the failed entry so the
 * user can re-send normally; P1 will replace this with the API call that
 * re-triggers the agent for the original trigger message.
 */
function handleStreamingRetry(_agentId: string) {
  // P1 TODO: await retryAgent(roomId, agentId) and clear the failed entry on
  // success. For P0 the button is visible so users can see retry is possible,
  // but the click is a no-op until the backend endpoint lands.
  // Intentionally left empty for P0 (per DSN_30 §9 P0 scope).
}
</script>

<template>
  <div class="flex flex-col h-full">
    <!-- Messages area -->
    <div class="flex-1 overflow-y-auto px-6 py-4">
      <div class="flex flex-col gap-3">
        <MessageBubble
          v-for="msg in roomsStore.messages"
          :key="msg.id"
          :message="msg"
        />

        <!-- Streaming messages (filtered to current room — see currentRoomStreamingMessages) -->
        <StreamingBubble
          v-for="[msgId, stream] in currentRoomStreamingMessages"
          :key="'stream-' + msgId"
          :entry="stream"
          @retry="handleStreamingRetry"
        />

        <!-- Tool approval requests -->
        <ToolApprovalCard
          v-for="card in approvalCards"
          :key="'approval-' + card.id"
          :approval="card.approval"
          :resolved="card.resolved"
        />

        <!-- Thinking / Pass indicators -->
        <template v-if="showThinking">
          <!-- Agents currently thinking -->
          <div
            v-for="agent in thinkingAgentList"
            :key="'thinking-' + agent.id"
            class="flex gap-2 items-end"
          >
            <div class="avatar placeholder flex-shrink-0">
              <div class="w-8 rounded-full flex items-center justify-center" :class="agentColor(agent.id)">
                <component :is="senderIcon(agent.id, corpStore.getAgent)" class="w-4 h-4" />
              </div>
            </div>
            <div class="bg-base-200 rounded-2xl rounded-tl-md px-4 py-2.5">
              <div class="flex items-center gap-2">
                <span class="text-xs font-medium text-base-content/50">{{ agent.name }}</span>
                <span class="text-xs text-base-content/40">正在思考</span>
                <span class="loading loading-dots loading-xs text-base-content/40"></span>
              </div>
            </div>
          </div>
          <!-- Agents that passed (subtle inline indicator, not a message) -->
          <div
            v-for="agent in passedAgentList"
            :key="'passed-' + agent.id"
            class="flex justify-center py-0.5 agent-pass-enter"
          >
            <div class="flex items-center gap-1.5 text-[11px] text-base-content/25 px-2 py-0.5">
              <span>{{ agent.name }}</span>
              <span class="text-base-content/20">选择跳过</span>
              <svg class="w-3 h-3 text-base-content/20 pass-check-anim" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="3" stroke-linecap="round" stroke-linejoin="round">
                <polyline points="20 6 9 17 4 12" class="pass-check-path" />
              </svg>
            </div>
          </div>
          <!-- Fallback: no specific agent yet (waitingForReply) -->
          <div v-if="thinkingAgentList.length === 0 && passedAgentList.length === 0" class="flex gap-2 items-end">
            <div class="avatar placeholder flex-shrink-0">
              <div class="w-8 rounded-full bg-base-300 flex items-center justify-center">
                <span class="loading loading-spinner loading-xs text-base-content/40"></span>
              </div>
            </div>
            <div class="bg-base-200 rounded-2xl rounded-tl-md px-4 py-2.5">
              <div class="flex items-center gap-2">
                <span class="text-xs text-base-content/50">正在思考</span>
                <span class="loading loading-dots loading-xs text-base-content/40"></span>
              </div>
            </div>
          </div>
        </template>

        <div ref="messagesEnd"></div>
      </div>
    </div>

    <!-- Input area -->
    <div class="border-t border-base-300 bg-base-100 p-4">
      <div class="flex gap-3 items-end relative">
        <div class="relative">
          <button
            class="btn btn-ghost btn-sm btn-square"
            @click="showEmoji = !showEmoji"
            title="表情"
          >
            <Smile class="w-4 h-4" />
          </button>
          <div v-if="showEmoji" class="absolute bottom-10 left-0 z-50">
            <EmojiPicker @select="insertEmoji" />
          </div>
        </div>
        <div class="relative flex-1">
          <MentionDropdown
            ref="mentionRef"
            :agents="roomAgents"
            :query="mentionQuery"
            :visible="mentionVisible"
            @select="selectMention"
            @close="closeMention"
          />
          <textarea
            ref="textareaRef"
            v-model="input"
            class="textarea textarea-bordered w-full min-h-[42px] max-h-[140px] resize-none text-sm leading-relaxed bg-base-200 focus:bg-base-100"
            placeholder="输入消息... (Enter 发送, Shift+Enter 换行)"
            rows="1"
            @keydown="handleKeydown"
            @input="handleInput"
            @focus="showEmoji = false"
          ></textarea>
        </div>
        <button
          v-if="isAgentWorking"
          class="btn btn-error btn-sm btn-square"
          :disabled="cancelling"
          @click="handleCancel"
          title="停止回复"
        >
          <StopCircle class="w-4 h-4" />
        </button>
        <button
          v-else
          class="btn btn-primary btn-sm btn-square"
          :disabled="!input.trim() || sending"
          @click="handleSend"
        >
          <SendHorizontal class="w-4 h-4" />
        </button>
      </div>
    </div>
  </div>
</template>

<style scoped>
/* Pass check-mark draw animation */
.pass-check-path {
  stroke-dasharray: 24;
  stroke-dashoffset: 24;
  animation: draw-check 0.4s ease-out forwards;
}

@keyframes draw-check {
  to {
    stroke-dashoffset: 0;
  }
}

/* Fade-in for the pass row */
.agent-pass-enter {
  animation: fade-in 0.3s ease-out;
}

@keyframes fade-in {
  from {
    opacity: 0;
    transform: translateY(4px);
  }
  to {
    opacity: 1;
    transform: translateY(0);
  }
}
</style>
