import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { setActivePinia, createPinia } from 'pinia'
import { nextTick } from 'vue'
import { createI18n } from 'vue-i18n'
import ChatPanel from '../ChatPanel.vue'
import { useRoomsStore } from '@/stores/rooms'
import { useCorpStore } from '@/stores/corp'
import type { Room, Message, Agent } from '@/types'
import * as api from '@/api/client'

vi.mock('@/api/client', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/api/client')>()
  // Anything this test does not stub explicitly becomes a vi.fn() instead
  // of the real client: a missed stub then fails loudly rather than
  // firing a real request that the store may swallow.
  const auto = Object.fromEntries(Object.keys(actual).map((k) => [k, vi.fn()]))
  return {
    ...auto,

    getCorp: vi.fn(),
    listCorps: vi.fn(),
    listAgents: vi.fn(),
    listDepartments: vi.fn(),
    pauseCorp: vi.fn(),
    resumeCorp: vi.fn(),
    listRooms: vi.fn(),
    getRoom: vi.fn(),
    listMessages: vi.fn(),
    listRoomMembers: vi.fn(),
    sendMessage: vi.fn(),
    createRoom: vi.fn(),
    addRoomMember: vi.fn(),
    archiveRoom: vi.fn(),
    markRoomRead: vi.fn(),
    searchMessages: vi.fn(),
    cancelRoom: vi.fn(),
    retryAgent: vi.fn(),
    connectSSE: vi.fn(() => ({ close: () => {} })),
    resolveToolApproval: vi.fn(),
    listPendingApprovals: vi.fn(),

  }
})

function makeRoom(overrides: Partial<Room> = {}): Room {
  return {
    id: 'r1',
    name: '群聊',
    room_type: 'group',
    status: 'active',
    created_by: 'user',
    created_at: '2026-01-01T00:00:00Z',
    orchestration_mode: 'freeform',
    ...overrides,
  }
}

function makeAgent(overrides: Partial<Agent> = {}): Agent {
  return {
    id: 'a1',
    name: 'Alice',
    role: 'engineer',
    level: '',
    dept_id: '',
    provider: '',
    model: '',
    status: 'idle',
    created_at: '',
    ...overrides,
  }
}

function makeMessage(overrides: Partial<Message> = {}): Message {
  return {
    id: 'm1',
    room_id: 'r1',
    sender_id: 'user',
    type: 'text',
    content: 'hi',
    created_at: '2026-01-01T00:00:00Z',
    ...overrides,
  }
}

function mountPanel(roomId = 'r1') {
  const roomsStore = useRoomsStore()
  roomsStore.currentRoom = makeRoom({ id: roomId })
  roomsStore.members = [{ agent_id: 'a1', joined_at: '' }, { agent_id: 'a2', joined_at: '' }]
  const corpStore = useCorpStore()
  corpStore.agents = [
    makeAgent({ id: 'a1', name: 'Alice', role: 'engineer' }),
    makeAgent({ id: 'a2', name: 'Bob', role: 'ceo' }),
  ]
  // StreamingBubble uses useI18n(); provide a minimal i18n instance.
  const i18n = createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': {} }, missingWarn: false })
  return mount(ChatPanel, { props: { roomId }, global: { plugins: [i18n] } })
}

function keydown(init: KeyboardEventInit, keyCode?: number) {
  const event = new KeyboardEvent('keydown', { bubbles: true, cancelable: true, ...init })
  if (keyCode !== undefined) {
    Object.defineProperty(event, 'keyCode', { value: keyCode })
  }
  return event
}

beforeEach(() => {
  setActivePinia(createPinia())
  vi.mocked(api.sendMessage).mockResolvedValue(
    makeMessage({ id: 'm-sent', content: 'sent' }),
  )
  localStorage.clear()
})

afterEach(() => {
  vi.clearAllMocks()
})

/** Fake scroll metrics on the messages container (jsdom has no layout). */
function fakeScrollPosition(
  wrapper: ReturnType<typeof mountPanel>,
  metrics: { scrollTop: number; scrollHeight: number; clientHeight: number },
) {
  const el = wrapper.find('[data-testid="messages-container"]').element as HTMLElement
  for (const [key, value] of Object.entries(metrics)) {
    Object.defineProperty(el, key, { configurable: true, get: () => value })
  }
  el.dispatchEvent(new Event('scroll'))
}

