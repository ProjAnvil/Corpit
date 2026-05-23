import { describe, it, expect, vi, beforeEach } from 'vitest'
import { mount } from '@vue/test-utils'
import { setActivePinia, createPinia } from 'pinia'
import CreateRoomDialog from '../CreateRoomDialog.vue'
import { useCorpStore } from '@/stores/corp'
import { useRoomsStore } from '@/stores/rooms'

vi.mock('@/api/client', () => ({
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
}))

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
    await agentItems[0].trigger('click')
    // Check is selected (has bg-primary/15 class)
    expect(agentItems[0].classes().some((c) => c.includes('bg-primary'))).toBe(true)

    // Click again to deselect
    await agentItems[0].trigger('click')
    expect(agentItems[0].classes().some((c) => c.includes('bg-primary'))).toBe(false)
  })

  it('creates room on valid submit', async () => {
    const mockRoom = {
      id: 'r-new', name: 'New Room', phase: 'active',
      status: 'active', created_by: 'user', created_at: '',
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
    expect(wrapper.emitted('created')![0][0]).toBe('r-new')
    expect(wrapper.emitted('close')).toBeTruthy()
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
