/**
 * P2 polish batch — incremental ChatPanel tests:
 *  R1  load-earlier button (hasMoreMessages / loadingEarlier)
 *  R2  message anchor id="msg-{id}" + jumpTarget scroll jump with brief highlight
 *  R4  textarea auto-resize + emoji insertion at the caret
 *  R5  aria: role="log" + aria-live status region (never fed by stream.delta)
 *  R8  group-chat interjection notice toast
 *  R9  pending approvals pinned above the composer (global), resolved filtered by room
 */
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { setActivePinia, createPinia } from 'pinia'
import { nextTick } from 'vue'
import { createI18n } from 'vue-i18n'
import ChatPanel from '../ChatPanel.vue'
import { useRoomsStore } from '@/stores/rooms'
import { useCorpStore } from '@/stores/corp'
import type { Room, Message, Agent, ToolApproval } from '@/types'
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
    phase: 'active',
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
  corpStore.agents = [makeAgent({ id: 'a1' }), makeAgent({ id: 'a2', name: 'Bob', role: 'ceo' })]
  const i18n = createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': {} } })
  return mount(ChatPanel, { props: { roomId }, global: { plugins: [i18n] } })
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
  vi.useRealTimers()
})

// ---------------------------------------------------------------------------
// R1 — load-earlier button
// ---------------------------------------------------------------------------

describe('ChatPanel — load-earlier button (P2 R1)', () => {
  it('renders the button only when hasMoreMessages is true', async () => {
    const roomsStore = useRoomsStore()
    roomsStore.messages = [makeMessage()]
    const wrapper = mountPanel()
    expect(wrapper.find('[data-testid="load-earlier"]').exists()).toBe(false)

    roomsStore.hasMoreMessages = true
    await nextTick()
    const btn = wrapper.find('[data-testid="load-earlier"]')
    expect(btn.exists()).toBe(true)
    expect(btn.text()).toContain('加载更早')
  })

  it('clicking calls store.loadEarlierMessages(roomId)', async () => {
    const roomsStore = useRoomsStore()
    roomsStore.messages = [makeMessage()]
    const spy = vi.spyOn(roomsStore, 'loadEarlierMessages').mockResolvedValue()
    const wrapper = mountPanel()
    roomsStore.hasMoreMessages = true
    await nextTick()
    await wrapper.find('[data-testid="load-earlier"]').trigger('click')
    expect(spy).toHaveBeenCalledWith('r1')
  })

  it('shows a spinner while loadingEarlier', async () => {
    const roomsStore = useRoomsStore()
    roomsStore.messages = [makeMessage()]
    const wrapper = mountPanel()
    roomsStore.hasMoreMessages = true
    roomsStore.loadingEarlier = true
    await nextTick()
    const btn = wrapper.find('[data-testid="load-earlier"]')
    expect(btn.find('.loading').exists()).toBe(true)
    expect(btn.attributes('disabled')).toBeDefined()
  })
})

// ---------------------------------------------------------------------------
// R2 — message anchors + jumpTarget jump and highlight
// ---------------------------------------------------------------------------