describe('ChatPanel — scroll governance (useChatScroll integration)', () => {
  it('hides the new-message pill while pinned to the bottom', async () => {
    const wrapper = mountPanel()
    await nextTick()
    expect(wrapper.find('[data-testid="new-messages-pill"]').exists()).toBe(false)
  })

  it('shows the "N new messages" pill when messages arrive while scrolled up', async () => {
    const roomsStore = useRoomsStore()
    roomsStore.messages = [makeMessage()]
    const wrapper = mountPanel()
    await nextTick()

    // user scrolls away from the bottom
    fakeScrollPosition(wrapper, { scrollTop: 0, scrollHeight: 1000, clientHeight: 500 })
    await nextTick()

    roomsStore.messages.push(makeMessage({ id: 'm2' }))
    await nextTick()

    const pill = wrapper.find('[data-testid="new-messages-pill"]')
    expect(pill.exists()).toBe(true)
    expect(pill.text()).toContain('1')
    expect(pill.text()).toContain('条新消息')
  })

  it('clicking the pill scrolls to bottom and hides it', async () => {
    const roomsStore = useRoomsStore()
    roomsStore.messages = [makeMessage()]
    const wrapper = mountPanel()
    await nextTick()

    fakeScrollPosition(wrapper, { scrollTop: 0, scrollHeight: 1000, clientHeight: 500 })
    await nextTick()
    roomsStore.messages.push(makeMessage({ id: 'm2' }))
    await nextTick()

    const pill = wrapper.find('[data-testid="new-messages-pill"]')
    expect(pill.exists()).toBe(true)
    await pill.trigger('click')
    await nextTick()
    expect(wrapper.find('[data-testid="new-messages-pill"]').exists()).toBe(false)
  })

  it('does not show the pill when at bottom even if messages arrive', async () => {
    const roomsStore = useRoomsStore()
    roomsStore.messages = [makeMessage()]
    const wrapper = mountPanel()
    await nextTick()
    roomsStore.messages.push(makeMessage({ id: 'm2' }))
    await nextTick()
    expect(wrapper.find('[data-testid="new-messages-pill"]').exists()).toBe(false)
  })
})

describe('ChatPanel — viewport linkage to rooms store', () => {
  it('reports viewport {roomId, atBottom, visible} on mount', async () => {
    const roomsStore = useRoomsStore()
    mountPanel('r9')
    await nextTick()
    expect(roomsStore.viewport).toEqual({ roomId: 'r9', atBottom: true, visible: true })
  })

  it('reports atBottom=false when the user scrolls away', async () => {
    const roomsStore = useRoomsStore()
    const wrapper = mountPanel('r1')
    await nextTick()

    fakeScrollPosition(wrapper, { scrollTop: 0, scrollHeight: 1000, clientHeight: 500 })
    await nextTick()
    expect(roomsStore.viewport.roomId).toBe('r1')
    expect(roomsStore.viewport.atBottom).toBe(false)
  })

  it('reports visible=false when the page is hidden', async () => {
    const roomsStore = useRoomsStore()
    mountPanel('r1')
    await nextTick()

    Object.defineProperty(document, 'visibilityState', {
      configurable: true,
      get: () => 'hidden',
    })
    document.dispatchEvent(new Event('visibilitychange'))
    await nextTick()
    expect(roomsStore.viewport.visible).toBe(false)

    Object.defineProperty(document, 'visibilityState', {
      configurable: true,
      get: () => 'visible',
    })
    document.dispatchEvent(new Event('visibilitychange'))
    await nextTick()
    expect(roomsStore.viewport.visible).toBe(true)
  })
})

