import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import SessionRulesPanel from '../SessionRulesPanel.vue'
import zhCN from '@/i18n/zh-CN'
import enUS from '@/i18n/en-US'

vi.mock('@/api/client', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/api/client')>()
  // Anything this test does not stub explicitly becomes a vi.fn() instead
  // of the real client: a missed stub then fails loudly rather than
  // firing a real request that the store may swallow.
  const auto = Object.fromEntries(Object.keys(actual).map((k) => [k, vi.fn()]))
  return {
    ...auto,

    listApprovalRules: vi.fn(),
    removeApprovalRule: vi.fn(),

  }
})

import { listApprovalRules, removeApprovalRule } from '@/api/client'

const mockList = vi.mocked(listApprovalRules)
const mockRemove = vi.mocked(removeApprovalRule)

function makeI18n(locale = 'zh-CN') {
  return createI18n({
    legacy: false,
    locale,
    messages: { 'zh-CN': zhCN, 'en-US': enUS },
  })
}

function mountPanel(locale = 'zh-CN') {
  return mount(SessionRulesPanel, {
    global: { plugins: [makeI18n(locale)] },
  })
}

describe('SessionRulesPanel — DSN_26 L2 visualization', () => {
  beforeEach(() => {
    vi.clearAllMocks()
  })

  afterEach(() => {
    vi.clearAllMocks()
  })

  it('shows empty state when there are no rules', async () => {
    mockList.mockResolvedValue({ rules: [] })
    const wrapper = mountPanel()
    await flushPromises()
    expect(wrapper.text()).toContain('暂无 session 规则')
  })

  it('renders tool-scoped and boundary-scoped rules', async () => {
    mockList.mockResolvedValue({
      rules: [
        { id: 'r1', tool_name: 'Bash', decision: 'always_allow', agent_id: 'a1' },
        { id: 'r2', tool_name: 'Write', decision: 'always_deny', agent_id: 'a2', boundary_key: '/outside/A' },
      ],
    })
    const wrapper = mountPanel()
    await flushPromises()
    expect(wrapper.text()).toContain('Bash')
    expect(wrapper.text()).toContain('Write')
    expect(wrapper.text()).toContain('/outside/A')
    // Tool-scoped badge
    expect(wrapper.text()).toContain('工具级')
  })

  it('removes a rule by calling removeApprovalRule', async () => {
    mockList.mockResolvedValue({
      rules: [
        { id: 'r1', tool_name: 'Bash', decision: 'always_allow', agent_id: 'a1' },
      ],
    })
    mockRemove.mockResolvedValue({ ok: true })
    const wrapper = mountPanel()
    await flushPromises()

    const removeBtn = wrapper.find('button[title="清除"]')
    expect(removeBtn.exists()).toBe(true)
    await removeBtn.trigger('click')
    await flushPromises()

    expect(mockRemove).toHaveBeenCalledWith('r1')
    // Rule should disappear from the list
    expect(wrapper.text()).not.toContain('Bash')
  })

  it('shows success and always_deny badges with correct classes', async () => {
    mockList.mockResolvedValue({
      rules: [
        { id: 'r1', tool_name: 'Bash', decision: 'always_allow', agent_id: 'a1' },
        { id: 'r2', tool_name: 'Write', decision: 'always_deny', agent_id: 'a2' },
      ],
    })
    const wrapper = mountPanel()
    await flushPromises()

    const successBadge = wrapper.find('.badge-success')
    const errorBadge = wrapper.find('.badge-error')
    expect(successBadge.exists()).toBe(true)
    expect(errorBadge.exists()).toBe(true)
  })

  it('renders en-US labels', async () => {
    mockList.mockResolvedValue({ rules: [] })
    const wrapper = mountPanel('en-US')
    await flushPromises()
    expect(wrapper.text()).toContain('No session rules')
  })
})
