import { describe, it, expect, beforeEach } from 'vitest'
import { mount } from '@vue/test-utils'
import { setActivePinia, createPinia } from 'pinia'
import { createI18n } from 'vue-i18n'
import StreamingBubble from '../StreamingBubble.vue'
import { useCorpStore } from '@/stores/corp'
import zhCN from '@/i18n/zh-CN'
import enUS from '@/i18n/en-US'
import type { StreamingEntry } from '@/types'

const i18n = createI18n({
  legacy: false,
  locale: 'zh-CN',
  messages: { 'zh-CN': zhCN, 'en-US': enUS },
})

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

function mountBubble(entry: StreamingEntry) {
  return mount(StreamingBubble, {
    props: { entry },
    global: { plugins: [i18n] },
  })
}

describe('StreamingBubble — DSN_30 §5.4 4-state render', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    const corpStore = useCorpStore()
    corpStore.agents = [
      { id: 'a1', name: 'Alice', role: 'CTO', level: 'VP', dept_id: '', provider: 'langchain', model: 'claude-sonnet-4-5', status: 'idle', created_at: '' },
    ]
  })

  it('streaming state renders the generating indicator and the live content bubble', () => {
    const wrapper = mountBubble(makeEntry({ content: 'hello', status: 'streaming' }))
    expect(wrapper.text()).toContain('生成中')
    expect(wrapper.text()).toContain('hello')
  })

  it('streaming state with empty content renders the loading dots placeholder', () => {
    const wrapper = mountBubble(makeEntry({ content: '', status: 'streaming' }))
    // The streaming branch with empty content shows loading loading-dots.
    expect(wrapper.find('.loading-dots').exists()).toBe(true)
  })

  it('retrying state renders the retrying (N/M) label with the warning class', () => {
    const wrapper = mountBubble(
      makeEntry({
        status: 'retrying',
        attempt: 2,
        maxAttempts: 3,
        category: 'rate_limited',
        willRetry: true,
        content: '',
      }),
    )
    expect(wrapper.text()).toContain('重试中 (2/3)')
    expect(wrapper.find('.text-warning').exists()).toBe(true)
    // Hint copy fires because content is empty in retrying state.
    expect(wrapper.text()).toContain('AI 服务繁忙')
  })

  it('failed state renders the localized error label + retry button when retryable', () => {
    const wrapper = mountBubble(
      makeEntry({
        status: 'failed',
        category: 'rate_limited',
        errorMessage: 'rate limited (429)',
        retryable: true,
      }),
    )
    expect(wrapper.text()).toContain('AI 服务繁忙，请稍后重试')
    // Manual retry button is visible.
    const btn = wrapper.find('button.btn-error')
    expect(btn.exists()).toBe(true)
    expect(btn.attributes('disabled')).toBeUndefined()
  })

  it('failed state disables the retry button when retryable=false (max_turns)', () => {
    const wrapper = mountBubble(
      makeEntry({
        status: 'failed',
        category: 'max_turns',
        errorMessage: 'exceeded max turns',
        retryable: false,
      }),
    )
    expect(wrapper.text()).toContain('思考超出长度上限')
    const btn = wrapper.find('button.btn-error')
    expect(btn.exists()).toBe(true)
    expect(btn.attributes('disabled')).toBeDefined()
  })

  it('failed state with prior content renders the view-generated-content details summary', () => {
    const wrapper = mountBubble(
      makeEntry({
        status: 'failed',
        content: 'half sentence',
        category: 'rate_limited',
        errorMessage: 'rate limited',
        retryable: true,
      }),
    )
    expect(wrapper.text()).toContain('查看已生成内容')
    // The details element holds the partial content (rendered via MarkdownRender).
    expect(wrapper.find('details').exists()).toBe(true)
  })

  it('streaming state does NOT render the partial-content details section', () => {
    const wrapper = mountBubble(
      makeEntry({ status: 'streaming', content: 'some text' }),
    )
    expect(wrapper.find('details').exists()).toBe(false)
  })

  it('clicking the retry button emits the retry event with the agentId', async () => {
    const wrapper = mountBubble(
      makeEntry({
        agentId: 'a1',
        status: 'failed',
        category: 'rate_limited',
        errorMessage: 'rate limited',
        retryable: true,
      }),
    )
    const btn = wrapper.find('button.btn-error')
    expect(btn.exists()).toBe(true)
    await btn.trigger('click')
    expect(wrapper.emitted('retry')).toBeTruthy()
    expect(wrapper.emitted('retry')?.[0]).toEqual(['a1'])
  })

  it('failed state with retryable=false does NOT emit retry on click (disabled)', async () => {
    const wrapper = mountBubble(
      makeEntry({
        agentId: 'a1',
        status: 'failed',
        category: 'max_turns',
        errorMessage: 'max turns',
        retryable: false,
      }),
    )
    const btn = wrapper.find('button.btn-error')
    // Native disabled buttons do not fire click events; assert the disabled
    // attribute is present so the disabled button cannot emit.
    expect(btn.attributes('disabled')).toBeDefined()
    expect(wrapper.emitted('retry')).toBeFalsy()
  })

  it('en-US locale renders English copy for retrying and failure', async () => {
    const i18nEn = createI18n({
      legacy: false,
      locale: 'en-US',
      messages: { 'zh-CN': zhCN, 'en-US': enUS },
    })
    const wrapper = mount(StreamingBubble, {
      props: {
        entry: makeEntry({
          status: 'retrying',
          attempt: 1,
          maxAttempts: 3,
          category: 'rate_limited',
          willRetry: true,
        }),
      },
      global: { plugins: [i18nEn] },
    })
    expect(wrapper.text()).toContain('Retrying (1/3)')
    expect(wrapper.text()).toContain('AI service busy, auto-retrying...')
  })
})