describe('ChatPanel — message anchors and jump highlight (P2 R2)', () => {
  // test-setup.ts polyfills scrollIntoView as a no-op; replace it with a spy
  // for these tests and RESTORE the polyfill afterwards (deleting it would
  // break every later mount in this file — useChatScroll calls it on mount).
  const originalScrollIntoView = Element.prototype.scrollIntoView
  beforeEach(() => {
    Element.prototype.scrollIntoView = vi.fn()
  })
  afterEach(() => {
    Element.prototype.scrollIntoView = originalScrollIntoView
  })

  it('gives every message container the id="msg-{id}" anchor', () => {
    const roomsStore = useRoomsStore()
    roomsStore.messages = [makeMessage({ id: 'm1' }), makeMessage({ id: 'm2' })]
    const wrapper = mountPanel()
    expect(wrapper.find('#msg-m1').exists()).toBe(true)
    expect(wrapper.find('#msg-m2').exists()).toBe(true)
  })

  it('jumpTarget scrolls the anchor into view (auto/center) and flashes a highlight ring for ~2s', async () => {
    vi.useFakeTimers()
    const roomsStore = useRoomsStore()
    roomsStore.messages = [makeMessage({ id: 'm1' }), makeMessage({ id: 'm2' })]
    const wrapper = mountPanel()

    await wrapper.setProps({ jumpTarget: { id: 'm2', seq: 1 } })
    await vi.advanceTimersByTimeAsync(0)

    expect(Element.prototype.scrollIntoView).toHaveBeenCalledWith(
      expect.objectContaining({ behavior: 'auto', block: 'center' }),
    )
    expect(wrapper.find('#msg-m2').classes()).toContain('msg-highlight')
    expect(wrapper.find('#msg-m1').classes()).not.toContain('msg-highlight')

    await vi.advanceTimersByTimeAsync(2000)
    expect(wrapper.find('#msg-m2').classes()).not.toContain('msg-highlight')
  })

  it('a repeated jump to the same message re-triggers the highlight', async () => {
    vi.useFakeTimers()
    const roomsStore = useRoomsStore()
    roomsStore.messages = [makeMessage({ id: 'm1' })]
    const wrapper = mountPanel()

    await wrapper.setProps({ jumpTarget: { id: 'm1', seq: 1 } })
    await vi.advanceTimersByTimeAsync(0)
    await vi.advanceTimersByTimeAsync(2000)
    expect(wrapper.find('#msg-m1').classes()).not.toContain('msg-highlight')

    await wrapper.setProps({ jumpTarget: { id: 'm1', seq: 2 } })
    await vi.advanceTimersByTimeAsync(0)
    expect(wrapper.find('#msg-m1').classes()).toContain('msg-highlight')
  })
})

// ---------------------------------------------------------------------------
// R4 — textarea auto-resize + emoji insertion at the caret
// ---------------------------------------------------------------------------

describe('ChatPanel — textarea auto-resize (P2 R4)', () => {
  function mockScrollHeight(el: HTMLTextAreaElement, value: number) {
    Object.defineProperty(el, 'scrollHeight', { configurable: true, get: () => value })
  }

  it('grows with content (height = scrollHeight) and resets to auto first', async () => {
    const wrapper = mountPanel()
    const textarea = wrapper.find('textarea')
    const el = textarea.element as HTMLTextAreaElement
    mockScrollHeight(el, 88)

    await textarea.setValue('第一行\n第二行')
    expect(el.style.height).toBe('88px')
  })

  it('caps the height at 140px', async () => {
    const wrapper = mountPanel()
    const textarea = wrapper.find('textarea')
    const el = textarea.element as HTMLTextAreaElement
    mockScrollHeight(el, 999)

    await textarea.setValue('好长好长的内容\n'.repeat(30))
    expect(el.style.height).toBe('140px')
  })

  it('restores the height on unmount', async () => {
    const wrapper = mountPanel()
    const textarea = wrapper.find('textarea')
    const el = textarea.element as HTMLTextAreaElement
    mockScrollHeight(el, 88)
    await textarea.setValue('两行\n内容')
    expect(el.style.height).toBe('88px')

    wrapper.unmount()
    expect(el.style.height).toBe('')
  })
})

describe('ChatPanel — emoji insertion at the caret (P2 R4)', () => {
  it('inserts the emoji at the caret and restores the caret after the emoji', async () => {
    const wrapper = mountPanel()
    const textarea = wrapper.find('textarea')
    const el = textarea.element as HTMLTextAreaElement

    await textarea.setValue('ab')
    el.setSelectionRange(1, 1)

    // open the picker and pick the first emoji of the default "frequently used" category (→ 👍)
    await wrapper.find('button[title="表情"]').trigger('click')
    await wrapper.find('.absolute.bottom-10 .grid button').trigger('click')
    await nextTick()

    expect(el.value).toBe('a👍b')
    expect(el.selectionStart).toBe('a👍'.length)
    expect(el.selectionEnd).toBe('a👍'.length)
  })
})

// ---------------------------------------------------------------------------
// R5 — aria
// ---------------------------------------------------------------------------

