import { describe, it, expect, vi, beforeEach } from 'vitest'
import { mount, flushPromises, type VueWrapper } from '@vue/test-utils'
import { nextTick } from 'vue'
import { setActivePinia, createPinia } from 'pinia'
import { createRouter, createMemoryHistory, type Router } from 'vue-router'
import AppSidebar from '../AppSidebar.vue'
import MembersPanel from '../MembersPanel.vue'
import { useCorpStore } from '@/stores/corp'
import { useRoomsStore } from '@/stores/rooms'
import { useToastStore } from '@/stores/toast'
import type { Room, Agent, ToolApproval, StreamingEntry } from '@/types'

vi.mock('@/api/client', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/api/client')>()
  // Anything this test does not stub explicitly becomes a vi.fn() instead
  // of the real client: a missed stub then fails loudly rather than
  // firing a real request that the store may swallow.
  const auto = Object.fromEntries(Object.keys(actual).map((k) => [k, vi.fn()]))
  return {
    ...auto,

    getCorp: vi.fn(),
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
    connectSSE: vi.fn(),
    resolveToolApproval: vi.fn(),
    listPendingApprovals: vi.fn(),

  }
})

import { archiveRoom as apiArchiveRoom } from '@/api/client'
const mockArchiveRoom = vi.mocked(apiArchiveRoom)

function makeAgent(id: string, name: string): Agent {
  return {
    id,
    name,
    role: '工程师',
    level: 'IC',
    dept_id: 'd1',
    provider: 'claude',
    model: 'sonnet',
    status: 'idle',
    created_at: '2026-09-01T00:00:00Z',
  }
}

function makeRoom(overrides: Partial<Room> = {}): Room {
  return {
    id: 'r1',
    name: '项目讨论组',
    purpose: '',
    room_type: 'group',
    status: 'active',
    created_by: 'user',
    created_at: '2026-09-01T00:00:00Z',
    unread_count: 0,
    orchestration_mode: 'freeform',
    ...overrides,
  }
}

function makeApproval(overrides: Partial<ToolApproval> = {}): ToolApproval {
  return {
    id: 'appr-1',
    agent_id: 'a1',
    agent_name: 'Alice',
    tool_name: 'Bash',
    input: {},
    created_at: '2026-09-29T00:00:00Z',
    ...overrides,
  }
}

function makeEntry(overrides: Partial<StreamingEntry> = {}): StreamingEntry {
  return {
    agentId: 'a1',
    roomId: 'r1',
    content: '',
    thinking: '',
    status: 'streaming',
    ...overrides,
  }
}

function makeRouter(): Router {
  return createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/', component: { template: '<div />' } },
      { path: '/chat/:id', component: { template: '<div />' } },
      { path: '/agents', component: { template: '<div />' } },
      { path: '/agents/:id', component: { template: '<div />' } },
    ],
  })
}

async function mountSidebar(): Promise<VueWrapper> {
  const router = makeRouter()
  router.push('/')
  await router.isReady()
  const wrapper = mount(AppSidebar, { global: { plugins: [router] } })
  await flushPromises()
  return wrapper
}

async function mountSidebarAt(path: string): Promise<VueWrapper> {
  const router = makeRouter()
  await router.push(path)
  await router.isReady()
  const wrapper = mount(AppSidebar, { global: { plugins: [router] } })
  await flushPromises()
  return wrapper
}

/** Find the sidebar room row whose text contains the given label. Group rows
 * are div[role=button] (they embed a delete button; nesting button in button
 * is invalid), while DM rows remain plain buttons. */
function rowButton(wrapper: VueWrapper, label: string) {
  return [...wrapper.findAll('[role="button"]'), ...wrapper.findAll('button')].find((b) =>
    b.text().includes(label),
  )
}