describe('ChatPanel — agent working state is per-room', () => {
  function streamEntry(
    roomId: string,
    overrides: Partial<{ message_id: string }> = {},
  ): [string, { agentId: string; roomId: string; content: string; thinking: string; status: 'streaming' }] {
    return [
      overrides.message_id ?? 'ms1',
      { agentId: 'a1', roomId, content: 'x', thinking: '', status: 'streaming' },
    ]
  }

  it('shows Stop when an agent is streaming in the CURRENT room', async () => {
    const roomsStore = useRoomsStore()
    const wrapper = mountPanel('r1')
    roomsStore.streamingMessages.set(...streamEntry('r1'))
    await nextTick()
    expect(wrapper.find('[data-testid="cancel-all"]').exists()).toBe(true)
  })

  it('shows Send (not Stop) when agents stream only in ANOTHER room', async () => {
    const roomsStore = useRoomsStore()
    const wrapper = mountPanel('r1')
    roomsStore.streamingMessages.set(...streamEntry('r2'))
    await nextTick()
    expect(wrapper.find('[data-testid="cancel-all"]').exists()).toBe(false)
  })

  it('shows the thinking indicator for agents thinking in the current room', async () => {
    const roomsStore = useRoomsStore()
    const wrapper = mountPanel('r1')
    roomsStore.thinkingByRoom.set('r1', new Set(['a1']))
    await nextTick()
    expect(wrapper.text()).toContain('正在思考')
    expect(wrapper.text()).toContain('Alice')
  })

  it('does not show the thinking indicator when agents think only in another room', async () => {
    const roomsStore = useRoomsStore()
    const wrapper = mountPanel('r1')
    roomsStore.thinkingByRoom.set('r2', new Set(['a1']))
    await nextTick()
    expect(wrapper.text()).not.toContain('正在思考')
  })

  it('shows the waiting fallback when the current room awaits a reply', async () => {
    const roomsStore = useRoomsStore()
    const wrapper = mountPanel('r1')
    roomsStore.waitingRooms.add('r1')
    await nextTick()
    expect(wrapper.text()).toContain('正在思考')
  })

  it('does not show the waiting fallback when another room awaits a reply', async () => {
    const roomsStore = useRoomsStore()
    const wrapper = mountPanel('r1')
    roomsStore.waitingRooms.add('r2')
    await nextTick()
    expect(wrapper.text()).not.toContain('正在思考')
  })

  it('shows the pass indicator for agents that passed in the current room', async () => {
    const roomsStore = useRoomsStore()
    const wrapper = mountPanel('r1')
    roomsStore.passedByRoom.set('r1', new Map([['a1', Date.now()]]))
    await nextTick()
    expect(wrapper.text()).toContain('选择跳过')
  })
})

describe('ChatPanel — send failure toast', () => {
  it('pushes an error toast and restores the input when send fails', async () => {
    vi.mocked(api.sendMessage).mockRejectedValue(new Error('network down'))
    const { useToastStore } = await import('@/stores/toast')
    const toastStore = useToastStore()

    const wrapper = mountPanel()
    const textarea = wrapper.find('textarea')
    await textarea.setValue('这条会失败')
    textarea.element.dispatchEvent(keydown({ key: 'Enter' }))
    await flushPromises()

    // input restored
    expect((textarea.element as HTMLTextAreaElement).value).toBe('这条会失败')
    // toast pushed
    expect(toastStore.toasts).toHaveLength(1)
    expect(toastStore.toasts[0]!.type).toBe('error')
    expect(toastStore.toasts[0]!.message).toBe('发送失败，消息已恢复到输入框')
  })

  it('pushes no toast when send succeeds', async () => {
    const { useToastStore } = await import('@/stores/toast')
    const toastStore = useToastStore()

    const wrapper = mountPanel()
    const textarea = wrapper.find('textarea')
    await textarea.setValue('正常消息')
    textarea.element.dispatchEvent(keydown({ key: 'Enter' }))
    await flushPromises()

    expect(toastStore.toasts).toHaveLength(0)
  })
})

