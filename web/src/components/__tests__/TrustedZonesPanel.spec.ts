import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import TrustedZonesPanel from '../TrustedZonesPanel.vue'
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

    listTrustedZones: vi.fn(),
    removeTrustedZone: vi.fn(),

  }
})

import { listTrustedZones, removeTrustedZone } from '@/api/client'

const mockList = vi.mocked(listTrustedZones)
const mockRemove = vi.mocked(removeTrustedZone)

function makeI18n(locale = 'zh-CN') {
  return createI18n({
    legacy: false,
    locale,
    messages: { 'zh-CN': zhCN, 'en-US': enUS },
  })
}

function mountPanel(agentId = 'agent-1', locale = 'zh-CN') {
  return mount(TrustedZonesPanel, {
    props: { agentId },
    global: { plugins: [makeI18n(locale)] },
  })
}

describe('TrustedZonesPanel — DSN_26 L3 visualization', () => {
  beforeEach(() => {
    vi.clearAllMocks()
  })

  afterEach(() => {
    vi.clearAllMocks()
  })

  it('fetches zones for the given agent on mount', async () => {
    mockList.mockResolvedValue({ zones: [], permission_label: {} })
    mountPanel('agent-7')
    await flushPromises()
    expect(mockList).toHaveBeenCalledWith('agent-7')
  })

  it('shows empty state when there are no zones', async () => {
    mockList.mockResolvedValue({ zones: [], permission_label: {} })
    const wrapper = mountPanel()
    await flushPromises()
    expect(wrapper.text()).toContain('暂无授权边界目录')
  })

  it('renders zone paths, descriptions, recursive badge and permission label', async () => {
    mockList.mockResolvedValue({
      zones: [
        {
          id: 'z1',
          agent_id: 'a1',
          zone_path: '/outside/approved',
          permissions: 2,
          recursive: true,
          description: 'user-approved boundary',
        },
      ],
      permission_label: { z1: 'w' },
    })
    const wrapper = mountPanel()
    await flushPromises()

    expect(wrapper.text()).toContain('/outside/approved')
    expect(wrapper.text()).toContain('user-approved boundary')
    expect(wrapper.text()).toContain('递归')
    // Permission label badge
    expect(wrapper.text()).toContain('w')
  })

  it('removes a zone by calling removeTrustedZone then re-fetches', async () => {
    // First load returns one zone; after remove the re-fetch returns empty.
    mockList
      .mockResolvedValueOnce({
        zones: [
          {
            id: 'z1',
            agent_id: 'a1',
            zone_path: '/outside/x',
            permissions: 2,
            recursive: false,
          },
        ],
        permission_label: { z1: 'w' },
      })
      .mockResolvedValueOnce({ zones: [], permission_label: {} })
    mockRemove.mockResolvedValue({ ok: true })

    const wrapper = mountPanel('a1')
    await flushPromises()

    const removeBtn = wrapper.find('button[title="移除"]')
    expect(removeBtn.exists()).toBe(true)
    await removeBtn.trigger('click')
    await flushPromises()

    expect(mockRemove).toHaveBeenCalledWith('a1', 'z1')
    // listTrustedZones called twice: initial mount + post-remove refresh.
    expect(mockList).toHaveBeenCalledTimes(2)
    // Zone disappeared after refresh.
    expect(wrapper.text()).not.toContain('/outside/x')
  })

  it('shows error message when fetch fails', async () => {
    mockList.mockRejectedValue(new Error('network down'))
    const wrapper = mountPanel()
    await flushPromises()

    expect(wrapper.text()).toContain('network down')
  })

  it('prompts to pick an agent when agentId is empty', async () => {
    mockList.mockResolvedValue({ zones: [], permission_label: {} })
    const wrapper = mountPanel('')
    await flushPromises()

    expect(wrapper.text()).toContain('请选择一个 Agent')
    // Must NOT have called listTrustedZones (no agent context).
    expect(mockList).not.toHaveBeenCalled()
  })

  it('renders en-US labels', async () => {
    mockList.mockResolvedValue({ zones: [], permission_label: {} })
    const wrapper = mountPanel('a1', 'en-US')
    await flushPromises()
    expect(wrapper.text()).toContain('No authorized boundary directories')
  })
})
