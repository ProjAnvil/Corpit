<script setup lang="ts">
import { ref, reactive, nextTick, watch, computed, onMounted, onBeforeUnmount } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoomsStore } from '@/stores/rooms'
import { useCorpStore } from '@/stores/corp'
import { useToastStore } from '@/stores/toast'
import MessageBubble from '@/components/MessageBubble.vue'
import StreamingBubble from '@/components/StreamingBubble.vue'
import ToolApprovalCard from '@/components/ToolApprovalCard.vue'
import EmojiPicker from '@/components/EmojiPicker.vue'
import MentionDropdown from '@/components/MentionDropdown.vue'
import { useChatScroll } from '@/composables/useChatScroll'
import { agentColor, senderIcon } from '@/utils/agentColor'
import { parseContextCommand, type ChatContextCommand } from '@/utils/chatCommands'
import { SendHorizontal, Smile, StopCircle, ArrowDown, ChevronUp, ShieldAlert } from 'lucide-vue-next'
import type { ApprovalDecision, ToolApproval } from '@/types'

const { t } = useI18n()

/**
 * P2 req 2 — Jump target from search results. Passed in when ChatView handles a
 * search-result click; the increasing seq lets repeated clicks of the same
 * message re-trigger (the watch compares id + seq).
 */
interface JumpTarget {
  id: string
  seq: number
}

const { roomId, jumpTarget } = defineProps<{
  roomId: string
  jumpTarget?: JumpTarget | null
}>()

const roomsStore = useRoomsStore()
const corpStore = useCorpStore()
const toastStore = useToastStore()
const input = ref('')

// --- per-room draft isolation (req 6) ---
// In-session drafts live in this Map; localStorage (`corpit:draft:{roomId}`)
// makes them survive reloads. Writes to localStorage happen on room switch,
// unmount and after a send (not per keystroke).
const DRAFT_KEY_PREFIX = 'corpit:draft:'
const drafts = reactive(new Map<string, string>())

function loadDraft(id: string): string {
  const cached = drafts.get(id)
  if (cached !== undefined) return cached
  try {
    return localStorage.getItem(DRAFT_KEY_PREFIX + id) ?? ''
  } catch {
    return ''
  }
}

function persistDraft(id: string) {
  const text = drafts.get(id) ?? ''
  try {
    if (text) localStorage.setItem(DRAFT_KEY_PREFIX + id, text)
    else localStorage.removeItem(DRAFT_KEY_PREFIX + id)
  } catch {
    // storage unavailable (private mode) — in-memory draft still works
  }
}

// Keep the in-memory draft of the current room fresh on every edit, and keep
// the textarea height fitted to its content (P2 req 4, auto-resize height).
watch(input, (text) => {
  drafts.set(roomId, text)
  autoResizeTextarea()
})

/** P2 req 4 — Textarea auto-resize: reset height to auto, then expand to scrollHeight, capped at 140px. */
const TEXTAREA_MAX_HEIGHT = 140

function autoResizeTextarea() {
  // field-sizing: content (in the class list) sizes modern browsers
  // declaratively — min-h/max-h bound the growth. The scrollHeight path
  // below is only the fallback for browsers without field-sizing support
  // (modern-web-guidance form-fields-automatically-fit-contents).
  if (typeof CSS !== 'undefined' && CSS.supports('field-sizing', 'content')) return
  const el = textareaRef.value
  if (!el) return
  el.style.height = 'auto'
  el.style.height = `${Math.min(el.scrollHeight, TEXTAREA_MAX_HEIGHT)}px`
}

// Restore this room's draft from the last session on mount.
input.value = loadDraft(roomId)

const messagesEnd = ref<HTMLElement | null>(null)
const messagesContainer = ref<HTMLElement | null>(null)
const sending = ref(false)
const showEmoji = ref(false)
const textareaRef = ref<HTMLTextAreaElement | null>(null)
const mentionRef = ref<InstanceType<typeof MentionDropdown> | null>(null)

// --- @ mention state ---
const mentionVisible = ref(false)
const mentionQuery = ref('')
const mentionStartPos = ref(-1) // caret position right after '@'
/** True between compositionstart and compositionend (IME input in progress). */
const isComposingInput = ref(false)

/** Agents in the current room (for group chats) */
const roomAgents = computed(() =>
  roomsStore.members
    .map((m) => corpStore.getAgent(m.agent_id))
    .filter((a): a is NonNullable<typeof a> => !!a),
)