describe('ChatPanel — per-room draft isolation', () => {
  it('switching roomId swaps the input value and keeps the old room draft', async () => {
    const wrapper = mountPanel('r1')
    const textarea = wrapper.find('textarea')
    await textarea.setValue('房间一的草稿')

    await wrapper.setProps({ roomId: 'r2' })
    expect((wrapper.find('textarea').element as HTMLTextAreaElement).value).toBe('')

    await wrapper.find('textarea').setValue('房间二的草稿')
    await wrapper.setProps({ roomId: 'r1' })
    expect((wrapper.find('textarea').element as HTMLTextAreaElement).value).toBe('房间一的草稿')

    await wrapper.setProps({ roomId: 'r2' })
    expect((wrapper.find('textarea').element as HTMLTextAreaElement).value).toBe('房间二的草稿')
  })

  it('persists the draft to localStorage keyed by room id', async () => {
    const wrapper = mountPanel('r1')
    await wrapper.find('textarea').setValue('要持久化的草稿')
    await wrapper.setProps({ roomId: 'r2' })
    expect(localStorage.getItem('corpit:draft:r1')).toBe('要持久化的草稿')
  })

  it('persists the current draft on unmount', async () => {
    const wrapper = mountPanel('r1')
    await wrapper.find('textarea').setValue('卸载前保存')
    wrapper.unmount()
    expect(localStorage.getItem('corpit:draft:r1')).toBe('卸载前保存')
  })

  it('loads a persisted draft when mounting a room', async () => {
    localStorage.setItem('corpit:draft:r1', '上次的草稿')
    const wrapper = mountPanel('r1')
    expect((wrapper.find('textarea').element as HTMLTextAreaElement).value).toBe('上次的草稿')
  })

  it('clears the draft after a successful send', async () => {
    const wrapper = mountPanel('r1')
    const textarea = wrapper.find('textarea')
    await textarea.setValue('发送后就清掉')
    textarea.element.dispatchEvent(keydown({ key: 'Enter' }))
    await flushPromises()

    await wrapper.setProps({ roomId: 'r2' })
    await wrapper.setProps({ roomId: 'r1' })
    expect((wrapper.find('textarea').element as HTMLTextAreaElement).value).toBe('')
    expect(localStorage.getItem('corpit:draft:r1')).toBeNull()
  })

  it('resets the mention dropdown state on room switch', async () => {
    const wrapper = mountPanel('r1')
    const textarea = wrapper.find('textarea')
    await textarea.setValue('@')
    // dropdown open now
    expect(wrapper.find('.absolute.bottom-full').exists()).toBe(true)

    await wrapper.setProps({ roomId: 'r2' })
    expect(wrapper.find('.absolute.bottom-full').exists()).toBe(false)
  })
})

describe('ChatPanel — IME composition input handling', () => {
  function compositionEvent(type: string) {
    return new CompositionEvent(type)
  }

  it('keeps the dropdown unfiltered while composing (no flicker), then filters after compositionend', async () => {
    const wrapper = mountPanel()
    const textarea = wrapper.find('textarea')

    // open the dropdown, both agents visible
    await textarea.setValue('@')
    expect(wrapper.find('.absolute.bottom-full').exists()).toBe(true)
    expect(wrapper.find('.absolute.bottom-full').text()).toContain('Bob')

    // start IME composition and type pinyin
    textarea.element.dispatchEvent(compositionEvent('compositionstart'))
    await textarea.setValue('@ali')

    // during composition the mention logic is skipped: query stays '',
    // dropdown still shows every agent (no flicker / premature filtering)
    let dropdown = wrapper.find('.absolute.bottom-full')
    expect(dropdown.exists()).toBe(true)
    expect(dropdown.text()).toContain('Bob')

    // composition ends → re-run the mention logic with the composed text
    textarea.element.dispatchEvent(compositionEvent('compositionend'))
    await nextTick()
    dropdown = wrapper.find('.absolute.bottom-full')
    expect(dropdown.exists()).toBe(true)
    expect(dropdown.text()).not.toContain('Bob')
    expect(dropdown.text()).toContain('Alice')
  })

  it('does not open the dropdown from input typed during composition', async () => {
    const wrapper = mountPanel()
    const textarea = wrapper.find('textarea')

    textarea.element.dispatchEvent(compositionEvent('compositionstart'))
    await textarea.setValue('@ali')
    // dropdown stays closed during composition (no flash-open)
    expect(wrapper.find('.absolute.bottom-full').exists()).toBe(false)

    // after compositionend the mention logic runs and opens it
    textarea.element.dispatchEvent(compositionEvent('compositionend'))
    await nextTick()
    const dropdown = wrapper.find('.absolute.bottom-full')
    expect(dropdown.exists()).toBe(true)
    expect(dropdown.text()).toContain('Alice')
  })
})

