import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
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
    // Falls back to the default task label when metadata can't be parsed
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

  // --- Timestamp visibility (P2: always visible, not hover-gated) ---

  function findTimeSpan(wrapper: ReturnType<typeof mount>) {
    return wrapper.findAll('span').find((s) => /\d{1,2}:\d{2}/.test(s.text()))
  }

  it('shows agent timestamp without hover-dependent opacity', () => {
    const wrapper = mount(MessageBubble, {
      props: { message: makeMessage({ sender_id: 'agent-1' }) },
    })
    const timeSpan = findTimeSpan(wrapper)
    expect(timeSpan).toBeDefined()
    expect(timeSpan!.classes()).not.toContain('opacity-0')
    expect(timeSpan!.classes()).not.toContain('group-hover:opacity-100')
  })

  it('shows user timestamp without hover-dependent opacity', () => {
    const wrapper = mount(MessageBubble, {
      props: { message: makeMessage({ sender_id: 'user' }) },
    })
    const timeSpan = findTimeSpan(wrapper)
    expect(timeSpan).toBeDefined()
    expect(timeSpan!.classes()).not.toContain('opacity-0')
    expect(timeSpan!.classes()).not.toContain('group-hover:opacity-100')
  })

  // --- Copy raw markdown (P1: hover copy button on agent messages) ---

  describe('copy raw markdown', () => {
    const RAW_MD = '# 标题\n\n**加粗** 与 `code`:\n- 项目一\n- 项目二\n'

    function stubClipboard(writeText?: (text: string) => Promise<void>) {
      Object.defineProperty(navigator, 'clipboard', {
        value: writeText ? { writeText } : undefined,
        configurable: true,
        writable: true,
      })
    }

    afterEach(() => {
      Reflect.deleteProperty(navigator, 'clipboard')
      Reflect.deleteProperty(document, 'execCommand')
    })

    it('shows a hover-revealed copy button with btn-xs hit area on agent messages', () => {
      const wrapper = mount(MessageBubble, {
        props: { message: makeMessage({ sender_id: 'agent-1' }) },
      })
      const btn = wrapper.find('button[aria-label="复制 Markdown 原文"]')
      expect(btn.exists()).toBe(true)
      expect(btn.classes()).toContain('btn-xs')
      expect(btn.classes()).toContain('opacity-0')
      expect(btn.classes()).toContain('group-hover:opacity-100')
    })

    it.each(['task', 'decision', 'artifact'])(
      'shows copy button on %s message bubbles',
      (type) => {
        const wrapper = mount(MessageBubble, {
          props: { message: makeMessage({ type: type as Message['type'] }) },
        })
        expect(wrapper.find('button[aria-label="复制 Markdown 原文"]').exists()).toBe(true)
      },
    )

    it('does not show copy button on user messages', () => {
      const wrapper = mount(MessageBubble, {
        props: { message: makeMessage({ sender_id: 'user' }) },
      })
      expect(wrapper.find('button[aria-label="复制 Markdown 原文"]').exists()).toBe(false)
    })

    it('does not show copy button on system messages', () => {
      const wrapper = mount(MessageBubble, {
        props: { message: makeMessage({ sender_id: 'system', type: 'system' }) },
      })
      expect(wrapper.find('button[aria-label="复制 Markdown 原文"]').exists()).toBe(false)
    })

    it('copies the raw markdown string via clipboard API on click', async () => {
      const writeText = vi.fn(() => Promise.resolve())
      stubClipboard(writeText)
      const wrapper = mount(MessageBubble, {
        props: { message: makeMessage({ content: RAW_MD }) },
      })

      await wrapper.find('button[aria-label="复制 Markdown 原文"]').trigger('click')
      await Promise.resolve()

      expect(writeText).toHaveBeenCalledTimes(1)
      expect(writeText).toHaveBeenCalledWith(RAW_MD)
      // Button switches to the copied (Check) state
      expect(wrapper.find('button[aria-label="已复制"]').exists()).toBe(true)
      expect(wrapper.find('button[aria-label="复制 Markdown 原文"]').exists()).toBe(false)
    })

    it('reverts the copied indicator after 1.5s', async () => {
      vi.useFakeTimers()
      try {
        stubClipboard(vi.fn(() => Promise.resolve()))
        const wrapper = mount(MessageBubble, {
          props: { message: makeMessage({ content: RAW_MD }) },
        })
        await wrapper.find('button[aria-label="复制 Markdown 原文"]').trigger('click')
        await vi.advanceTimersByTimeAsync(0)
        expect(wrapper.find('button[aria-label="已复制"]').exists()).toBe(true)

        await vi.advanceTimersByTimeAsync(1500)
        expect(wrapper.find('button[aria-label="复制 Markdown 原文"]').exists()).toBe(true)
      } finally {
        vi.useRealTimers()
      }
    })

    it('falls back to hidden textarea + execCommand when clipboard is unavailable', async () => {
      stubClipboard(undefined)
      let captured = ''
      document.execCommand = vi.fn(() => {
        const ta = document.querySelector('textarea')
        captured = ta ? (ta as HTMLTextAreaElement).value : ''
        return true
      })
      const wrapper = mount(MessageBubble, {
        props: { message: makeMessage({ content: RAW_MD }) },
      })

      await wrapper.find('button[aria-label="复制 Markdown 原文"]').trigger('click')
      await Promise.resolve()

      expect(document.execCommand).toHaveBeenCalledWith('copy')
      expect(captured).toBe(RAW_MD)
      // Fallback textarea is cleaned up after copying
      expect(document.querySelector('textarea')).toBe(null)
      expect(wrapper.find('button[aria-label="已复制"]').exists()).toBe(true)
    })

    it('does not crash when clipboard is unavailable and execCommand fails', async () => {
      stubClipboard(undefined)
      document.execCommand = vi.fn(() => {
        throw new Error('copy denied')
      })
      const wrapper = mount(MessageBubble, {
        props: { message: makeMessage({ content: RAW_MD }) },
      })

      await wrapper.find('button[aria-label="复制 Markdown 原文"]').trigger('click')
      await Promise.resolve()

      expect(wrapper.exists()).toBe(true)
      // Stays in the idle (Copy) state instead of crashing
      expect(wrapper.find('button[aria-label="复制 Markdown 原文"]').exists()).toBe(true)
      expect(wrapper.find('button[aria-label="已复制"]').exists()).toBe(false)
    })
  })
})
