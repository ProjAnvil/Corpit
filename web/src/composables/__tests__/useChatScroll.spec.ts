import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { mount } from '@vue/test-utils'
import { defineComponent, h, ref, nextTick } from 'vue'
import { useChatScroll } from '../useChatScroll'
import type { UseChatScrollOptions } from '../useChatScroll'

/**
 * jsdom has no layout: scrollTop/scrollHeight/clientHeight all read 0.
 * Fake them with own properties on the container element.
 */
function setMetrics(
  el: HTMLElement,
  metrics: { scrollTop: number; scrollHeight: number; clientHeight: number },
) {
  for (const [key, value] of Object.entries(metrics)) {
    Object.defineProperty(el, key, {
      configurable: true,
      get: () => value,
    })
  }
}

function fireScroll(el: HTMLElement) {
  el.dispatchEvent(new Event('scroll'))
}

interface HostOptions extends Partial<UseChatScrollOptions> {
  initialRoom?: string
}

/** Test host component wiring the composable to real template refs. */
function makeHost(opts: HostOptions = {}) {
  return defineComponent({
    setup(_, { expose }) {
      const container = ref<HTMLElement | null>(null)
      const messagesEnd = ref<HTMLElement | null>(null)
      const msgCount = ref(0)
      const streamCount = ref(0)
      const fingerprint = ref('')
      const roomKey = ref(opts.initialRoom ?? 'r1')

      const scroll = useChatScroll({
        container,
        messagesEnd,
        messageCount: () => msgCount.value,
        streamingCount: () => streamCount.value,
        streamingFingerprint: () => fingerprint.value,
        roomKey: () => roomKey.value,
      })

      expose({ container, messagesEnd, msgCount, streamCount, fingerprint, roomKey, scroll })
      return () => h('div', { ref: container }, [h('div', { ref: messagesEnd })])
    },
  })
}

type HostVM = {
  container: HTMLElement
  messagesEnd: HTMLElement
  msgCount: number
  streamCount: number
  fingerprint: string
  roomKey: string
  scroll: ReturnType<typeof useChatScroll>
}

let scrollIntoView: ReturnType<typeof vi.spyOn>

beforeEach(() => {
  scrollIntoView = vi.spyOn(Element.prototype, 'scrollIntoView').mockImplementation(() => {})
})

afterEach(() => {
  scrollIntoView.mockRestore()
})

describe('useChatScroll — atBottom detection', () => {
  it('defaults to atBottom=true', () => {
    const wrapper = mount(makeHost())
    expect((wrapper.vm as unknown as HostVM).scroll.atBottom.value).toBe(true)
  })

  it('scroll event within 48px of bottom keeps atBottom=true', async () => {
    const wrapper = mount(makeHost())
    const vm = wrapper.vm as unknown as HostVM
    await nextTick() // post-flush watcher binds the scroll listener
    setMetrics(vm.container, { scrollTop: 452, scrollHeight: 1000, clientHeight: 500 })
    fireScroll(vm.container)
    await nextTick()
    expect(vm.scroll.atBottom.value).toBe(true)
  })

  it('scroll event farther than 48px sets atBottom=false', async () => {
    const wrapper = mount(makeHost())
    const vm = wrapper.vm as unknown as HostVM
    await nextTick()
    setMetrics(vm.container, { scrollTop: 400, scrollHeight: 1000, clientHeight: 500 })
    fireScroll(vm.container)
    await nextTick()
    expect(vm.scroll.atBottom.value).toBe(false)
  })

  it('48px exactly is still "at bottom" (boundary inclusive)', async () => {
    const wrapper = mount(makeHost())
    const vm = wrapper.vm as unknown as HostVM
    await nextTick()
    // scrollHeight - scrollTop - clientHeight === 48
    setMetrics(vm.container, { scrollTop: 452, scrollHeight: 1000, clientHeight: 500 })
    fireScroll(vm.container)
    await nextTick()
    expect(vm.scroll.atBottom.value).toBe(true)

    // 49px → not at bottom
    setMetrics(vm.container, { scrollTop: 451, scrollHeight: 1000, clientHeight: 500 })
    fireScroll(vm.container)
    await nextTick()
    expect(vm.scroll.atBottom.value).toBe(false)
  })

  it('scrolling back to the bottom restores atBottom=true', async () => {
    const wrapper = mount(makeHost())
    const vm = wrapper.vm as unknown as HostVM
    await nextTick()
    setMetrics(vm.container, { scrollTop: 0, scrollHeight: 1000, clientHeight: 500 })
    fireScroll(vm.container)
    await nextTick()
    expect(vm.scroll.atBottom.value).toBe(false)

    setMetrics(vm.container, { scrollTop: 500, scrollHeight: 1000, clientHeight: 500 })
    fireScroll(vm.container)
    await nextTick()
    expect(vm.scroll.atBottom.value).toBe(true)
  })
})

