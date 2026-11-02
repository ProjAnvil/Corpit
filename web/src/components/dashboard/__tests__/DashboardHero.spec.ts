import { describe, it, expect } from 'vitest'
import { mount } from '@vue/test-utils'
import DashboardHero from '../DashboardHero.vue'
import type { Corp, Agent, Department } from '@/types'
import type { StatusDistribution } from '@/composables/useDashboardMetrics'
import type { MessagePreview } from '@/stores/rooms'

describe('DashboardHero', () => {
  function makeCorp(partial: Partial<Corp> = {}): Corp {
    return {
      id: 'c1',
      name: 'Acme AI Studio',
      mission: '打造下一代 AI 产品研发团队',
      status: 'running',
      created_at: new Date(Date.now() - 47 * 86_400_000).toISOString(),
      ...partial,
    }
  }

  function makeAgent(partial: Partial<Agent> = {}): Agent {
    return {
      id: 'a1', name: 'A', role: 'engineer', level: 'IC', dept_id: '',
      provider: '', model: '', status: 'idle', created_at: '',
      ...partial,
    }
  }

  const baseStatusDist: StatusDistribution = {
    total: 12,
    slices: [
      { key: 'idle', label: '空闲', count: 9, fraction: 9 / 12, colorClass: 'stroke-success' },
      { key: 'thinking', label: '思考中', count: 2, fraction: 2 / 12, colorClass: 'stroke-warning' },
      { key: 'speaking', label: '发言中', count: 1, fraction: 1 / 12, colorClass: 'stroke-info' },
    ],
  }

  it('renders the corp name as the primary title', () => {
    const wrapper = mount(DashboardHero, {
      props: {
        corp: makeCorp(),
        agents: [],
        departments: [],
        statusDistribution: baseStatusDist,
        lastMessages: new Map(),
      },
    })
    expect(wrapper.find('h1').text()).toBe('Acme AI Studio')
  })

  it('renders the mission statement', () => {
    const wrapper = mount(DashboardHero, {
      props: {
        corp: makeCorp(),
        agents: [],
        departments: [],
        statusDistribution: baseStatusDist,
        lastMessages: new Map(),
      },
    })
    expect(wrapper.text()).toContain('打造下一代 AI 产品研发团队')
  })

  it('renders an em-dash placeholder when corp name is empty', () => {
    const wrapper = mount(DashboardHero, {
      props: {
        corp: makeCorp({ name: '  ' }),
        agents: [],
        departments: [],
        statusDistribution: baseStatusDist,
        lastMessages: new Map(),
      },
    })
    expect(wrapper.find('h1').text()).toBe('—')
  })

  it('shows the running-days count derived from created_at', () => {
    const wrapper = mount(DashboardHero, {
      props: {
        corp: makeCorp(),
        agents: [],
        departments: [],
        statusDistribution: baseStatusDist,
        lastMessages: new Map(),
      },
    })
    expect(wrapper.text()).toContain('已运行 47 天')
  })

  it('maps running status to badge-success', () => {
    const wrapper = mount(DashboardHero, {
      props: {
        corp: makeCorp({ status: 'running' }),
        agents: [],
        departments: [],
        statusDistribution: baseStatusDist,
        lastMessages: new Map(),
      },
    })
    const badge = wrapper.find('[data-testid="hero-status-badge"]')
    expect(badge.classes()).toContain('badge-success')
    expect(badge.text()).toContain('运行中')
  })

  it('maps paused status to badge-warning', () => {
    const wrapper = mount(DashboardHero, {
      props: {
        corp: makeCorp({ status: 'paused' }),
        agents: [],
        departments: [],
        statusDistribution: baseStatusDist,
        lastMessages: new Map(),
      },
    })
    const badge = wrapper.find('[data-testid="hero-status-badge"]')
    expect(badge.classes()).toContain('badge-warning')
  })

  it('maps unknown status to badge-ghost', () => {
    const wrapper = mount(DashboardHero, {
      props: {
        corp: makeCorp({ status: 'weird' }),
        agents: [],
        departments: [],
        statusDistribution: baseStatusDist,
        lastMessages: new Map(),
      },
    })
    const badge = wrapper.find('[data-testid="hero-status-badge"]')
    expect(badge.classes()).toContain('badge-ghost')
  })

  it('renders 4 pulse items', () => {
    const wrapper = mount(DashboardHero, {
      props: {
        corp: makeCorp(),
        agents: [makeAgent({ id: '1' }), makeAgent({ id: '2' })],
        departments: [{ id: 'd1', name: 'Eng', created_at: '' }],
        statusDistribution: { total: 2, slices: [
          { key: 'idle', label: '空闲', count: 1, fraction: 0.5, colorClass: 'stroke-success' },
          { key: 'thinking', label: '思考中', count: 1, fraction: 0.5, colorClass: 'stroke-warning' },
        ] },
        lastMessages: new Map(),
      },
    })
    const pulses = wrapper.findAll('[data-pulse-index]')
    expect(pulses).toHaveLength(4)
    // Pulse #0 is Agent count = 2.
    expect(pulses[0]!.text()).toContain('2')
    // Pulse #2 is dept count = 1.
    expect(pulses[2]!.text()).toContain('1')
  })

  it("does NOT show a today's message count pulse (DSN_29 §6.1 audit note)", () => {
    const wrapper = mount(DashboardHero, {
      props: {
        corp: makeCorp(),
        agents: [],
        departments: [],
        statusDistribution: baseStatusDist,
        lastMessages: new Map(),
      },
    })
    // The pulse row should show the last-active label, not a today-message number.
    expect(wrapper.text()).toContain('最近活跃')
    expect(wrapper.text()).not.toMatch(/今日.*条/)
  })

  it('shows the last-active relative time when lastMessages has entries', () => {
    const map = new Map<string, MessagePreview>([
      ['r1', { content: 'hi', sender_id: 's1', created_at: new Date(Date.now() - 5 * 60_000).toISOString() }],
    ])
    const wrapper = mount(DashboardHero, {
      props: {
        corp: makeCorp(),
        agents: [],
        departments: [],
        statusDistribution: baseStatusDist,
        lastMessages: map,
      },
    })
    expect(wrapper.text()).toContain('5分钟前')
  })

  it('shows the no-activity hint when lastMessages is empty', () => {
    const wrapper = mount(DashboardHero, {
      props: {
        corp: makeCorp(),
        agents: [],
        departments: [],
        statusDistribution: baseStatusDist,
        lastMessages: new Map(),
      },
    })
    expect(wrapper.text()).toContain('暂无活动')
  })
})