/** Agents currently thinking, with resolved info */
const thinkingAgentList = computed(() =>
  [...roomsStore.thinkingInRoom(roomId)]
    .map((id) => ({ id, name: corpStore.agentName(id) }))
    .filter((a) => !!a.name),
)

/** Agents that decided to pass, with resolved info + decision-engine meta */
const passedAgentList = computed(() =>
  [...roomsStore.passedInRoom(roomId).keys()]
    .map((id) => ({ id, name: corpStore.agentName(id), meta: roomsStore.passMetaInRoom(roomId).get(id) }))
    .filter((a) => !!a.name),
)

/** Show status indicators when agents are thinking or recently passed */
const showThinking = computed(() =>
  roomsStore.waitingIn(roomId) || thinkingAgentList.value.length > 0 || passedAgentList.value.length > 0,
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
  thinkingAgentList.value.length > 0 || currentRoomStreamingMessages.value.length > 0,
)

/** Approval ownership for resolved feedback: room_id wins, member list is the fallback. */
const belongsToRoom = (approval: ToolApproval): boolean => {
  if (approval.room_id) return approval.room_id === roomId
  return roomsStore.members.some((m) => m.agent_id === approval.agent_id)
}

/**
 * Pending approvals are pinned above the composer, never inside the scrolling
 * message list. A request raised from a DM can pivot into a new group room, so
 * its room_id differs from the room the human is watching. Room-filtering here
 * made the ask card — and its allow/deny buttons — unreachable in that case.
 * Show every pending request globally and label the originating room instead.
 */
const pendingApprovalCards = computed(() =>
  [...roomsStore.pendingApprovals.entries()]
    .map(([id, approval]) => ({ id, approval }))
    .sort((a, b) => (b.approval.created_at ?? '').localeCompare(a.approval.created_at ?? '')),
)

/** Recently resolved approvals stay in the message stream as brief feedback. */
const approvalCards = computed(() => {
  const cards: { id: string; approval: ToolApproval; resolved: ApprovalDecision }[] = []
  for (const [id, { decision, approval }] of roomsStore.resolvedApprovals) {
    if (belongsToRoom(approval)) cards.push({ id, approval, resolved: decision })
  }
  return cards
})

function approvalRoomName(id?: string): string {
  if (!id) return ''
  return roomsStore.rooms.find((r) => r.id === id)?.name || id.slice(0, 8)
}

/** Optimistic removal: do not wait for the resolved SSE event to hide a decided card. */
function handleApprovalResolved(id: string, decision: ApprovalDecision) {
  const approval = roomsStore.pendingApprovals.get(id)
  roomsStore.pendingApprovals.delete(id)
  if (approval) {
    roomsStore.resolvedApprovals.set(id, { decision, agentId: approval.agent_id, approval })
  }
}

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

/** Cancel a single agent's thinking / reply while the others keep running. */
async function handleCancelAgent(agentId: string) {
  try {
    await roomsStore.cancelAgent(roomId, agentId)
  } catch (error) {
    console.error('[ChatPanel] per-agent cancel failed', error)
  }
}

const contextBusy = ref(false)

/** Run a context command for every agent in the room. */
async function runContextCommand(action: ChatContextCommand) {
  if (contextBusy.value) return
  contextBusy.value = true
  try {
    const res = await roomsStore.applyContextCommand(roomId, action)
    toastStore.push(
      action === 'clear'
        ? t('chat.commands.clearSuccess')
        : t('chat.commands.compactSuccess', { n: res.messages_compacted }),
      'success',
    )
  } catch {
    toastStore.push(t('chat.commands.failed'), 'error')
  } finally {
    contextBusy.value = false
  }
}

async function handleSend() {
  const text = input.value.trim()
  if (!text || sending.value || contextBusy.value) return
  // /clear and /compact act on the room context, not on the message list.
  const command = parseContextCommand(text)
  if (command) {
    input.value = ''
    drafts.set(roomId, '')
    persistDraft(roomId)
    await runContextCommand(command)
    return
  }
  sending.value = true
  input.value = ''
  try {
    await roomsStore.send(roomId, text)
    // P2 req 8 — Interjection notice: sending in a group chat while an agent is
    // thinking/streaming means this message cuts into an ongoing discussion →
    // make that explicit with an info toast.
    if (roomsStore.isGroupChat && isAgentWorking.value) {
      toastStore.push('消息已发送，已插入当前讨论', 'info')
    }
    await nextTick()
    scrollToBottom()
    // The message left the input — the room's draft must not resurrect it.
    drafts.set(roomId, '')
    persistDraft(roomId)
  } catch {
    input.value = text
    toastStore.push('发送失败，消息已恢复到输入框', 'error')
  } finally {
    sending.value = false
  }
}

