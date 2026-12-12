import { describe, it, expect, vi, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { setActivePinia, createPinia } from 'pinia'
import { nextTick } from 'vue'
import { createI18n } from 'vue-i18n'
import ChatPanel from '../ChatPanel.vue'
import { useRoomsStore } from '@/stores/rooms'
import { useCorpStore } from '@/stores/corp'
import { useToastStore } from '@/stores/toast'
import zhCN from '@/i18n/zh-CN'
import enUS from '@/i18n/en-US'
import type { Room, Agent } from '@/types'

vi.mock('@/api/client', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/api/client')>()
  const auto = Object.fromEntries(Object.keys(actual).map((k) => [k, vi.fn()]))
  return {
    ...auto,
    connectSSE: vi.fn(() => ({ close: () => {} })),
    sendMessage: vi.fn(),
    cancelAgent: vi.fn(),
    applyRoomContext: vi.fn(),
  }
})

import * as api from '@/api/client'

function makeI18n(locale: string) {
  return createI18n({ legacy: false, locale, messages: { 'zh-CN': zhCN, 'en-US': enUS } })
}

function makeAgent(id: string, name: string): Agent {
  return { id, name, role: 'engineer', level: '', dept_id: '', provider: '', model: '', status: 'idle', created_at: '' }
}

function makeRoom(): Room {
  return {
    id: 'r1', name: 'Group', room_type: 'group', status: 'active',
    created_by: 'user', created_at: '2026-01-01T00:00:00Z', orchestration_mode: 'freeform',
  }
}

function mountPanel(locale = 'zh-CN') {
  const roomsStore = useRoomsStore()
  roomsStore.currentRoom = makeRoom()
  roomsStore.members = [{ agent_id: 'a1', joined_at: '' }, { agent_id: 'a2', joined_at: '' }]
  useCorpStore().agents = [makeAgent('a1', 'Alice'), makeAgent('a2', 'Bob')]
  return mount(ChatPanel, {
    props: { roomId: 'r1' },
    global: { plugins: [makeI18n(locale)] },
  })
}

describe('ChatPanel context tools', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
    vi.mocked(api.applyRoomContext).mockResolvedValue({
      ok: true, action: 'clear', boundary_message_id: 'm1', messages_compacted: 0, summary_present: false,
    })
    vi.mocked(api.sendMessage).mockResolvedValue({
      id: 'm2', room_id: 'r1', sender_id: 'user', type: 'text', content: 'hi', created_at: '',
    })
  })

  it('renders both context tool buttons', () => {
    const wrapper = mountPanel()
    expect(wrapper.find('[data-testid="command-clear"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="command-compact"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="context-tools"]').text()).toContain('/clear')
  })

  it('runs /compact from the toolbar without sending a message', async () => {
    const wrapper = mountPanel()
    await wrapper.find('[data-testid="command-compact"]').trigger('click')
    await flushPromises()
    expect(api.applyRoomContext).toHaveBeenCalledWith('r1', 'compact')
    expect(api.sendMessage).not.toHaveBeenCalled()
    expect(useToastStore().toasts[0]?.type).toBe('success')
  })

  it('treats a typed /clear command as a context action', async () => {
    const wrapper = mountPanel()
    const textarea = wrapper.find('textarea')
    await textarea.setValue('/clear')
    await textarea.trigger('keydown', { key: 'Enter' })
    await flushPromises()
    expect(api.applyRoomContext).toHaveBeenCalledWith('r1', 'clear')
    expect(api.sendMessage).not.toHaveBeenCalled()
    expect((textarea.element as HTMLTextAreaElement).value).toBe('')
  })

  it('still sends ordinary messages', async () => {
    const wrapper = mountPanel()
    const textarea = wrapper.find('textarea')
    await textarea.setValue('hello team')
    await textarea.trigger('keydown', { key: 'Enter' })
    await flushPromises()
    expect(api.sendMessage).toHaveBeenCalledWith('r1', 'user', 'hello team')
    expect(api.applyRoomContext).not.toHaveBeenCalled()
  })

  it('shows an error toast when the context command fails', async () => {
    vi.mocked(api.applyRoomContext).mockRejectedValue(new Error('boom'))
    const wrapper = mountPanel()
    await wrapper.find('[data-testid="command-clear"]').trigger('click')
    await flushPromises()
    expect(useToastStore().toasts[0]?.type).toBe('error')
  })

  it('localizes the tool hint for en-US', () => {
    const wrapper = mountPanel('en-US')
    expect(wrapper.find('[data-testid="context-tools"]').text()).toContain('/compact compacts context')
  })
})

describe('ChatPanel per-agent cancel', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
    vi.mocked(api.cancelAgent).mockResolvedValue({ ok: true, agent_id: 'a1', cancelled: true })
  })

  it('shows a cancel button to the right of the thinking indicator', async () => {
    const wrapper = mountPanel()
    useRoomsStore().thinkingByRoom.set('r1', new Set(['a1']))
    await nextTick()
    const button = wrapper.find('[data-testid="cancel-agent-thinking"]')
    expect(button.exists()).toBe(true)
    await button.trigger('click')
    await flushPromises()
    expect(api.cancelAgent).toHaveBeenCalledWith('r1', 'a1')
  })

  it('shows a cancel button to the right of a streaming bubble', async () => {
    const wrapper = mountPanel()
    useRoomsStore().streamingMessages.set('s1', {
      agentId: 'a1', roomId: 'r1', content: 'partial', thinking: '', status: 'streaming',
    })
    await nextTick()
    const button = wrapper.find('[data-testid="cancel-agent-stream"]')
    expect(button.exists()).toBe(true)
    await button.trigger('click')
    await flushPromises()
    expect(api.cancelAgent).toHaveBeenCalledWith('r1', 'a1')
  })

  it('keeps the cancel-all button for stopping every agent', async () => {
    const wrapper = mountPanel()
    useRoomsStore().thinkingByRoom.set('r1', new Set(['a1', 'a2']))
    await nextTick()
    expect(wrapper.find('[data-testid="cancel-all"]').exists()).toBe(true)
  })
})
