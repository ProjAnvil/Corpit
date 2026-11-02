import { describe, it, expect, vi, beforeEach } from 'vitest'
import { mount } from '@vue/test-utils'
import { setActivePinia, createPinia } from 'pinia'
import CreateRoomDialog from '../CreateRoomDialog.vue'
import { useCorpStore } from '@/stores/corp'
import { useRoomsStore } from '@/stores/rooms'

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
    connectSSE: vi.fn(),

  }
})

import { createRoom as apiCreateRoom } from '@/api/client'

describe('CreateRoomDialog', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    const corpStore = useCorpStore()
    corpStore.agents = [
      { id: 'a1', name: 'Alice', role: 'engineer', level: '', dept_id: '', provider: '', model: '', status: 'idle', created_at: '' },
      { id: 'a2', name: 'Bob', role: 'ceo', level: '', dept_id: '', provider: '', model: '', status: 'idle', created_at: '' },
    ]
    vi.clearAllMocks()
  })

  it('renders dialog with title', () => {
    const wrapper = mount(CreateRoomDialog)
    expect(wrapper.text()).toContain('创建群聊')
  })

  it('shows agent list from corp store', () => {
    const wrapper = mount(CreateRoomDialog)
    expect(wrapper.text()).toContain('Alice')
    expect(wrapper.text()).toContain('Bob')
  })

  it('emits close when close button is clicked', async () => {
    const wrapper = mount(CreateRoomDialog)
    // Find close button (the X button in header)
    const closeBtn = wrapper.findAll('button').find((b) => b.find('svg').exists() && !b.text().includes('创建'))
    expect(closeBtn).toBeTruthy()
    await closeBtn!.trigger('click')
    expect(wrapper.emitted('close')).toBeTruthy()
  })

  it('emits close when cancel button is clicked', async () => {
    const wrapper = mount(CreateRoomDialog)
    const cancelBtn = wrapper.findAll('button').find((b) => b.text() === '取消')
    expect(cancelBtn).toBeTruthy()
    await cancelBtn!.trigger('click')
    expect(wrapper.emitted('close')).toBeTruthy()
  })

  it('shows error when submitting without name', async () => {
    const wrapper = mount(CreateRoomDialog)
    const createBtn = wrapper.findAll('button').find((b) => b.text().includes('创建群聊'))
    await createBtn!.trigger('click')
    expect(wrapper.text()).toContain('请输入群聊名称')
  })

  it('toggles agent selection on click', async () => {
    const wrapper = mount(CreateRoomDialog)
    const agentItems = wrapper.findAll('.cursor-pointer')
    expect(agentItems.length).toBeGreaterThanOrEqual(2)

    // Click first agent to select
    const firstAgent = agentItems[0]!
    await firstAgent.trigger('click')
    // Check is selected (has bg-primary/15 class)
    expect(firstAgent.classes().some((c) => c.includes('bg-primary'))).toBe(true)

    // Click again to deselect
    await firstAgent.trigger('click')
    expect(firstAgent.classes().some((c) => c.includes('bg-primary'))).toBe(false)
  })

  it('creates room on valid submit', async () => {
    const mockRoom = {
      id: 'r-new', name: 'New Room', room_type: 'group' as const, phase: 'active',
      status: 'active', created_by: 'user', created_at: '', orchestration_mode: 'freeform' as const,
    }
    vi.mocked(apiCreateRoom).mockResolvedValue(mockRoom)

    const wrapper = mount(CreateRoomDialog)

    // Fill in name
    const nameInput = wrapper.find('input[type="text"]')
    await nameInput.setValue('Sprint Planning')

    // Click create
    const createBtn = wrapper.findAll('button').find((b) => b.text().includes('创建群聊'))
    await createBtn!.trigger('click')

    // Wait for async
    await vi.waitFor(() => {
      expect(wrapper.emitted('created')).toBeTruthy()
    })
    expect(wrapper.emitted('created')![0]![0]).toBe('r-new')
    expect(wrapper.emitted('close')).toBeTruthy()
  })

  it('renders all 5 orchestration modes', () => {
    const wrapper = mount(CreateRoomDialog)
    const text = wrapper.text()
    expect(text).toContain('自由涌现')
    expect(text).toContain('严格链式')
    expect(text).toContain('并发扇出')
    expect(text).toContain('社交转交')
    expect(text).toContain('编排主导')
  })

  it('defaults to freeform mode', () => {
    const wrapper = mount(CreateRoomDialog)
    const freeformRadio = wrapper.find('input[type="radio"][value="freeform"]')
    expect((freeformRadio.element as HTMLInputElement).checked).toBe(true)
  })

  it('shows the freeform sub-mode radio only when freeform is selected', async () => {
    const wrapper = mount(CreateRoomDialog)
    // freeform selected by default → the sub-mode radio should show
    expect(wrapper.text()).toContain('事件驱动')
    expect(wrapper.text()).toContain('自动群聊')

    // Switch to concurrent → the sub-mode radio should hide
    await wrapper.find('input[type="radio"][value="concurrent"]').setValue()
    expect(wrapper.text()).not.toContain('事件驱动')
  })

  it('shows sequential order editor when sequential is selected', async () => {
    const wrapper = mount(CreateRoomDialog)
    // Select two agents first
    const agentItems = wrapper.findAll('.cursor-pointer')
    await agentItems[0]!.trigger('click')
    await agentItems[1]!.trigger('click')

    // Switch to sequential
    await wrapper.find('input[type="radio"][value="sequential"]').setValue()
    // Order editor header shows
    expect(wrapper.text()).toContain('发言顺序')
  })

  it('shows handoff idle limit input when handoff is selected', async () => {
    const wrapper = mount(CreateRoomDialog)
    await wrapper.find('input[type="radio"][value="handoff"]').setValue()
    expect(wrapper.text()).toContain('连续无 @ 多少轮后停止')
  })

  it('shows groupchat strategy selector when groupchat is selected', async () => {
    const wrapper = mount(CreateRoomDialog)
    await wrapper.find('input[type="radio"][value="groupchat"]').setValue()
    expect(wrapper.text()).toContain('选人策略')
    expect(wrapper.text()).toContain('感知')
    expect(wrapper.text()).toContain('轮询')
  })

  it('forwards orchestration_mode when creating room', async () => {
    const mockRoom = {
      id: 'r-new', name: 'New Room', room_type: 'group' as const, phase: 'active',
      status: 'active', created_by: 'user', created_at: '', orchestration_mode: 'handoff' as const,
    }
    vi.mocked(apiCreateRoom).mockResolvedValue(mockRoom)

    const wrapper = mount(CreateRoomDialog)
    await wrapper.find('input[type="text"]').setValue('Handoff Room')
    // Select handoff mode
    await wrapper.find('input[type="radio"][value="handoff"]').setValue()

    const createBtn = wrapper.findAll('button').find((b) => b.text().includes('创建群聊'))
    await createBtn!.trigger('click')

    await vi.waitFor(() => {
      expect(apiCreateRoom).toHaveBeenCalled()
    })
    const lastCall = vi.mocked(apiCreateRoom).mock.calls[vi.mocked(apiCreateRoom).mock.calls.length - 1]!
    expect(lastCall[4]).toMatchObject({
      mode: 'handoff',
      config: { handoff_idle_limit: 2 },
    })
  })

  it('shows error on API failure', async () => {
    vi.mocked(apiCreateRoom).mockRejectedValue(new Error('Server error'))

    const wrapper = mount(CreateRoomDialog)
    const nameInput = wrapper.find('input[type="text"]')
    await nameInput.setValue('Test Room')

    const createBtn = wrapper.findAll('button').find((b) => b.text().includes('创建群聊'))
    await createBtn!.trigger('click')

    await vi.waitFor(() => {
      expect(wrapper.text()).toContain('Server error')
    })
  })
})