function handleKeydown(e: KeyboardEvent) {
  // When mention dropdown is open, intercept navigation keys.
  // IME guard: while composing (or on Safari's post-compositionend keydown
  // that carries keyCode 229), every intercepted key must fall through to
  // the browser — the dropdown handler must not confirm/close/navigate and
  // Enter must not send. The check runs inside EACH branch, not at the top
  // of the function: Safari fires keyCode 229 for keys unrelated to the
  // composition after compositionend, and those must keep working.
  if (mentionVisible.value) {
    const composing = e.isComposing || e.keyCode === 229
    if (e.key === 'ArrowUp') {
      if (composing) return
      e.preventDefault()
      mentionRef.value?.moveUp()
      return
    }
    if (e.key === 'ArrowDown') {
      if (composing) return
      e.preventDefault()
      mentionRef.value?.moveDown()
      return
    }
    if (e.key === 'Enter' || e.key === 'Tab') {
      if (composing) return
      e.preventDefault()
      mentionRef.value?.confirm()
      return
    }
    if (e.key === 'Escape') {
      if (composing) return
      e.preventDefault()
      closeMention()
      return
    }
  }

  if (e.key === 'Enter' && !e.shiftKey) {
    if (e.isComposing || e.keyCode === 229) return
    e.preventDefault()
    handleSend()
  }
}

/**
 * While an IME composition is active, intermediate input is not meaningful
 * for mention detection: handleInput skips the mention open/close logic so
 * the dropdown keeps its current visibility (no flicker while typing
 * pinyin). On compositionend we re-run the detection once with the final
 * composed text.
 */
function handleCompositionStart() {
  isComposingInput.value = true
}

function handleCompositionEnd() {
  isComposingInput.value = false
  handleInput()
}

