import { describe, it, expect, vi, beforeEach } from 'vitest'
import { mount } from '@vue/test-utils'
import { setActivePinia, createPinia } from 'pinia'
import { createI18n } from 'vue-i18n'
import BootStatusFeed from '../BootStatusFeed.vue'
import { useBootStore } from '@/stores/boot'
import zhCN from '@/i18n/zh-CN'
import enUS from '@/i18n/en-US'

vi.mock('@/api/client', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/api/client')>()
  const auto = Object.fromEntries(Object.keys(actual).map((k) => [k, vi.fn()]))
  return { ...auto, getBootStatus: vi.fn() }
})

function makeI18n(locale: string) {
  return createI18n({ legacy: false, locale, messages: { 'zh-CN': zhCN, 'en-US': enUS } })
}

function mountFeed(locale = 'zh-CN') {
  return mount(BootStatusFeed, { global: { plugins: [makeI18n(locale)] } })
}

function apply(status: Parameters<ReturnType<typeof useBootStore>['applyStatus']>[0]) {
  const store = useBootStore()
  store.applyStatus(status)
  store.loaded = true
  return store
}

describe('BootStatusFeed', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
  })

  it('stays hidden before the boot status is loaded', () => {
    expect(mountFeed().find('[data-testid="boot-feed"]').exists()).toBe(false)
  })

  it('shows the running headline and progress while agents boot', () => {
    apply({
      running: true, total: 3, pending: 2, booted: 1, failed: 0,
      events: [
        { agent_id: 'a1', agent_name: 'Alice', phase: 'booting', timestamp: '2026-12-12T09:00:00Z' },
        { agent_id: 'a2', agent_name: 'Bob', phase: 'ready', timestamp: '2026-12-12T09:00:01Z' },
      ],
    })
    const wrapper = mountFeed()
    expect(wrapper.find('[data-testid="boot-progress"]').text()).toBe('1/3')
    expect(wrapper.text()).toContain('正在启动员工...')
    expect(wrapper.findAll('[data-testid="boot-event"]')).toHaveLength(2)
    expect(wrapper.text()).toContain('启动中')
    expect(wrapper.text()).toContain('已就绪')
  })

  it('shows the done headline once boot finishes', () => {
    apply({
      running: false, total: 2, pending: 0, booted: 2, failed: 0,
      events: [{ agent_id: '', agent_name: '', phase: 'complete', timestamp: '2026-12-12T09:00:02Z' }],
    })
    const wrapper = mountFeed()
    expect(wrapper.text()).toContain('员工启动完成')
    expect(wrapper.text()).toContain('全部就绪')
  })

  it('surfaces a failure count and the error text', () => {
    apply({
      running: false, total: 2, pending: 0, booted: 1, failed: 1,
      events: [{ agent_id: 'a2', agent_name: 'Bob', phase: 'failed', error: 'mcp dial timeout', timestamp: '2026-12-12T09:00:03Z' }],
    })
    const wrapper = mountFeed()
    expect(wrapper.text()).toContain('1 个员工启动失败')
    expect(wrapper.text()).toContain('mcp dial timeout')
  })

  it('collapses and expands the event list', async () => {
    apply({
      running: true, total: 1, pending: 1, booted: 0, failed: 0,
      events: [{ agent_id: 'a1', agent_name: 'Alice', phase: 'booting', timestamp: '2026-12-12T09:00:00Z' }],
    })
    const wrapper = mountFeed()
    expect(wrapper.findAll('[data-testid="boot-event"]')).toHaveLength(1)
    await wrapper.find('[data-testid="boot-toggle"]').trigger('click')
    expect(wrapper.findAll('[data-testid="boot-event"]')).toHaveLength(0)
    await wrapper.find('[data-testid="boot-toggle"]').trigger('click')
    expect(wrapper.findAll('[data-testid="boot-event"]')).toHaveLength(1)
  })

  it('uses English labels under en-US', () => {
    apply({
      running: true, total: 2, pending: 1, booted: 1, failed: 0,
      events: [{ agent_id: 'a1', agent_name: 'Alice', phase: 'booting', timestamp: '2026-12-12T09:00:00Z' }],
    })
    const wrapper = mountFeed('en-US')
    expect(wrapper.text()).toContain('Boot events')
    expect(wrapper.text()).toContain('Starting agents...')
    expect(wrapper.text()).toContain('Booting')
    expect(wrapper.text()).not.toContain('启动中')
  })
})
