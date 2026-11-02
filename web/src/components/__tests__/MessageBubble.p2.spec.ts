/**
 * P2 req 3 — date separators + sender grouping (ChatPanel passes prevMessage):
 *  - Day boundary vs prev → centered date bar on top (today/yesterday/M-D this
 *    year/year included when spanning years);
 *  - Same sender within 5 minutes → hide the avatar/name row (system/typed
 *    messages never group).
 */
import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest'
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
    created_at: new Date('2026-03-15T10:30:00Z').toISOString(),
    ...overrides,
  }
}

/** Generate a created_at relative to now (offset in minutes, may be negative). */
function minutesAgo(mins: number): string {
  return new Date(Date.now() - mins * 60_000).toISOString()
}

/**
 * Pin "now" (local 2026-03-15 12:00) so the relative-time → calendar-day
 * conversion is deterministic at any real moment (incl. midnight boundaries):
 * 26h ago = yesterday, 50h ago = the day before.
 */
function fixNow() {
  vi.useFakeTimers()
  vi.setSystemTime(new Date(2026, 2, 15, 12, 0, 0))
}

describe('MessageBubble — date divider (P2 R3)', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    fixNow()
    const corpStore = useCorpStore()
    corpStore.agents = [
      { id: 'agent-1', name: 'Alice', role: 'engineer', level: '', dept_id: '', provider: '', model: '', status: 'idle', created_at: '' },
    ]
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  it('shows a date divider on the first message (no prevMessage)', () => {
    const wrapper = mount(MessageBubble, {
      props: { message: makeMessage({ created_at: minutesAgo(1) }) },
    })
    expect(wrapper.find('[data-testid="date-divider"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="date-divider"]').text()).toBe('今天')
  })

  it('shows a divider when prevMessage is on a previous day', () => {
    // Current message is yesterday (26h ago), prev is the day before (50h ago)
    // → the divider shows the current message's day
    const wrapper = mount(MessageBubble, {
      props: {
        message: makeMessage({ created_at: minutesAgo(60 * 26) }),
        prevMessage: makeMessage({ id: 'm0', created_at: minutesAgo(60 * 50) }),
      },
    })
    expect(wrapper.find('[data-testid="date-divider"]').text()).toBe('昨天')
  })

  it('shows no divider when prevMessage is the same day', () => {
    const wrapper = mount(MessageBubble, {
      props: {
        message: makeMessage({ created_at: minutesAgo(10) }),
        prevMessage: makeMessage({ id: 'm0', created_at: minutesAgo(30) }),
      },
    })
    expect(wrapper.find('[data-testid="date-divider"]').exists()).toBe(false)
  })

  it('never shows a divider on system messages', () => {
    const wrapper = mount(MessageBubble, {
      props: {
        message: makeMessage({ sender_id: 'system', type: 'system', created_at: minutesAgo(5) }),
        prevMessage: makeMessage({ id: 'm0', created_at: minutesAgo(60 * 30) }),
      },
    })
    expect(wrapper.find('[data-testid="date-divider"]').exists()).toBe(false)
  })
})

describe('MessageBubble — sender grouping (P2 R3)', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    fixNow()
    const corpStore = useCorpStore()
    corpStore.agents = [
      { id: 'agent-1', name: 'Alice', role: 'engineer', level: '', dept_id: '', provider: '', model: '', status: 'idle', created_at: '' },
      { id: 'agent-2', name: 'Bob', role: 'ceo', level: '', dept_id: '', provider: '', model: '', status: 'idle', created_at: '' },
    ]
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  function mountPair(prev: Partial<Message>, current: Partial<Message>) {
    return mount(MessageBubble, {
      props: {
        message: makeMessage({ content: '当前消息内容', created_at: minutesAgo(1), ...current }),
        prevMessage: makeMessage({ id: 'm0', content: '上一条', created_at: minutesAgo(2), ...prev }),
      },
    })
  }

  it('hides the name row and avatar for a consecutive same-sender message within 5 minutes', () => {
    const wrapper = mountPair({ sender_id: 'agent-1' }, { sender_id: 'agent-1', content: '紧跟着的第二条' })
    expect(wrapper.text()).not.toContain('Alice')
    expect(wrapper.text()).toContain('紧跟着的第二条')
    // The invisible avatar placeholder is kept, so the layout does not collapse
    expect(wrapper.find('.avatar').exists()).toBe(false)
  })

  it('shows the name row again when the gap exceeds 5 minutes', () => {
    const wrapper = mountPair({ sender_id: 'agent-1', created_at: minutesAgo(30) }, { sender_id: 'agent-1' })
    expect(wrapper.text()).toContain('Alice')
    expect(wrapper.find('.avatar').exists()).toBe(true)
  })

  it('shows the name row when the sender changes even within 5 minutes', () => {
    const wrapper = mountPair({ sender_id: 'agent-2' }, { sender_id: 'agent-1' })
    expect(wrapper.text()).toContain('Alice')
    expect(wrapper.find('.avatar').exists()).toBe(true)
  })

  it('groups consecutive user messages too (hides the user name row)', () => {
    const wrapper = mountPair({ sender_id: 'user' }, { sender_id: 'user', content: '用户连续第二条' })
    expect(wrapper.text()).not.toContain('user')
    expect(wrapper.text()).toContain('用户连续第二条')
  })

  it('never groups typed messages (task/decision/artifact) even same sender within 5 minutes', () => {
    const wrapper = mountPair(
      { sender_id: 'agent-1' },
      { sender_id: 'agent-1', type: 'task', content: '任务进度', metadata: JSON.stringify({ task_id: 't1', action: 'progress' }) },
    )
    expect(wrapper.text()).toContain('Alice')
    expect(wrapper.find('.avatar').exists()).toBe(true)
  })

  it('shows the name row when there is no prevMessage', () => {
    const wrapper = mount(MessageBubble, {
      props: { message: makeMessage({ content: '首条' }) },
    })
    expect(wrapper.text()).toContain('Alice')
    expect(wrapper.find('.avatar').exists()).toBe(true)
  })
})
