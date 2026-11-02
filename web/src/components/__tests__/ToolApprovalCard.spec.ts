import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { setActivePinia, createPinia } from 'pinia'
import { createI18n } from 'vue-i18n'
import ToolApprovalCard from '../ToolApprovalCard.vue'
import { useCorpStore } from '@/stores/corp'
import { useToastStore } from '@/stores/toast'
import zhCN from '@/i18n/zh-CN'
import enUS from '@/i18n/en-US'
import type { ToolApproval, ApprovalDecision } from '@/types'

vi.mock('@/api/client', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/api/client')>()
  // Anything this test does not stub explicitly becomes a vi.fn() instead
  // of the real client: a missed stub then fails loudly rather than
  // firing a real request that the store may swallow.
  const auto = Object.fromEntries(Object.keys(actual).map((k) => [k, vi.fn()]))
  return {
    ...auto,

    resolveToolApproval: vi.fn(),

  }
})

import { resolveToolApproval } from '@/api/client'
const mockResolve = vi.mocked(resolveToolApproval)

function makeI18n(locale: string) {
  return createI18n({
    legacy: false,
    locale,
    messages: { 'zh-CN': zhCN, 'en-US': enUS },
  })
}

function makeApproval(overrides: Partial<ToolApproval> = {}): ToolApproval {
  return {
    id: 'appr-1',
    agent_id: 'a1',
    agent_name: 'Alice',
    tool_name: 'Bash',
    input: { command: 'ls /outside' },
    created_at: '2026-07-03T00:00:00Z',
    ...overrides,
  }
}

describe('ToolApprovalCard — DSN_26 four-button layout', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    const corpStore = useCorpStore()
    corpStore.agents = [
      { id: 'a1', name: 'Alice', role: '工程师', level: 'IC', dept_id: 'd1', provider: 'langchain', model: 'claude-sonnet-4-5', status: 'idle', created_at: '' },
    ]
    vi.clearAllMocks()
  })

  afterEach(() => {
    vi.clearAllMocks()
  })

  function mountCard(approval: ToolApproval, locale = 'zh-CN', resolved: ApprovalDecision | null = null) {
    const i18n = makeI18n(locale)
    return mount(ToolApprovalCard, {
      props: { approval, resolved },
      global: { plugins: [i18n] },
    })
  }

  it('renders all four decision buttons with zh-CN labels', async () => {
    const wrapper = mountCard(makeApproval())
    await flushPromises()
    const text = wrapper.text()
    expect(text).toContain('允许本次')
    expect(text).toContain('允许并记住')
    expect(text).toContain('拒绝本次')
    expect(text).toContain('始终拒绝')
  })

  it('renders all four decision buttons with en-US labels', async () => {
    const wrapper = mountCard(makeApproval(), 'en-US')
    await flushPromises()
    const text = wrapper.text()
    expect(text).toContain('Allow once')
    expect(text).toContain('Allow & remember')
    expect(text).toContain('Deny once')
    expect(text).toContain('Always deny')
  })

  it('clicking allow-once calls resolveToolApproval with decision=allow', async () => {
    mockResolve.mockResolvedValue({ ok: true })
    const wrapper = mountCard(makeApproval())
    await flushPromises()
    const btn = wrapper.findAll('button').find((b) => b.text().includes('允许本次'))!
    await btn.trigger('click')
    await flushPromises()
    expect(mockResolve).toHaveBeenCalledWith('appr-1', 'allow')
  })

  it('clicking allow-and-remember calls resolveToolApproval with decision=always_allow', async () => {
    mockResolve.mockResolvedValue({ ok: true })
    const wrapper = mountCard(makeApproval())
    await flushPromises()
    const btn = wrapper.findAll('button').find((b) => b.text().includes('允许并记住'))!
    await btn.trigger('click')
    await flushPromises()
    expect(mockResolve).toHaveBeenCalledWith('appr-1', 'always_allow')
  })

  it('clicking deny-once calls resolveToolApproval with decision=deny', async () => {
    mockResolve.mockResolvedValue({ ok: true })
    const wrapper = mountCard(makeApproval())
    await flushPromises()
    const btn = wrapper.findAll('button').find((b) => b.text().includes('拒绝本次'))!
    await btn.trigger('click')
    await flushPromises()
    expect(mockResolve).toHaveBeenCalledWith('appr-1', 'deny')
  })

  it('clicking always-deny calls resolveToolApproval with decision=always_deny', async () => {
    mockResolve.mockResolvedValue({ ok: true })
    const wrapper = mountCard(makeApproval())
    await flushPromises()
    const btn = wrapper.findAll('button').find((b) => b.text().includes('始终拒绝'))!
    await btn.trigger('click')
    await flushPromises()
    expect(mockResolve).toHaveBeenCalledWith('appr-1', 'always_deny')
  })

  it('emits resolved event with the decision on success', async () => {
    mockResolve.mockResolvedValue({ ok: true })
    const wrapper = mountCard(makeApproval())
    await flushPromises()
    const btn = wrapper.findAll('button').find((b) => b.text().includes('允许并记住'))!
    await btn.trigger('click')
    await flushPromises()
    const events = wrapper.emitted('resolved')
    expect(events).toBeDefined()
    expect(events![0]).toEqual(['appr-1', 'always_allow'])
  })

  it('displays the boundary_key when present', async () => {
    const wrapper = mountCard(makeApproval({ boundary_key: '/outside/A' }))
    await flushPromises()
    expect(wrapper.text()).toContain('/outside/A')
  })

  it('does not display boundary line when boundary_key is absent', async () => {
    const wrapper = mountCard(makeApproval())
    await flushPromises()
    expect(wrapper.text()).not.toContain('boundary:')
  })

  it('shows the resolved indicator with the chosen decision label', async () => {
    const wrapper = mountCard(makeApproval(), 'zh-CN', 'always_allow')
    await flushPromises()
    expect(wrapper.text()).toContain('允许并记住')
    // Buttons should be hidden when resolved
    const buttons = wrapper.findAll('button')
    expect(buttons.filter((b) => b.text().includes('允许本次'))).toHaveLength(0)
  })

  it('marks allow-and-remember as the primary button (recommended action)', async () => {
    const wrapper = mountCard(makeApproval())
    await flushPromises()
    const primaryBtn = wrapper.find('button.btn-primary')
    expect(primaryBtn.exists()).toBe(true)
    expect(primaryBtn.text()).toContain('允许并记住')
  })
})