describe('AppSidebar — room attention indicators', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    const corpStore = useCorpStore()
    corpStore.agents = [makeAgent('a1', 'Alice'), makeAgent('a2', 'Bob')]
    vi.clearAllMocks()
  })

  it('renders a red pending dot on the group room with an attributed approval', async () => {
    const roomsStore = useRoomsStore()
    roomsStore.rooms = [makeRoom(), makeRoom({ id: 'r2', name: '安静房间' })]
    roomsStore.pendingApprovals.set('appr-1', makeApproval({ room_id: 'r1' }))
    const wrapper = await mountSidebar()

    const busy = rowButton(wrapper, '项目讨论组')!
    expect(busy).toBeTruthy()
    const dot = busy.find('[data-testid="attention-pending"]')
    expect(dot.exists()).toBe(true)
    expect(dot.classes()).toContain('bg-error')

    const quiet = rowButton(wrapper, '安静房间')!
    expect(quiet.find('[data-testid="attention-pending"]').exists()).toBe(false)
  })

  it('renders a warning icon when the room has failed streaming entries', async () => {
    const roomsStore = useRoomsStore()
    roomsStore.rooms = [makeRoom()]
    roomsStore.streamingMessages.set('m1', makeEntry({ roomId: 'r1', status: 'failed' }))
    const wrapper = await mountSidebar()

    const warning = rowButton(wrapper, '项目讨论组')!.find('[data-testid="attention-failures"]')
    expect(warning.exists()).toBe(true)
    expect(warning.classes()).toContain('badge-warning')
    expect(warning.find('svg').exists()).toBe(true)
  })

  it('renders a tiny spinner when the room has thinking/streaming agents', async () => {
    const roomsStore = useRoomsStore()
    roomsStore.rooms = [makeRoom()]
    roomsStore.thinkingByRoom.set('r1', new Set(['a1']))
    const wrapper = await mountSidebar()

    const spinner = rowButton(wrapper, '项目讨论组')!.find('[data-testid="attention-active"]')
    expect(spinner.exists()).toBe(true)
    expect(spinner.classes()).toContain('loading')
  })

  it('shows only the pending dot when pending, failures and active coexist (priority)', async () => {
    const roomsStore = useRoomsStore()
    roomsStore.rooms = [makeRoom()]
    roomsStore.pendingApprovals.set('appr-1', makeApproval({ room_id: 'r1' }))
    roomsStore.streamingMessages.set('m1', makeEntry({ roomId: 'r1', status: 'failed' }))
    roomsStore.thinkingByRoom.set('r1', new Set(['a1']))
    const wrapper = await mountSidebar()

    const btn = rowButton(wrapper, '项目讨论组')!
    expect(btn.find('[data-testid="attention-pending"]').exists()).toBe(true)
    expect(btn.find('[data-testid="attention-failures"]').exists()).toBe(false)
    expect(btn.find('[data-testid="attention-active"]').exists()).toBe(false)
  })

  it('shows the pending dot on a direct-chat agent row (attribution via thinking)', async () => {
    const roomsStore = useRoomsStore()
    roomsStore.rooms = [
      makeRoom({ id: 'd1', name: '', room_type: 'direct', purpose: 'direct:a1' }),
    ]
    // Approval without room_id: agent a1 is thinking in d1 → attributed to d1
    roomsStore.pendingApprovals.set('appr-1', makeApproval({ agent_id: 'a1', room_id: undefined }))
    roomsStore.thinkingByRoom.set('d1', new Set(['a1']))
    const wrapper = await mountSidebar()

    const alice = rowButton(wrapper, 'Alice')!
    expect(alice).toBeTruthy()
    expect(alice.find('[data-testid="attention-pending"]').exists()).toBe(true)
    expect(rowButton(wrapper, 'Bob')!.find('[data-testid="attention-pending"]').exists()).toBe(false)
  })

  it('updates indicators reactively when store state changes after mount', async () => {
    const roomsStore = useRoomsStore()
    roomsStore.rooms = [makeRoom()]
    const wrapper = await mountSidebar()

    const btn = rowButton(wrapper, '项目讨论组')!
    expect(btn.find('[data-testid="attention-active"]').exists()).toBe(false)
    roomsStore.thinkingByRoom.set('r1', new Set(['a2']))
    await nextTick()
    expect(btn.find('[data-testid="attention-active"]').exists()).toBe(true)
  })
})

