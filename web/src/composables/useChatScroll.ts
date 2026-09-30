import { ref, watch, onMounted, onBeforeUnmount, nextTick, type Ref } from 'vue'

/** Distance (px) from the bottom within which the view counts as "at bottom". */
const BOTTOM_THRESHOLD = 48

export interface UseChatScrollOptions {
  /** The scrollable messages container. */
  container: Ref<HTMLElement | null | undefined>
  /** The sentinel element rendered after the last message. */
  messagesEnd: Ref<HTMLElement | null | undefined>
  /** Reactive source: number of finalized messages rendered above the sentinel. */
  messageCount: () => number
  /** Reactive source: number of active streaming entries (stream-end detection). */
  streamingCount?: () => number
  /** Reactive source: fingerprint of streaming content (token growth detection). */
  streamingFingerprint?: () => string
  /** Reactive source: current room key. A change forces an instant jump to bottom. */
  roomKey?: () => string
}

/**
 * Chat scroll governance for ChatPanel.
 *
 * - `atBottom`: maintained from real scroll events on the container
 *   (≤ BOTTOM_THRESHOLD px from the bottom counts as "at bottom").
 * - `newCount`: how many messages arrived while the user was NOT at the
 *   bottom (message arrivals and stream ends; a stream end followed by its
 *   final message in the same flush is coalesced to one). Reset by
 *   `scrollToBottom()`.
 * - Programmatic scroll behavior policy:
 *     mount / room switch .... 'auto' (instant)
 *     streaming token growth . 'auto' (instant)
 *     new message at bottom .. 'smooth'
 *
 * All internal watchers run flush:'post' — by the time they fire the new
 * content is in the DOM, so scrolls are issued directly (no extra tick).
 *
 * Exposed API (reusable, e.g. ChatView search-result jump):
 *   atBottom / newCount refs and scrollToBottom(behavior = 'smooth').
 */
export function useChatScroll(options: UseChatScrollOptions) {
  const { container, messagesEnd, messageCount, streamingCount, streamingFingerprint, roomKey } =
    options

  const atBottom = ref(true)
  const newCount = ref(0)

  /** Total finalized-message arrivals ever (for stream-end coalescing). */
  let messagesArrived = 0

  function isEligibleForAutoScroll() {
    return document.visibilityState === 'visible'
  }

  function scrollToBottom(behavior: ScrollBehavior = 'smooth') {
    newCount.value = 0
    atBottom.value = true
    messagesEnd.value?.scrollIntoView({ behavior, block: 'end' })
  }

  function handleScroll() {
    const el = container.value
    if (!el) return
    atBottom.value = el.scrollHeight - el.scrollTop - el.clientHeight <= BOTTOM_THRESHOLD
  }

  // Attach/detach the scroll listener as the container element comes and goes.
  let boundEl: HTMLElement | null = null
  function bind(el: HTMLElement | null) {
    if (boundEl === el) return
    if (boundEl) boundEl.removeEventListener('scroll', handleScroll)
    boundEl = el
    if (el) el.addEventListener('scroll', handleScroll, { passive: true })
  }
  watch(
    container,
    (el) => {
      bind(el ?? null)
    },
    { immediate: true, flush: 'post' },
  )

  // Mount: jump to the bottom instantly (room opened with existing messages).
  onMounted(() => {
    scrollToBottom('auto')
  })

  // Room switch: instant jump (no smooth scroll across unrelated history).
  if (roomKey) {
    watch(
      roomKey,
      () => {
        scrollToBottom('auto')
      },
      { flush: 'post' },
    )
  }

  // New finalized messages: follow smoothly if pinned to bottom, otherwise count.
  watch(
    messageCount,
    (nv, ov) => {
      const delta = nv - ov
      if (delta <= 0) return
      messagesArrived += delta
      if (atBottom.value) {
        if (isEligibleForAutoScroll()) scrollToBottom('smooth')
      } else {
        newCount.value += delta
      }
    },
    { flush: 'post' },
  )

  // Streaming token growth: keep pinned-to-bottom users glued (instant).
  if (streamingFingerprint) {
    watch(
      streamingFingerprint,
      () => {
        if (atBottom.value && isEligibleForAutoScroll()) scrollToBottom('auto')
      },
      { flush: 'post' },
    )
  }

  // Stream end: if the user is away from the bottom this is new content they
  // missed. Coalesce with the final message that usually arrives in the same
  // flush (stream.end → room.message) so it is only counted once.
  if (streamingCount) {
    watch(
      streamingCount,
      (nv, ov) => {
        if (nv >= ov) return
        const before = messagesArrived
        nextTick(() => {
          if (messagesArrived > before) return // final message already counted
          if (!atBottom.value) newCount.value += 1
        })
      },
      { flush: 'post' },
    )
  }

  onBeforeUnmount(() => {
    bind(null)
  })

  return { atBottom, newCount, scrollToBottom }
}
