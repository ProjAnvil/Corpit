/**
 * P2 — ChatView:
 *  R2  search result click jump (already loaded → jump; not loaded → loop
 *      loadEarlierMessages up to 5 pages; still missing → info toast) +
 *      <mark> highlight of matched snippets
 *  R6  orchestration mode badge next to the member count in the group header
 *      (hidden when the field is missing)
 *  R7  room switch keeps content + 2px top progress bar (first entry still
 *      shows the full-screen spinner)
 */
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { mount, flushPromises, type VueWrapper } from '@vue/test-utils'
import { setActivePinia, createPinia } from 'pinia'
import { nextTick } from 'vue'
import { createI18n } from 'vue-i18n'
import ChatView from '../ChatView.vue'
import ChatPanel from '@/components/ChatPanel.vue'
import { useRoomsStore } from '@/stores/rooms'
import { useCorpStore } from '@/stores/corp'
import type { Message, Room } from '@/types'
import * as api from '@/api/client'

vi.mock('vue-router', () => ({
  useRoute: () => ({ params: { id: 'r1' } }),
  // RoomLiveBar (rendered by ChatView) navigates to /tasks via useRouter
  useRouter: () => ({ push: vi.fn() }),
}))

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
    name: '产品讨论群',
    room_type: 'group',
    phase: 'active',
    status: 'active',
    created_by: 'user',
    created_at: '2026-01-01T00:00:00Z',
    orchestration_mode: 'freeform',
    ...overrides,
  }
}

function makeMessage(overrides: Partial<Message> = {}): Message {
  return {
    id: 'm1',
    room_id: 'r1',
    sender_id: 'a1',
    type: 'text',
    content: 'hello world',
    created_at: new Date(Date.now() - 60_000).toISOString(),
    ...overrides,
  }
}

async function mountView(room: Room = makeRoom()) {
  const roomsStore = useRoomsStore()
  const corpStore = useCorpStore()
  corpStore.agents = [
    { id: 'a1', name: 'Alice', role: 'engineer', level: '', dept_id: '', provider: '', model: '', status: 'idle', created_at: '' },
    { id: 'a2', name: 'Bob', role: 'ceo', level: '', dept_id: '', provider: '', model: '', status: 'idle', created_at: '' },
  ]
  vi.mocked(api.getRoom).mockResolvedValue(room as never)
  vi.mocked(api.listRoomMembers).mockResolvedValue({
    members: [{ agent_id: 'a1', joined_at: '' }, { agent_id: 'a2', joined_at: '' }],
  } as never)
  vi.mocked(api.markRoomRead).mockResolvedValue({ ok: true } as never)
  const i18n = createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': {} } })
  const wrapper = mount(ChatView, { global: { plugins: [i18n] } })
  await flushPromises()
  return { wrapper, roomsStore }
}

/** Open search, type the query and press Enter, yielding the result list. */
async function runSearch(wrapper: VueWrapper, query: string) {
  await wrapper.find('button[title="搜索消息"]').trigger('click')
  const input = wrapper.find('input[placeholder="搜索消息内容..."]')
  await input.setValue(query)
  await input.trigger('keydown.enter')
  await flushPromises()
}

beforeEach(() => {
  setActivePinia(createPinia())
  localStorage.clear()
})

afterEach(() => {
  vi.clearAllMocks()
})

// ---------------------------------------------------------------------------
// R2 — search click jump + highlight
// ---------------------------------------------------------------------------