describe('ChatPanel — IME composition guard', () => {
  it('plain Enter sends the message (control case)', async () => {
    const wrapper = mountPanel()
    const textarea = wrapper.find('textarea')
    await textarea.setValue('hello')
    textarea.element.dispatchEvent(keydown({ key: 'Enter' }))
    await flushPromises()
    expect(api.sendMessage).toHaveBeenCalledTimes(1)
  })

  it('Enter with isComposing=true does NOT send', async () => {
    const wrapper = mountPanel()
    const textarea = wrapper.find('textarea')
    await textarea.setValue('正在输入中文')
    textarea.element.dispatchEvent(keydown({ key: 'Enter', isComposing: true }))
    await flushPromises()
    expect(api.sendMessage).not.toHaveBeenCalled()
    // input preserved (not cleared by a send)
    expect((textarea.element as HTMLTextAreaElement).value).toBe('正在输入中文')
  })

  it('Enter with keyCode 229 (Safari post-compositionend) does NOT send', async () => {
    const wrapper = mountPanel()
    const textarea = wrapper.find('textarea')
    await textarea.setValue('nihaonihao')
    textarea.element.dispatchEvent(keydown({ key: 'Enter' }, 229))
    await flushPromises()
    expect(api.sendMessage).not.toHaveBeenCalled()
  })

  describe('with mention dropdown open', () => {
    async function openMention(wrapper: ReturnType<typeof mountPanel>) {
      const textarea = wrapper.find('textarea')
      await textarea.setValue('@')
      // selectionStart defaults to end of value in jsdom
      return textarea
    }

    it('mention open: plain Enter confirms the mention (control case)', async () => {
      const wrapper = mountPanel()
      const textarea = await openMention(wrapper)
      textarea.element.dispatchEvent(keydown({ key: 'Enter' }))
      await flushPromises()
      // confirm() emits select on MentionDropdown
      const input = (textarea.element as HTMLTextAreaElement).value
      expect(input).toContain('@Alice')
    })

    it('mention open: Enter with isComposing=true does NOT confirm', async () => {
      const wrapper = mountPanel()
      const textarea = await openMention(wrapper)
      textarea.element.dispatchEvent(keydown({ key: 'Enter', isComposing: true }))
      await flushPromises()
      expect((textarea.element as HTMLTextAreaElement).value).toBe('@')
      expect(api.sendMessage).not.toHaveBeenCalled()
    })

    it('mention open: Enter with keyCode 229 does NOT confirm', async () => {
      const wrapper = mountPanel()
      const textarea = await openMention(wrapper)
      textarea.element.dispatchEvent(keydown({ key: 'Enter' }, 229))
      await flushPromises()
      expect((textarea.element as HTMLTextAreaElement).value).toBe('@')
    })

    it('mention open: Tab with isComposing=true does NOT confirm', async () => {
      const wrapper = mountPanel()
      const textarea = await openMention(wrapper)
      textarea.element.dispatchEvent(keydown({ key: 'Tab', isComposing: true }))
      await flushPromises()
      expect((textarea.element as HTMLTextAreaElement).value).toBe('@')
    })

    it('mention open: Escape with isComposing=true does NOT close the dropdown', async () => {
      const wrapper = mountPanel()
      const textarea = await openMention(wrapper)
      textarea.element.dispatchEvent(keydown({ key: 'Escape', isComposing: true }))
      await flushPromises()
      // Dropdown still open: typing another query char still filters.
      // Easiest structural check: the dropdown container still rendered.
      const dropdown = wrapper.find('.absolute.bottom-full')
      expect(dropdown.exists()).toBe(true)
    })

    it('mention open: ArrowDown with keyCode 229 does NOT move the active index', async () => {
      const wrapper = mountPanel()
      const textarea = await openMention(wrapper)
      textarea.element.dispatchEvent(keydown({ key: 'ArrowDown' }, 229))
      await flushPromises()
      const items = wrapper.findAll('[data-active]')
      expect(items[0]!.attributes('data-active')).toBe('true')
    })
  })
})