describe('ToolApprovalCard — resolution submit failure toast (P0)', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    const corpStore = useCorpStore()
    corpStore.agents = [
      { id: 'a1', name: 'Alice', role: '工程师', level: 'IC', dept_id: 'd1', provider: 'langchain', model: 'claude-sonnet-4-5', status: 'idle', created_at: '' },
    ]
    vi.clearAllMocks()
  })

  function mountPendingCard() {
    const i18n = makeI18n('zh-CN')
    return mount(ToolApprovalCard, {
      props: { approval: makeApproval(), resolved: null },
      global: { plugins: [i18n] },
    })
  }

  it('pushes an error toast when resolveToolApproval rejects, and keeps the card retryable', async () => {
    mockResolve.mockRejectedValueOnce(new Error('network down'))
    const wrapper = mountPendingCard()
    await flushPromises()

    const btn = wrapper.findAll('button').find((b) => b.text().includes('允许本次'))!
    await btn.trigger('click')
    await flushPromises()

    const toast = useToastStore()
    expect(toast.toasts).toHaveLength(1)
    expect(toast.toasts[0]!.type).toBe('error')
    expect(toast.toasts[0]!.message).toBe('审批提交失败，请重试')

    // The card stays pending: no resolved emit, buttons become clickable again
    expect(wrapper.emitted('resolved')).toBeUndefined()
    expect(btn.attributes('disabled')).toBeUndefined()

    // Retry-success path: click again → call the API again and emit resolved
    mockResolve.mockResolvedValueOnce({ ok: true })
    await btn.trigger('click')
    await flushPromises()
    expect(mockResolve).toHaveBeenCalledTimes(2)
    expect(wrapper.emitted('resolved')).toBeDefined()
  })

  it('does not push an error toast on success', async () => {
    mockResolve.mockResolvedValue({ ok: true })
    const wrapper = mountPendingCard()
    await flushPromises()

    const btn = wrapper.findAll('button').find((b) => b.text().includes('拒绝本次'))!
    await btn.trigger('click')
    await flushPromises()

    expect(useToastStore().toasts).toHaveLength(0)
    expect(wrapper.emitted('resolved')).toBeDefined()
  })
})