describe('ChatView — search click jump (P2 R2)', () => {
  const originalScrollIntoView = Element.prototype.scrollIntoView
  beforeEach(() => {
    Element.prototype.scrollIntoView = vi.fn()
  })
  afterEach(() => {
    Element.prototype.scrollIntoView = originalScrollIntoView
  })

  it('clicking a loaded result passes a jumpTarget to ChatPanel which scrolls to the anchor', async () => {
    vi.mocked(api.listMessages).mockResolvedValue({
      items: [makeMessage({ id: 'm1', content: 'hello world' }), makeMessage({ id: 'm2' })],
      has_more: false,
    } as never)
    vi.mocked(api.searchMessages).mockResolvedValue({
      messages: [makeMessage({ id: 'm1', content: 'hello world' })],
    } as never)
    const { wrapper } = await mountView()

    await runSearch(wrapper, 'hello')
    const item = wrapper.find('[data-testid="search-result"]')
    expect(item.exists()).toBe(true)
    await item.trigger('click')
    await nextTick()

    const panel = wrapper.getComponent(ChatPanel)
    expect(panel.props('jumpTarget')).toEqual({ id: 'm1', seq: 1 })
    expect(Element.prototype.scrollIntoView).toHaveBeenCalledWith(
      expect.objectContaining({ behavior: 'auto', block: 'center' }),
    )
  })

  it('clicking again (same message) produces a new seq so the highlight re-triggers', async () => {
    vi.mocked(api.listMessages).mockResolvedValue({
      items: [makeMessage({ id: 'm1' })],
      has_more: false,
    } as never)
    vi.mocked(api.searchMessages).mockResolvedValue({
      messages: [makeMessage({ id: 'm1' })],
    } as never)
    const { wrapper } = await mountView()

    await runSearch(wrapper, 'hello')
    const item = wrapper.find('[data-testid="search-result"]')
    await item.trigger('click')
    await nextTick()
    await item.trigger('click')
    await nextTick()

    expect(wrapper.getComponent(ChatPanel).props('jumpTarget')).toEqual({ id: 'm1', seq: 2 })
  })

  it('loads earlier pages (up to 5) until the target appears, then jumps', async () => {
    const early = (i: number) =>
      makeMessage({ id: `e${i}`, created_at: new Date(Date.now() - (100 + i) * 60_000).toISOString() })
    vi.mocked(api.listMessages)
      .mockResolvedValueOnce({ items: [makeMessage({ id: 'm1' })], has_more: true } as never) // selectRoom
      .mockResolvedValueOnce({ items: [early(1)], has_more: true } as never) // earlier page 1
      .mockResolvedValueOnce({ items: [early(2), makeMessage({ id: 'm0', created_at: new Date(Date.now() - 200 * 60_000).toISOString() })], has_more: false } as never) // earlier page 2 contains the target
    vi.mocked(api.searchMessages).mockResolvedValue({
      messages: [makeMessage({ id: 'm0', created_at: new Date(Date.now() - 200 * 60_000).toISOString() })],
    } as never)
    const { wrapper, roomsStore } = await mountView()

    await runSearch(wrapper, 'm0')
    await wrapper.find('[data-testid="search-result"]').trigger('click')
    await flushPromises()

    // The target has been prepended into the list
    expect(roomsStore.messages.some((m) => m.id === 'm0')).toBe(true)
    expect(wrapper.getComponent(ChatPanel).props('jumpTarget')).toEqual({ id: 'm0', seq: 1 })
    // No "could not locate" toast
    const { useToastStore } = await import('@/stores/toast')
    expect(useToastStore().toasts).toHaveLength(0)
  })

  it('gives up after 5 earlier pages and shows an info toast', async () => {
    const { useToastStore } = await import('@/stores/toast')
    vi.mocked(api.listMessages).mockImplementation(async (_r: string, _cursor?: string, _limit?: number, before?: string) => {
      // selectRoom (no before) returns the current page; each "earlier" call
      // with before returns a page of brand-new earlier messages (progress) but
      // never includes the target m9.
      if (!before) return { items: [makeMessage({ id: 'm1' })], has_more: true } as never
      const i = Number(before.replace('e', '')) || 0
      return {
        items: [makeMessage({ id: `e${i + 1}`, created_at: new Date(Date.now() - (1000 + i) * 60_000).toISOString() })],
        has_more: true,
      } as never
    })
    vi.mocked(api.searchMessages).mockResolvedValue({
      messages: [makeMessage({ id: 'm9' })],
    } as never)
    const { wrapper } = await mountView()

    await runSearch(wrapper, 'm9')
    await wrapper.find('[data-testid="search-result"]').trigger('click')
    await flushPromises()

    // Capped at 5 pages
    const beforeCalls = vi.mocked(api.listMessages).mock.calls.filter((c) => c[3])
    expect(beforeCalls.length).toBeLessThanOrEqual(5)
    const toastStore = useToastStore()
    expect(toastStore.toasts).toHaveLength(1)
    expect(toastStore.toasts[0]!.type).toBe('info')
    expect(toastStore.toasts[0]!.message).toBe('消息较早，未能定位')
  })

  it('stops early when an earlier page is empty (has_more=false, nothing earlier)', async () => {
    const { useToastStore } = await import('@/stores/toast')
    let beforeCalls = 0
    vi.mocked(api.listMessages).mockImplementation(async (_r: string, _cursor?: string, _limit?: number, before?: string) => {
      if (!before) return { items: [makeMessage({ id: 'm1' })], has_more: true } as never
      beforeCalls++
      // before contract: an empty earlier page with has_more=false → no earlier messages remain
      return { items: [], has_more: false } as never
    })
    vi.mocked(api.searchMessages).mockResolvedValue({
      messages: [makeMessage({ id: 'm9' })],
    } as never)
    const { wrapper } = await mountView()

    await runSearch(wrapper, 'm9')
    await wrapper.find('[data-testid="search-result"]').trigger('click')
    await flushPromises()

    expect(beforeCalls).toBe(1) // stops on no progress instead of spinning 5 times
    const toastStore = useToastStore()
    expect(toastStore.toasts[0]!.message).toBe('消息较早，未能定位')
  })

  it('renders the matched fragment inside <mark>', async () => {
    vi.mocked(api.listMessages).mockResolvedValue({
      items: [makeMessage({ id: 'm1', content: '前缀 world 后缀' })],
      has_more: false,
    } as never)
    vi.mocked(api.searchMessages).mockResolvedValue({
      messages: [makeMessage({ id: 'm1', content: '前缀 world 后缀' })],
    } as never)
    const { wrapper } = await mountView()

    await runSearch(wrapper, 'world')
    const item = wrapper.find('[data-testid="search-result"]')
    expect(item.find('mark').exists()).toBe(true)
    expect(item.find('mark').text()).toBe('world')
  })
})