describe('ChatPanel — aria accessibility (P2 R5)', () => {
  it('marks the messages area as role="log" and renders a polite aria-live status region', () => {
    const wrapper = mountPanel()
    const container = wrapper.find('[data-testid="messages-container"]')
    expect(container.attributes('role')).toBe('log')
    const live = wrapper.find('[aria-live="polite"]')
    expect(live.exists()).toBe(true)
    expect(live.classes()).toContain('sr-only')
  })

  it('announces a whole agent message with the "{agent} replied" status', async () => {
    const roomsStore = useRoomsStore()
    roomsStore.messages = [makeMessage()]
    const wrapper = mountPanel()
    roomsStore.messages.push(makeMessage({ id: 'm2', sender_id: 'a1' }))
    await nextTick()
    expect(wrapper.find('[aria-live="polite"]').text()).toBe('Alice 回复了')
  })

  it('announces the user own send briefly', async () => {
    const roomsStore = useRoomsStore()
    roomsStore.messages = []
    const wrapper = mountPanel()
    roomsStore.messages.push(makeMessage({ id: 'm1', sender_id: 'user', content: '我发的' }))
    await nextTick()
    expect(wrapper.find('[aria-live="polite"]').text()).toBe('消息已发送')
  })

  it('NEVER updates the status text from stream.delta token flow', async () => {
    const roomsStore = useRoomsStore()
    roomsStore.messages = [makeMessage()]
    const wrapper = mountPanel()
    const before = wrapper.find('[aria-live="polite"]').text()

    roomsStore.streamingMessages.set('ms1', {
      agentId: 'a1', roomId: 'r1', content: 'tok', thinking: '', status: 'streaming',
    })
    await nextTick()
    expect(wrapper.find('[aria-live="polite"]').text()).toBe(before)

    roomsStore.streamingMessages.set('ms1', {
      agentId: 'a1', roomId: 'r1', content: 'token stream grows', thinking: '', status: 'streaming',
    })
    await nextTick()
    expect(wrapper.find('[aria-live="polite"]').text()).toBe(before)
  })

  it('announces "reply complete" when a streaming entry ends', async () => {
    const roomsStore = useRoomsStore()
    roomsStore.messages = [makeMessage()]
    const wrapper = mountPanel()
    roomsStore.streamingMessages.set('ms1', {
      agentId: 'a1', roomId: 'r1', content: '部分内容', thinking: '', status: 'streaming',
    })
    await nextTick()

    roomsStore.streamingMessages.delete('ms1')
    await nextTick()
    expect(wrapper.find('[aria-live="polite"]').text()).toBe('回复完成')
  })
})

// ---------------------------------------------------------------------------
// R8 — interjection notice
// ---------------------------------------------------------------------------

describe('ChatPanel — interjection notice (P2 R8)', () => {
  async function sendFromPanel(wrapper: ReturnType<typeof mountPanel>) {
    const textarea = wrapper.find('textarea')
    await textarea.setValue('插一句')
    textarea.element.dispatchEvent(
      new KeyboardEvent('keydown', { key: 'Enter', bubbles: true, cancelable: true }),
    )
    await flushPromises()
  }

  it('group chat + agent thinking → info toast about the interjection', async () => {
    const roomsStore = useRoomsStore()
    roomsStore.thinkingByRoom.set('r1', new Set(['a1']))
    const { useToastStore } = await import('@/stores/toast')
    const toastStore = useToastStore()

    const wrapper = mountPanel()
    await sendFromPanel(wrapper)

    expect(toastStore.toasts).toHaveLength(1)
    expect(toastStore.toasts[0]!.type).toBe('info')
    expect(toastStore.toasts[0]!.message).toBe('消息已发送，已插入当前讨论')
  })

  it('group chat + agent streaming → info toast', async () => {
    const roomsStore = useRoomsStore()
    roomsStore.streamingMessages.set('ms1', {
      agentId: 'a1', roomId: 'r1', content: 'x', thinking: '', status: 'streaming',
    })
    const { useToastStore } = await import('@/stores/toast')
    const toastStore = useToastStore()

    const wrapper = mountPanel()
    await sendFromPanel(wrapper)
    expect(toastStore.toasts).toHaveLength(1)
    expect(toastStore.toasts[0]!.message).toBe('消息已发送，已插入当前讨论')
  })

  it('no toast in a group chat when no agent is active', async () => {
    const { useToastStore } = await import('@/stores/toast')
    const toastStore = useToastStore()
    const wrapper = mountPanel()
    await sendFromPanel(wrapper)
    expect(toastStore.toasts).toHaveLength(0)
  })

  it('no toast in a direct chat even when an agent is active', async () => {
    const roomsStore = useRoomsStore()
    const { useToastStore } = await import('@/stores/toast')
    const toastStore = useToastStore()

    const i18n = createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': {} } })
    roomsStore.currentRoom = makeRoom({ id: 'r1', room_type: 'direct', purpose: 'direct:a1' })
    roomsStore.members = [{ agent_id: 'a1', joined_at: '' }]
    roomsStore.thinkingByRoom.set('r1', new Set(['a1']))
    const wrapper = mount(ChatPanel, { props: { roomId: 'r1' }, global: { plugins: [i18n] } })
    await sendFromPanel(wrapper)
    expect(toastStore.toasts).toHaveLength(0)
  })
})

