import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { setActivePinia, createPinia } from 'pinia'
import { createI18n } from 'vue-i18n'
import ReviewRequestCard from '../ReviewRequestCard.vue'
import MessageBubble from '../MessageBubble.vue'
import { useCorpStore } from '@/stores/corp'
import { useToastStore } from '@/stores/toast'
import { parseReviewRequestMeta } from '@/utils/messageHelpers'
import zhCN from '@/i18n/zh-CN'
import enUS from '@/i18n/en-US'
import type { Message } from '@/types'

vi.mock('@/api/client', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/api/client')>()
  const auto = Object.fromEntries(Object.keys(actual).map((k) => [k, vi.fn()]))
  return { ...auto, getTask: vi.fn(), reviewTask: vi.fn() }
})

import { getTask, reviewTask } from '@/api/client'
const mockGetTask = vi.mocked(getTask)
const mockReviewTask = vi.mocked(reviewTask)

function makeI18n(locale: string) {
  return createI18n({
    legacy: false,
    locale,
    messages: { 'zh-CN': zhCN, 'en-US': enUS },
  })
}

function makeMessage(overrides: Partial<Message> = {}): Message {
  return {
    id: 'm1',
    room_id: 'r1',
    sender_id: 'system',
    type: 'system',
    content: "Task 'verify assets' is awaiting your review (task_id: t1).",
    metadata: JSON.stringify({ task_id: 't1', action: 'review_requested' }),
    created_at: '2024-06-15T10:30:00Z',
    ...overrides,
  }
}

function mountCard(locale = 'zh-CN') {
  return mount(ReviewRequestCard, {
    props: { content: 'Task is awaiting your review', taskId: 't1' },
    global: { plugins: [makeI18n(locale)] },
  })
}

function mountBubble(locale = 'zh-CN') {
  return mount(MessageBubble, {
    props: { message: makeMessage() },
    global: { plugins: [makeI18n(locale)] },
  })
}

describe('parseReviewRequestMeta', () => {
  it('reads the marker from a system message metadata', () => {
    expect(parseReviewRequestMeta(makeMessage())).toEqual({ task_id: 't1', action: 'review_requested' })
  })

  it('returns null for a different action', () => {
    const msg = makeMessage({ metadata: JSON.stringify({ task_id: 't1', action: 'completed' }) })
    expect(parseReviewRequestMeta(msg)).toBeNull()
  })

  it('returns null when task_id is absent', () => {
    const msg = makeMessage({ metadata: JSON.stringify({ action: 'review_requested' }) })
    expect(parseReviewRequestMeta(msg)).toBeNull()
  })

  it('returns null for malformed metadata', () => {
    expect(parseReviewRequestMeta(makeMessage({ metadata: 'not-json' }))).toBeNull()
  })
})

describe('ReviewRequestCard approval actions', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
    mockGetTask.mockResolvedValue({ id: 't1', title: 'verify assets', status: 'in_review' } as never)
    mockReviewTask.mockResolvedValue({ id: 't1', title: 'verify assets', status: 'completed' } as never)
  })

  afterEach(() => vi.clearAllMocks())

  it('renders the message content above the action row', async () => {
    const wrapper = mountCard()
    await flushPromises()
    const text = wrapper.text()
    expect(text.indexOf('Task is awaiting your review')).toBeLessThan(text.indexOf('通过'))
    expect(wrapper.find('[data-testid="review-actions"]').exists()).toBe(true)
  })

  it('shows approve and reject buttons for an in_review task', async () => {
    const wrapper = mountCard()
    await flushPromises()
    expect(wrapper.find('[data-testid="review-approve"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="review-reject"]').exists()).toBe(true)
  })

  it('hides the actions once the task is completed', async () => {
    mockGetTask.mockResolvedValue({ id: 't1', status: 'completed' } as never)
    const wrapper = mountCard()
    await flushPromises()
    expect(wrapper.find('[data-testid="review-approve"]').exists()).toBe(false)
    expect(wrapper.text()).toContain('该任务已处理')
  })

  it('calls reviewTask with approve and shows resolved feedback', async () => {
    const wrapper = mountCard()
    await flushPromises()
    await wrapper.find('[data-testid="review-approve"]').trigger('click')
    await flushPromises()
    expect(mockReviewTask).toHaveBeenCalledWith('t1', 'approve', undefined)
    expect(wrapper.text()).toContain('已通过')
    expect(useToastStore().toasts[0]?.type).toBe('success')
  })

  it('opens a note field before confirming a rejection', async () => {
    mockReviewTask.mockResolvedValue({ id: 't1', status: 'assigned' } as never)
    const wrapper = mountCard()
    await flushPromises()
    await wrapper.find('[data-testid="review-reject"]').trigger('click')
    expect(wrapper.find('[data-testid="review-note"]').exists()).toBe(true)
    await wrapper.find('[data-testid="review-note"]').setValue('missing artifact')
    await wrapper.find('[data-testid="review-reject-confirm"]').trigger('click')
    await flushPromises()
    expect(mockReviewTask).toHaveBeenCalledWith('t1', 'reject', 'missing artifact')
    expect(wrapper.text()).toContain('已退回')
  })

  it('surfaces an error toast when the review call fails', async () => {
    mockReviewTask.mockRejectedValue(new Error('conflict'))
    const wrapper = mountCard()
    await flushPromises()
    await wrapper.find('[data-testid="review-approve"]').trigger('click')
    await flushPromises()
    expect(useToastStore().toasts[0]?.type).toBe('error')
    expect(wrapper.find('[data-testid="review-approve"]').exists()).toBe(true)
  })

  it('uses English labels under en-US', async () => {
    const wrapper = mountCard('en-US')
    await flushPromises()
    expect(wrapper.text()).toContain('Approve')
    expect(wrapper.text()).toContain('Reject')
    expect(wrapper.text()).toContain('Task awaiting review')
  })
})

describe('MessageBubble review-request integration', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    useCorpStore().agents = []
    vi.clearAllMocks()
    mockGetTask.mockResolvedValue({ id: 't1', status: 'in_review' } as never)
  })

  it('renders the approval card instead of the plain system pill', async () => {
    const wrapper = mountBubble()
    await flushPromises()
    expect(wrapper.find('[data-testid="review-request-card"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="review-approve"]').exists()).toBe(true)
  })

  it('keeps the plain pill for ordinary system messages', () => {
    const wrapper = mount(MessageBubble, {
      props: { message: makeMessage({ metadata: undefined, content: 'Room created' }) },
      global: { plugins: [makeI18n('zh-CN')] },
    })
    expect(wrapper.find('[data-testid="review-request-card"]').exists()).toBe(false)
    expect(wrapper.text()).toContain('Room created')
  })
})