// ---------------------------------------------------------------------------
// R6 — orchestration mode badge
// ---------------------------------------------------------------------------

describe('ChatView — orchestration mode badge in the group header (P2 R6)', () => {
  it('shows the orchestration mode badge next to the member count in group chats', async () => {
    vi.mocked(api.listMessages).mockResolvedValue({ items: [], has_more: false } as never)
    const { wrapper } = await mountView(makeRoom({ orchestration_mode: 'sequential' }))

    expect(wrapper.text()).toContain('2 位成员')
    const badge = wrapper.find('[data-testid="orchestration-badge"]')
    expect(badge.exists()).toBe(true)
    expect(badge.text()).toContain('严格链式')
  })

  it('hides the badge when the room has no orchestration_mode (legacy payload)', async () => {
    vi.mocked(api.listMessages).mockResolvedValue({ items: [], has_more: false } as never)
    // A legacy backend payload may lack orchestration_mode — rest destructuring
    // actually removes the key at runtime
    const { orchestration_mode: _omitted, ...legacyRoom } = makeRoom()
    const { wrapper } = await mountView(legacyRoom as unknown as Room)

    expect(wrapper.find('[data-testid="orchestration-badge"]').exists()).toBe(false)
  })

  it('shows the raw mode string for unknown modes (fallback)', async () => {
    vi.mocked(api.listMessages).mockResolvedValue({ items: [], has_more: false } as never)
    const { wrapper } = await mountView(
      makeRoom({ orchestration_mode: 'turbo' as Room['orchestration_mode'] }),
    )

    const badge = wrapper.find('[data-testid="orchestration-badge"]')
    expect(badge.exists()).toBe(true)
    expect(badge.text()).toContain('turbo')
  })
})

// ---------------------------------------------------------------------------
// R7 — room switch without white flash: keep content + top progress bar
// ---------------------------------------------------------------------------

describe('ChatView — room switch keeps content + top progress bar (P2 R7)', () => {
  it('keeps the rendered room and shows a 2px top progress bar while switching', async () => {
    vi.mocked(api.listMessages).mockResolvedValue({ items: [], has_more: false } as never)
    const { wrapper, roomsStore } = await mountView()
    expect(wrapper.text()).toContain('产品讨论群')

    // Room switch starts: loading=true but currentRoom is still set → content kept + progress bar
    roomsStore.loading = true
    await nextTick()

    expect(wrapper.text()).toContain('产品讨论群') // content not unmounted
    expect(wrapper.find('[data-testid="room-loading-bar"]').exists()).toBe(true)
    // The full-screen spinner no longer appears
    expect(wrapper.find('.loading-spinner.loading-lg').exists()).toBe(false)

    roomsStore.loading = false
    await nextTick()
    expect(wrapper.find('[data-testid="room-loading-bar"]').exists()).toBe(false)
  })

  it('still shows the full-screen spinner on first entry (no current room)', async () => {
    const roomsStore = useRoomsStore()
    const corpStore = useCorpStore()
    corpStore.agents = []
    // getRoom never resolves → loading stays true, currentRoom stays null
    vi.mocked(api.getRoom).mockImplementation(() => new Promise(() => {}) as never)
    const i18n = createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': {} } })
    const wrapper = mount(ChatView, { global: { plugins: [i18n] } })
    await nextTick()

    expect(roomsStore.loading).toBe(true)
    expect(roomsStore.currentRoom).toBeNull()
    expect(wrapper.find('.loading-spinner.loading-lg').exists()).toBe(true)
    expect(wrapper.find('[data-testid="room-loading-bar"]').exists()).toBe(false)
  })
})