// ---------------------------------------------------------------------------
// R9 — approval card filtering
// ---------------------------------------------------------------------------

describe('ChatPanel — approval card filtering enhancements (P2 R9)', () => {
  function makeApproval(overrides: Partial<ToolApproval> = {}): ToolApproval {
    return {
      id: 'ap1',
      agent_id: 'a-out',
      agent_name: 'Outsider',
      tool_name: 'Bash',
      input: {},
      created_at: '2026-01-01T00:00:00Z',
      ...overrides,
    }
  }

  it('shows a pending approval whose room_id matches the current room (agent not a member)', async () => {
    const roomsStore = useRoomsStore()
    roomsStore.pendingApprovals.set('ap1', makeApproval({ room_id: 'r1' }))
    const wrapper = mountPanel()
    expect(wrapper.text()).toContain('Outsider')
  })

  it('shows a pending approval raised in another room, with a room label', async () => {
    const roomsStore = useRoomsStore()
    roomsStore.pendingApprovals.set(
      'ap1',
      makeApproval({ room_id: 'r2', agent_id: 'a1', agent_name: 'Alice' }),
    )
    const wrapper = mountPanel()
    const pinned = wrapper.find('[data-testid="pending-approvals"]')
    expect(pinned.exists()).toBe(true)
    expect(pinned.text()).toContain('Alice')
    expect(pinned.text()).toContain('r2')
    // The allow/deny buttons must be reachable even though room_id differs.
    expect(pinned.findAll('button')).toHaveLength(4)
  })

  it('shows every pending approval in the pinned area regardless of membership', async () => {
    const roomsStore = useRoomsStore()
    roomsStore.pendingApprovals.set(
      'ap1',
      makeApproval({ agent_id: 'a1', agent_name: 'AliceMember' }),
    )
    const wrapper = mountPanel()
    const pinned = wrapper.find('[data-testid="pending-approvals"]')
    expect(pinned.text()).toContain('AliceMember')

    roomsStore.pendingApprovals.clear()
    roomsStore.pendingApprovals.set('ap2', makeApproval({ agent_id: 'a-out', agent_name: 'StrangerNoRoom' }))
    await nextTick()
    expect(wrapper.find('[data-testid="pending-approvals"]').text()).toContain('StrangerNoRoom')
  })

  it('renders an invite ask card with four decision buttons and resolves on click', async () => {
    const roomsStore = useRoomsStore()
    vi.mocked(api.resolveToolApproval).mockResolvedValue({ ok: true })
    roomsStore.pendingApprovals.set('ap-invite', makeApproval({
      id: 'ap-invite',
      tool_name: 'corpit_invite_agent',
      room_id: 'r2',
      input: {
        requested_by: 'Alice',
        target: 'Bob Wu',
        target_role: 'Architect',
        room_name: 'Engineering',
        reason: 'need a reviewer',
      },
    }))
    const wrapper = mountPanel()
    const pinned = wrapper.find('[data-testid="pending-approvals"]')
    expect(pinned.exists()).toBe(true)
    const buttons = pinned.findAll('button')
    expect(buttons).toHaveLength(4)
    await buttons[0]!.trigger('click')
    await flushPromises()
    expect(api.resolveToolApproval).toHaveBeenCalledWith('ap-invite', 'allow')
    expect(roomsStore.pendingApprovals.has('ap-invite')).toBe(false)
  })

  it('applies the same room-first rule to resolved approvals', async () => {
    const roomsStore = useRoomsStore()
    const approval = makeApproval({ room_id: 'r2', agent_id: 'a1', agent_name: 'AliceOtherRoom' })
    roomsStore.resolvedApprovals.set('ap1', { decision: 'allow', agentId: 'a1', approval })
    const wrapper = mountPanel()
    expect(wrapper.text()).not.toContain('AliceOtherRoom')

    roomsStore.resolvedApprovals.clear()
    const local = makeApproval({ room_id: 'r1', agent_id: 'a-out', agent_name: 'RemoteInRoom' })
    roomsStore.resolvedApprovals.set('ap2', { decision: 'deny', agentId: 'a-out', approval: local })
    await nextTick()
    expect(wrapper.text()).toContain('RemoteInRoom')
  })
})
