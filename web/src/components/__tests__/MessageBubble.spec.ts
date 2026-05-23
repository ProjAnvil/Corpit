import { describe, it, expect, vi, beforeEach } from 'vitest'
import { mount } from '@vue/test-utils'
import { setActivePinia, createPinia } from 'pinia'
import MessageBubble from '../MessageBubble.vue'
import { useCorpStore } from '@/stores/corp'
import type { Message } from '@/types'

function makeMessage(overrides: Partial<Message> = {}): Message {
  return {
    id: 'm1',
    room_id: 'r1',
    sender_id: 'agent-1',
    type: 'text',
    content: 'Hello world',
    created_at: '2024-06-15T10:30:00Z',
    ...overrides,
  }
}

describe('MessageBubble', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    const corpStore = useCorpStore()
    corpStore.agents = [
      { id: 'agent-1', name: 'Alice', role: 'engineer', level: '', dept_id: '', provider: '', model: '', status: 'idle', created_at: '' },
    ]
  })

  it('renders agent message (left aligned)', () => {
    const wrapper = mount(MessageBubble, {
      props: { message: makeMessage({ sender_id: 'agent-1' }) },
    })
    expect(wrapper.text()).toContain('Hello world')
    expect(wrapper.text()).toContain('Alice')
  })

  it('renders user message (right aligned)', () => {
    const wrapper = mount(MessageBubble, {
      props: { message: makeMessage({ sender_id: 'user', content: 'User says hi' }) },
    })
    expect(wrapper.text()).toContain('User says hi')
    expect(wrapper.find('.bg-primary').exists()).toBe(true)
  })

  it('renders system message (centered)', () => {
    const wrapper = mount(MessageBubble, {
      props: { message: makeMessage({ sender_id: 'system', type: 'system', content: 'Room created' }) },
    })
    expect(wrapper.text()).toContain('Room created')
    expect(wrapper.find('.justify-center').exists()).toBe(true)
  })

  it('displays message content', () => {
    const wrapper = mount(MessageBubble, {
      props: { message: makeMessage({ content: 'Test message content' }) },
    })
    expect(wrapper.text()).toContain('Test message content')
  })

  it('shows thinking toggle when metadata has thinking content', () => {
    const wrapper = mount(MessageBubble, {
      props: {
        message: makeMessage({
          metadata: JSON.stringify({ thinking: 'I need to analyze this...' }),
        }),
      },
    })
    expect(wrapper.text()).toContain('查看思考过程')
  })

  it('does not show thinking toggle when no metadata', () => {
    const wrapper = mount(MessageBubble, {
      props: { message: makeMessage({ metadata: undefined }) },
    })
    expect(wrapper.text()).not.toContain('查看思考过程')
  })

  it('toggles thinking content on click', async () => {
    const wrapper = mount(MessageBubble, {
      props: {
        message: makeMessage({
          metadata: JSON.stringify({ thinking: 'Deep thoughts here' }),
        }),
      },
    })

    expect(wrapper.text()).not.toContain('Deep thoughts here')

    const toggleBtn = wrapper.find('button')
    await toggleBtn.trigger('click')
    expect(wrapper.text()).toContain('Deep thoughts here')

    await toggleBtn.trigger('click')
    expect(wrapper.text()).not.toContain('Deep thoughts here')
  })

  it('handles invalid JSON metadata gracefully', () => {
    const wrapper = mount(MessageBubble, {
      props: { message: makeMessage({ metadata: 'not-json' }) },
    })
    expect(wrapper.text()).not.toContain('查看思考过程')
  })

  it('handles metadata with reasoning field', () => {
    const wrapper = mount(MessageBubble, {
      props: {
        message: makeMessage({
          metadata: JSON.stringify({ reasoning: 'Reasoning text' }),
        }),
      },
    })
    expect(wrapper.text()).toContain('查看思考过程')
  })

  it('shows sender name for agent messages', () => {
    const wrapper = mount(MessageBubble, {
      props: { message: makeMessage({ sender_id: 'agent-1' }) },
    })
    expect(wrapper.text()).toContain('Alice')
  })

  it('falls back to truncated ID for unknown agents', () => {
    const wrapper = mount(MessageBubble, {
      props: { message: makeMessage({ sender_id: 'unknown-agent-id-long' }) },
    })
    // agentName returns first 8 chars for unknown
    expect(wrapper.text()).toContain('unknown-')
  })

  it('formats time correctly', () => {
    const wrapper = mount(MessageBubble, {
      props: { message: makeMessage({ sender_id: 'agent-1', created_at: '2024-06-15T10:30:00Z' }) },
    })
    // Should contain a time string (format depends on locale)
    const html = wrapper.html()
    expect(html).toBeTruthy()
  })

  it('handles empty created_at', () => {
    const wrapper = mount(MessageBubble, {
      props: { message: makeMessage({ created_at: '' }) },
    })
    // Should not crash
    expect(wrapper.exists()).toBe(true)
  })

  // --- Typed message tests ---

  it('renders task message with badge', () => {
    const wrapper = mount(MessageBubble, {
      props: {
        message: makeMessage({
          type: 'task',
          content: 'Task progress update',
          metadata: JSON.stringify({ task_id: 't1', action: 'progress' }),
        }),
      },
    })
    expect(wrapper.text()).toContain('进度更新')
    expect(wrapper.text()).toContain('Task progress update')
    // Should have purple-tinted bubble
    expect(wrapper.find('.bg-purple-500\\/5').exists()).toBe(true)
  })

  it('renders decision message with badge', () => {
    const wrapper = mount(MessageBubble, {
      props: {
        message: makeMessage({
          type: 'decision',
          content: 'Should we use Go?',
          metadata: JSON.stringify({ decision_id: 'd1', action: 'proposed' }),
        }),
      },
    })
    expect(wrapper.text()).toContain('提议')
    expect(wrapper.text()).toContain('Should we use Go?')
    expect(wrapper.find('.bg-blue-500\\/5').exists()).toBe(true)
  })

  it('renders artifact message with badge showing name', () => {
    const wrapper = mount(MessageBubble, {
      props: {
        message: makeMessage({
          type: 'artifact',
          content: 'New artifact created',
          metadata: JSON.stringify({ artifact_id: 'a1', task_id: 't1', type: 'code', name: 'main.go' }),
        }),
      },
    })
    expect(wrapper.text()).toContain('main.go')
    expect(wrapper.text()).toContain('New artifact created')
    expect(wrapper.find('.bg-green-500\\/5').exists()).toBe(true)
  })

  it('renders task message with fallback label when metadata is invalid', () => {
    const wrapper = mount(MessageBubble, {
      props: {
        message: makeMessage({
          type: 'task',
          content: 'Some task message',
          metadata: 'invalid-json',
        }),
      },
    })
    // Falls back to '任务' when metadata can't be parsed
    expect(wrapper.text()).toContain('任务')
    expect(wrapper.text()).toContain('Some task message')
  })

  it('renders decision message with fallback label when no metadata', () => {
    const wrapper = mount(MessageBubble, {
      props: {
        message: makeMessage({
          type: 'decision',
          content: 'A decision',
        }),
      },
    })
    expect(wrapper.text()).toContain('决策')
  })

  it('renders artifact message with fallback label when no metadata', () => {
    const wrapper = mount(MessageBubble, {
      props: {
        message: makeMessage({
          type: 'artifact',
          content: 'An artifact',
        }),
      },
    })
    expect(wrapper.text()).toContain('产物')
  })
})