describe('AppSidebar — non-current-room approval toasts', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    const corpStore = useCorpStore()
    corpStore.agents = [makeAgent('a1', 'Alice'), makeAgent('a2', 'Bob')]
    vi.clearAllMocks()
  })

  it('toasts (info) when a new approval lands in a non-current room', async () => {
    const roomsStore = useRoomsStore()
    roomsStore.rooms = [makeRoom()]
    await mountSidebar()

    roomsStore.pendingApprovals.set(
      'appr-1',
      makeApproval({ room_id: 'r1', agent_name: 'Alice', tool_name: 'Bash' }),
    )
    await nextTick()

    const toast = useToastStore()
    expect(toast.toasts).toHaveLength(1)
    expect(toast.toasts[0]!.message).toBe('Alice 请求批准使用 Bash')
    expect(toast.toasts[0]!.type).toBe('info')
  })

  it('falls back to corp store agent name when approval.agent_name is empty', async () => {
    const roomsStore = useRoomsStore()
    roomsStore.rooms = [makeRoom()]
    await mountSidebar()

    roomsStore.pendingApprovals.set(
      'appr-2',
      makeApproval({ id: 'appr-2', agent_id: 'a2', agent_name: '', room_id: 'r1' }),
    )
    await nextTick()

    expect(useToastStore().toasts[0]!.message).toBe('Bob 请求批准使用 Bash')
  })

  it('does not toast when the approval belongs to the current room', async () => {
    const roomsStore = useRoomsStore()
    roomsStore.rooms = [makeRoom()]
    await mountSidebar()
    roomsStore.currentRoom = roomsStore.rooms[0]!

    roomsStore.pendingApprovals.set('appr-1', makeApproval({ room_id: 'r1' }))
    await nextTick()

    expect(useToastStore().toasts).toHaveLength(0)
  })

  it('toasts only once per approval id (re-add after resolve does not re-toast)', async () => {
    const roomsStore = useRoomsStore()
    roomsStore.rooms = [makeRoom()]
    await mountSidebar()

    const approval = makeApproval({ room_id: 'r1' })
    roomsStore.pendingApprovals.set('appr-1', approval)
    await nextTick()
    expect(useToastStore().toasts).toHaveLength(1)

    // After an approval is resolved and removed, the same id reappearing in
    // pendingApprovals (e.g. an SSE race) → no more toasts
    roomsStore.pendingApprovals.delete('appr-1')
    await nextTick()
    roomsStore.pendingApprovals.set('appr-1', approval)
    await nextTick()
    expect(useToastStore().toasts).toHaveLength(1)
  })

  it('does not toast for an approval id that already sits in resolvedApprovals', async () => {
    const roomsStore = useRoomsStore()
    roomsStore.rooms = [makeRoom()]
    await mountSidebar()

    const approval = makeApproval({ room_id: 'r1' })
    roomsStore.resolvedApprovals.set('appr-1', { decision: 'allow', agentId: 'a1', approval })
    roomsStore.pendingApprovals.set('appr-1', approval)
    await nextTick()

    expect(useToastStore().toasts).toHaveLength(0)
  })

  it('does not toast for approvals that already existed at mount time', async () => {
    const roomsStore = useRoomsStore()
    roomsStore.rooms = [makeRoom()]
    roomsStore.pendingApprovals.set('appr-old', makeApproval({ id: 'appr-old', room_id: 'r1' }))
    await mountSidebar()

    expect(useToastStore().toasts).toHaveLength(0)
  })
})