describe('useChatScroll — programmatic scroll behavior', () => {
  it('scrolls instantly (behavior auto) on mount', async () => {
    mount(makeHost())
    await nextTick()
    expect(scrollIntoView).toHaveBeenCalled()
    expect(scrollIntoView.mock.calls[0]![0]).toMatchObject({ behavior: 'auto' })
  })

  it('scrolls instantly (behavior auto) when roomKey changes', async () => {
    const wrapper = mount(makeHost())
    await nextTick()
    scrollIntoView.mockClear()

    const vm = wrapper.vm as unknown as HostVM
    vm.roomKey = 'r2'
    await nextTick()
    expect(scrollIntoView).toHaveBeenCalled()
    expect(scrollIntoView.mock.calls[0]![0]).toMatchObject({ behavior: 'auto' })
  })

  it('new message while atBottom scrolls smoothly', async () => {
    const wrapper = mount(makeHost())
    await nextTick()
    scrollIntoView.mockClear()

    const vm = wrapper.vm as unknown as HostVM
    vm.msgCount = 1
    await nextTick()
    expect(scrollIntoView).toHaveBeenCalled()
    expect(scrollIntoView.mock.calls[0]![0]).toMatchObject({ behavior: 'smooth' })
  })

  it('streaming token growth scrolls instantly (behavior auto)', async () => {
    const wrapper = mount(makeHost())
    await nextTick()
    scrollIntoView.mockClear()

    const vm = wrapper.vm as unknown as HostVM
    vm.streamCount = 1
    vm.fingerprint = '1:5'
    await nextTick()
    scrollIntoView.mockClear()

    vm.fingerprint = '1:12'
    await nextTick()
    expect(scrollIntoView).toHaveBeenCalled()
    expect(scrollIntoView.mock.calls[0]![0]).toMatchObject({ behavior: 'auto' })
  })

  it('new message while NOT atBottom does not scroll', async () => {
    const wrapper = mount(makeHost())
    const vm = wrapper.vm as unknown as HostVM
    await nextTick()

    // scroll the user away from the bottom first
    setMetrics(vm.container, { scrollTop: 0, scrollHeight: 1000, clientHeight: 500 })
    fireScroll(vm.container)
    await nextTick()
    scrollIntoView.mockClear()

    vm.msgCount = 1
    await nextTick()
    expect(scrollIntoView).not.toHaveBeenCalled()
  })
})

describe('useChatScroll — newCount', () => {
  async function mountAwayFromBottom() {
    const wrapper = mount(makeHost())
    const vm = wrapper.vm as unknown as HostVM
    await nextTick()
    setMetrics(vm.container, { scrollTop: 0, scrollHeight: 1000, clientHeight: 500 })
    fireScroll(vm.container)
    await nextTick()
    scrollIntoView.mockClear()
    return { wrapper, vm }
  }

  it('increments per new message while away from bottom', async () => {
    const { vm } = await mountAwayFromBottom()
    expect(vm.scroll.newCount.value).toBe(0)

    vm.msgCount = 1
    await nextTick()
    expect(vm.scroll.newCount.value).toBe(1)

    vm.msgCount = 3 // two more at once
    await nextTick()
    expect(vm.scroll.newCount.value).toBe(3)
  })

  it('does not increment while at bottom', async () => {
    const wrapper = mount(makeHost())
    const vm = wrapper.vm as unknown as HostVM
    await nextTick()
    vm.msgCount = 1
    await nextTick()
    expect(vm.scroll.newCount.value).toBe(0)
  })

  it('stream end while away from bottom counts as one new item', async () => {
    const { vm } = await mountAwayFromBottom()
    vm.streamCount = 2
    await nextTick()
    expect(vm.scroll.newCount.value).toBe(0)

    vm.streamCount = 0
    await nextTick()
    await nextTick()
    expect(vm.scroll.newCount.value).toBe(1)
  })

  it('stream end coalesces with the final message that follows in the same flush (no double count)', async () => {
    const { vm } = await mountAwayFromBottom()
    vm.streamCount = 1
    await nextTick()

    // stream.end + room.message delivered back-to-back (same flush)
    vm.streamCount = 0
    vm.msgCount = 1
    await nextTick()
    await nextTick()
    expect(vm.scroll.newCount.value).toBe(1)
  })

  it('scrollToBottom() resets newCount and atBottom', async () => {
    const { vm } = await mountAwayFromBottom()
    vm.msgCount = 2
    await nextTick()
    expect(vm.scroll.newCount.value).toBe(2)

    scrollIntoView.mockClear()
    vm.scroll.scrollToBottom()
    expect(vm.scroll.newCount.value).toBe(0)
    expect(vm.scroll.atBottom.value).toBe(true)
    expect(scrollIntoView).toHaveBeenCalled()
  })
})