function handleInput() {
  if (isComposingInput.value) return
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
  // The '@' only anchors a mention when preceded by start-of-line or whitespace;
  // under noUncheckedIndexedAccess an index may be undefined, so read it into a
  // local variable + guard before calling test.
  const charBeforeAt = i > 0 ? text[i - 1] : undefined
  if (i >= 0 && text[i] === '@' && (i === 0 || (charBeforeAt !== undefined && /\s/.test(charBeforeAt)))) {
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

/**
 * P2 req 4 — Insert the emoji at the cursor (slice and rejoin around
 * selectionStart) and restore the caret right after the inserted content,
 * instead of appending to the end.
 */
function insertEmoji(emoji: string) {
  const el = textareaRef.value
  if (!el) {
    input.value += emoji
  } else {
    const start = el.selectionStart ?? input.value.length
    const end = el.selectionEnd ?? start
    input.value = input.value.slice(0, start) + emoji + input.value.slice(end)
    nextTick(() => {
      const pos = start + emoji.length
      el.setSelectionRange(pos, pos)
      el.focus()
    })
  }
  showEmoji.value = false
}

// Scroll to bottom when component mounts (room opened with existing messages),
// on room switch, on new messages (smooth, only if pinned to bottom) and while
// streaming content grows — all governed by useChatScroll, which also tracks
// atBottom and the count of unseen new messages.
const currentRoomStreamingFingerprint = computed(() => {
  // Track the entry count and the concatenation of this room's streaming
  // content so that v-for re-renders (from Map.set with new object) also
  // trigger the scroll watcher.
  let contentFingerprint = ''
  for (const [, s] of roomsStore.streamingMessages) {
    if (s.roomId === roomId) contentFingerprint += s.content.length
  }
  return `${currentRoomStreamingMessages.value.length}:${contentFingerprint}`
})

const { atBottom, newCount, scrollToBottom } = useChatScroll({
  container: messagesContainer,
  messagesEnd,
  messageCount: () => roomsStore.messages.length,
  streamingCount: () => currentRoomStreamingMessages.value.length,
  streamingFingerprint: () => currentRoomStreamingFingerprint.value,
  roomKey: () => roomId,
})

// ---------------------------------------------------------------------------
// P2 req 1 — Load earlier: the button calls store.loadEarlierMessages plus two
// viewport compensations (without bypassing useChatScroll):
//   1. Prepending pushes the previous viewport content down → add the height
//      delta to scrollTop so the visual position stays put;
//   2. useChatScroll's messageCount watcher counts prepended messages as
//      "new messages unseen at the bottom" (newCount += delta) → subtract them
//      back to avoid a misleading "N new messages" pill.
// ---------------------------------------------------------------------------
async function handleLoadEarlier() {
  const container = messagesContainer.value
  const wasAtBottom = atBottom.value
  const prevHeight = container?.scrollHeight ?? 0
  const prevTop = container?.scrollTop ?? 0
  const prevCount = roomsStore.messages.length

  await roomsStore.loadEarlierMessages(roomId)
  await nextTick()

  const gained = roomsStore.messages.length - prevCount
  if (gained <= 0 || wasAtBottom) return // pinned to bottom: useChatScroll follows
  if (container) {
    const delta = container.scrollHeight - prevHeight
    if (delta > 0) container.scrollTop = prevTop + delta
  }
  newCount.value = Math.max(0, newCount.value - gained)
}

// ---------------------------------------------------------------------------
// P2 req 2 — Search jump and highlight: message containers carry an
// id="msg-{id}" anchor; when jumpTarget changes, scroll to the target
// (auto/center) and flash a ~2s ring highlight.
// ---------------------------------------------------------------------------
const highlightId = ref('')
const HIGHLIGHT_DURATION_MS = 2000
let highlightTimer: ReturnType<typeof setTimeout> | undefined

watch(
  () => jumpTarget,
  async (target) => {
    if (!target) return
    // The target message may have just been prepended by loadEarlierMessages —
    // wait a tick before locating the anchor. Search inside the message
    // container (the component may not be attached to document, so
    // getElementById is unreliable).
    await nextTick()
    const el = messagesContainer.value?.querySelector(`[id="msg-${target.id}"]`)
    if (!el) return
    el.scrollIntoView({ behavior: 'auto', block: 'center' })
    if (highlightTimer) clearTimeout(highlightTimer)
    highlightId.value = target.id
    highlightTimer = setTimeout(() => {
      highlightId.value = ''
    }, HIGHLIGHT_DURATION_MS)
  },
)

// ---------------------------------------------------------------------------
// P2 req 5 — aria status region: the role="log" message area plus an sr-only
// aria-live="polite" status. Update the brief text only on "a whole new
// message" or "stream end" — never on stream.delta, so screen readers are not
// flooded by the token stream.
// ---------------------------------------------------------------------------
const srStatus = ref('')

watch(
  () => [roomsStore.messages.length, roomId] as const,
  ([count, room], [prevCount, prevRoom]) => {
    if (room !== prevRoom) return // first page load on room switch is not a "new message"
    if (count <= prevCount) return
    const last = roomsStore.messages[count - 1]
    if (!last) return
    if (last.sender_id === 'user' || last.sender_id === 'human') {
      srStatus.value = '消息已发送'
    } else if (last.sender_id === 'system' || last.type === 'system') {
      return // system messages are not announced
    } else {
      srStatus.value = `${corpStore.agentName(last.sender_id)} 回复了`
    }
  },
)

watch(
  () => [currentRoomStreamingMessages.value.length, roomId] as const,
  ([count, room], [prevCount, prevRoom]) => {
    if (room !== prevRoom) return
    if (count >= prevCount) return
    srStatus.value = '回复完成'
  },
)

// ---------------------------------------------------------------------------
// Viewport linkage (req 3): report to the rooms store which room is rendered,
// whether it is pinned to the bottom and whether the page is visible. The
// store gates per-room markRead on this state — without this linkage
// viewport.roomId stays '' and current-room markRead never fires.
// ---------------------------------------------------------------------------
function reportViewport() {
  roomsStore.setViewport({
    roomId,
    atBottom: atBottom.value,
    visible: document.visibilityState === 'visible',
  })
}

watch(atBottom, reportViewport)
watch(() => roomId, reportViewport)
onMounted(reportViewport)

// Draft handling on room switch: persist the old room's draft, load the new
// room's draft and reset transient mention state.
watch(
  () => roomId,
  (newId, oldId) => {
    if (oldId && oldId !== newId) persistDraft(oldId)
    input.value = loadDraft(newId)
    closeMention()
  },
)

onBeforeUnmount(() => {
  persistDraft(roomId)
  // P2 req 4 — restore textarea height (for reuse/test assertions); P2 req 2 — clear the highlight timer.
  if (textareaRef.value) textareaRef.value.style.height = ''
  if (highlightTimer) clearTimeout(highlightTimer)
})

function handleVisibilityChange() {
  reportViewport()
}
onMounted(() => {
  document.addEventListener('visibilitychange', handleVisibilityChange)
})
onBeforeUnmount(() => {
  document.removeEventListener('visibilitychange', handleVisibilityChange)
})

/**
 * handleStreamingRetry is the manual-retry click handler wired to
 * StreamingBubble's @retry emit (DSN_30 §5.5/§5.6). P1 wires the real API:
 * calls roomsStore.retryAgent which POSTs to
 * /rooms/:id/agents/:agent_id/retry and clears the old failed entry. The new
 * stream.delta (with a fresh message_id from the backend) will create a new
 * streaming bubble.
 */
async function handleStreamingRetry(agentId: string) {
  if (!roomId) return
  try {
    await roomsStore.retryAgent(roomId, agentId)
  } catch (error) {
    console.error('[ChatPanel] manual retry failed', error)
  }
}
</script>

<template>
  <div class="flex flex-col h-full">
    <!-- Messages area -->
    <div
      ref="messagesContainer"
      data-testid="messages-container"
      role="log"
      class="flex-1 overflow-y-auto px-6 py-4"
    >
      <div class="flex flex-col gap-3">
        <!-- P2 req 1 — load-earlier button (shown only when earlier messages exist) -->
        <button
          v-if="roomsStore.hasMoreMessages"
          data-testid="load-earlier"
          class="btn btn-ghost btn-xs mx-auto text-base-content/50 gap-1"
          :disabled="roomsStore.loadingEarlier"
          @click="handleLoadEarlier"
        >
          <span v-if="roomsStore.loadingEarlier" class="loading loading-spinner loading-xs"></span>
          <ChevronUp v-else class="w-3.5 h-3.5" />
          {{ roomsStore.loadingEarlier ? '加载中...' : '加载更早' }}
        </button>

        <div
          v-for="(msg, i) in roomsStore.messages"
          :key="msg.id"
          :id="`msg-${msg.id}`"
          class="rounded-2xl transition-shadow"
          :class="msg.id === highlightId ? 'msg-highlight' : ''"
        >
          <MessageBubble
            :message="msg"
            :prev-message="i > 0 ? roomsStore.messages[i - 1] : undefined"
          />
        </div>

        <!-- Streaming messages (filtered to current room — see currentRoomStreamingMessages) -->
        <StreamingBubble
          v-for="[msgId, stream] in currentRoomStreamingMessages"
          :key="'stream-' + msgId"
          :entry="stream"
          @retry="handleStreamingRetry"
          @cancel="handleCancelAgent"
        />

        <!-- Resolved approval feedback only. Pending requests are pinned above
             the composer so they are always visible and actionable. -->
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
            <!-- Per-agent cancel sits to the right of the thinking bubble -->
            <button
              data-testid="cancel-agent-thinking"
              class="btn btn-ghost btn-xs btn-square self-center text-base-content/40 hover:text-error"
              :title="t('chat.cancelAgentTitle')"
              :aria-label="t('chat.cancelAgentLabel')"
              @click="handleCancelAgent(agent.id)"
            >
              <StopCircle class="w-3.5 h-3.5" />
            </button>
          </div>
          <!-- Agents that passed (subtle inline indicator, not a message).
               DSN_44: decision-engine passes carry the reason — low
               confidence shows the engine probability; engine errors show
               an unavailability hint. -->
          <div
            v-for="agent in passedAgentList"
            :key="'passed-' + agent.id"
            class="flex justify-center py-0.5 agent-pass-enter"
          >
            <div class="flex items-center gap-1.5 text-[11px] text-base-content/25 px-2 py-0.5">
              <span>{{ agent.name }}</span>
              <span v-if="agent.meta?.variant === 'low_confidence'" class="text-warning/60">
                pass · 低置信 ({{ agent.meta.probability.toFixed(2) }})
              </span>
              <span v-else-if="agent.meta?.variant === 'engine_error'" class="text-error/50">
                pass · 判断引擎不可用
              </span>
              <span v-else class="text-base-content/20">选择跳过</span>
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

    <!-- P2 req 5 — screen-reader status brief: updated only on a whole new
         message / stream end, never on stream.delta (avoids flooding by the
         token stream). -->
    <div class="sr-only" aria-live="polite">{{ srStatus }}</div>

    <!-- Pending approval ask cards: pinned above the composer, never hidden by
         message scrolling or by a room_id that points at another room. -->
    <div
      v-if="pendingApprovalCards.length"
      data-testid="pending-approvals"
      class="border-t border-warning/40 bg-warning/5 px-6 py-3 overflow-y-auto max-h-64 shrink-0"
    >
      <div class="flex items-center gap-2 mb-2 text-xs font-semibold text-warning">
        <ShieldAlert class="w-3.5 h-3.5" />
        <span>{{ t('permission.pendingApprovalsTitle') }}</span>
        <span class="badge badge-sm badge-warning">{{ pendingApprovalCards.length }}</span>
      </div>
      <div class="flex flex-col gap-3">
        <div v-for="card in pendingApprovalCards" :key="'pending-' + card.id">
          <div
            v-if="card.approval.room_id && card.approval.room_id !== roomId"
            class="text-[11px] text-base-content/50 mb-1"
          >
            {{ t('permission.approvalFromRoom') }}: {{ approvalRoomName(card.approval.room_id) }}
          </div>
          <ToolApprovalCard
            :approval="card.approval"
            :resolved="null"
            @resolved="handleApprovalResolved"
          />
        </div>
      </div>
    </div>

    <!-- Input area -->
    <div class="border-t border-base-300 bg-base-100 p-4 relative">
      <!-- New messages pill: floating above the input area, centered -->
      <button
        v-if="!atBottom && newCount > 0"
        data-testid="new-messages-pill"
        class="btn btn-sm shadow-lg absolute left-1/2 -translate-x-1/2 -top-5 z-40 rounded-full"
        @click="scrollToBottom()"
      >
        <ArrowDown class="w-3.5 h-3.5" />
        <span>{{ newCount }} 条新消息</span>
        <span class="badge badge-sm badge-primary">{{ newCount }}</span>
      </button>
      <!-- Context tools: /clear and /compact apply to every agent in the room -->
      <div data-testid="context-tools" class="flex items-center gap-2 mb-2 text-[11px] text-base-content/40">
        <span class="hidden sm:inline">{{ t('chat.commands.hint') }}</span>
        <button
          data-testid="command-clear"
          class="btn btn-ghost btn-xs"
          :disabled="contextBusy"
          :title="t('chat.commands.clearTitle')"
          @click="runContextCommand('clear')"
        >
          {{ t('chat.commands.clearLabel') }}
        </button>
        <button
          data-testid="command-compact"
          class="btn btn-ghost btn-xs"
          :disabled="contextBusy"
          :title="t('chat.commands.compactTitle')"
          @click="runContextCommand('compact')"
        >
          {{ t('chat.commands.compactLabel') }}
        </button>
      </div>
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
            class="textarea textarea-bordered w-full min-h-[42px] max-h-[140px] [field-sizing:content] resize-none text-sm leading-relaxed bg-base-200 focus:bg-base-100"
            placeholder="输入消息... (Enter 发送, Shift+Enter 换行)"
            rows="1"
            @keydown="handleKeydown"
            @input="handleInput"
            @compositionstart="handleCompositionStart"
            @compositionend="handleCompositionEnd"
            @focus="showEmoji = false"
          ></textarea>
        </div>
        <button
          v-if="isAgentWorking"
          data-testid="cancel-all"
          class="btn btn-error btn-sm btn-square"
          :disabled="cancelling"
          @click="handleCancel"
          :title="t('chat.cancelAllTitle')"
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
/* P2 req 2 — search-jump highlight: ~2s ring presentation + fade-out (driven by highlightId) */
.msg-highlight {
  animation: msg-highlight-ring 2s ease-out;
}

@keyframes msg-highlight-ring {
  0%,
  55% {
    box-shadow: 0 0 0 2px rgb(59 130 246 / 0.65);
    background-color: rgb(59 130 246 / 0.08);
  }
  100% {
    box-shadow: 0 0 0 2px transparent;
    background-color: transparent;
  }
}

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