describe('AppSidebar — group deletion confirm modal', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    const corpStore = useCorpStore()
    corpStore.agents = [makeAgent('a1', 'Alice')]
    vi.clearAllMocks()
  })

  async function openDeleteModal() {
    const roomsStore = useRoomsStore()
    roomsStore.rooms = [makeRoom(), makeRoom({ id: 'r2', name: '另一个群' })]
    const wrapper = await mountSidebar()
    const trash = wrapper.findAll('button').find((b) => b.attributes('title') === '删除群聊')!
    expect(trash).toBeTruthy()
    await trash.trigger('click')
    return { wrapper, roomsStore }
  }

  it('opens a daisyUI modal instead of the native confirm()', async () => {
    const confirmSpy = vi.spyOn(window, 'confirm').mockReturnValue(true)
    const { wrapper } = await openDeleteModal()

    expect(confirmSpy).not.toHaveBeenCalled()
    expect(wrapper.find('dialog.modal').exists()).toBe(true)
    expect(wrapper.text()).toContain('删除群聊')
    expect(wrapper.text()).toContain('将删除该群聊及其全部历史消息，此操作不可恢复。')
    // Cancel / delete (error-colored) buttons
    const cancelBtn = wrapper.findAll('button').find((b) => b.text() === '取消')
    const deleteBtn = wrapper.findAll('button').find((b) => b.text() === '删除')
    expect(cancelBtn).toBeTruthy()
    expect(deleteBtn).toBeTruthy()
    expect(deleteBtn!.classes()).toContain('btn-error')
  })

  it('cancel closes the modal without deleting the room', async () => {
    const { wrapper, roomsStore } = await openDeleteModal()

    const cancelBtn = wrapper.findAll('button').find((b) => b.text() === '取消')!
    await cancelBtn.trigger('click')
    await flushPromises()

    expect(wrapper.find('dialog.modal').exists()).toBe(false)
    expect(mockArchiveRoom).not.toHaveBeenCalled()
    expect(roomsStore.rooms.some((r) => r.id === 'r1')).toBe(true)
  })

  it('confirm deletes the room via store.deleteRoom', async () => {
    mockArchiveRoom.mockResolvedValue({ ok: true })
    const { wrapper, roomsStore } = await openDeleteModal()

    const deleteBtn = wrapper.findAll('button').find((b) => b.text() === '删除')!
    await deleteBtn.trigger('click')
    await flushPromises()

    expect(mockArchiveRoom).toHaveBeenCalledWith('r1')
    expect(roomsStore.rooms.some((r) => r.id === 'r1')).toBe(false)
    expect(roomsStore.rooms.some((r) => r.id === 'r2')).toBe(true)
  })

  it('closes on Esc key without deleting', async () => {
    const { wrapper, roomsStore } = await openDeleteModal()

    await wrapper.find('dialog.modal').trigger('keydown', { key: 'Escape' })
    await flushPromises()

    expect(wrapper.find('dialog.modal').exists()).toBe(false)
    expect(mockArchiveRoom).not.toHaveBeenCalled()
    expect(roomsStore.rooms.some((r) => r.id === 'r1')).toBe(true)
  })

  it('closes on backdrop click without deleting', async () => {
    const { wrapper } = await openDeleteModal()

    const backdrop = wrapper.find('form.modal-backdrop button')
    expect(backdrop.exists()).toBe(true)
    await backdrop.trigger('click')
    await flushPromises()

    expect(wrapper.find('dialog.modal').exists()).toBe(false)
    expect(mockArchiveRoom).not.toHaveBeenCalled()
  })

  it('leaks no delete modal state when dismissed before another delete', async () => {
    const roomsStore = useRoomsStore()
    roomsStore.rooms = [makeRoom()]
    const wrapper = await mountSidebar()

    const trash = wrapper.findAll('button').find((b) => b.attributes('title') === '删除群聊')!
    await trash.trigger('click')
    await wrapper.findAll('button').find((b) => b.text() === '取消')!.trigger('click')
    expect(wrapper.find('dialog.modal').exists()).toBe(false)
    expect(mockArchiveRoom).not.toHaveBeenCalled()
  })
})

describe('AppSidebar — agent readiness dots', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
    const corpStore = useCorpStore()
    corpStore.agents = [
      makeAgent('unbound', 'Bob'),
      { ...makeAgent('bound', 'Alice'), provider_profile: 'deepseek' },
    ]
  })

  function dotFor(wrapper: VueWrapper, name: string) {
    const row = rowButton(wrapper, name)!
    expect(row).toBeTruthy()
    return row.find('[data-testid="status-dot"]')
  }

  it('shows a yellow dot for an unassigned agent on the team (agents) route', async () => {
    const wrapper = await mountSidebarAt('/agents')
    const dot = dotFor(wrapper, 'Bob')
    expect(dot.exists()).toBe(true)
    expect(dot.classes()).toContain('bg-warning')
    expect(dot.classes()).not.toContain('bg-success')
    expect(dot.attributes('title')).toContain('未分配模型服务')
  })

  it('shows a green dot for a bound idle agent on the team (agents) route', async () => {
    const wrapper = await mountSidebarAt('/agents')
    const dot = dotFor(wrapper, 'Alice')
    expect(dot.classes()).toContain('bg-success')
    expect(dot.attributes('title')).toContain('deepseek')
  })

  it('shows a yellow dot for an unassigned agent on the chat route', async () => {
    const wrapper = await mountSidebarAt('/')
    const dot = dotFor(wrapper, 'Bob')
    expect(dot.classes()).toContain('bg-warning')
    expect(dot.classes()).not.toContain('bg-success')
  })

  it('keeps the runtime pulse for a bound thinking agent on the chat route', async () => {
    useCorpStore().agents[1]!.status = 'thinking'
    const wrapper = await mountSidebarAt('/')
    expect(dotFor(wrapper, 'Alice').classes()).toContain('animate-pulse')
  })

  it('renders the same readiness as the group-chat member panel', async () => {
    useRoomsStore().members = [{ agent_id: 'unbound', joined_at: '' }]
    const sidebar = await mountSidebarAt('/agents')
    const panel = mount(MembersPanel)
    const sidebarDot = dotFor(sidebar, 'Bob')
    const panelDots = panel.findAll('[data-testid="status-dot"]')
    expect(panelDots).toHaveLength(1)
    expect(sidebarDot.classes()).toContain('bg-warning')
    expect(panelDots[0]!.classes()).toContain('bg-warning')
  })
})
