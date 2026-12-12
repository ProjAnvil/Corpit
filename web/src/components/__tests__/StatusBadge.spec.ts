import { describe, it, expect } from 'vitest'
import { mount } from '@vue/test-utils'
import StatusBadge from '../StatusBadge.vue'

describe('StatusBadge', () => {
  const statuses = [
    { status: 'idle', label: '空闲', badgeClass: 'badge-success' },
    { status: 'thinking', label: '思考中', badgeClass: 'badge-warning' },
    { status: 'speaking', label: '发言中', badgeClass: 'badge-info' },
    { status: 'offline', label: '离线', badgeClass: 'badge-ghost' },
  ]

  for (const { status, label, badgeClass } of statuses) {
    it(`renders "${label}" for status "${status}"`, () => {
      const wrapper = mount(StatusBadge, { props: { status } })
      expect(wrapper.text()).toContain(label)
      expect(wrapper.find('.badge').classes()).toContain(badgeClass)
    })
  }

  it('renders raw status string for unknown status', () => {
    const wrapper = mount(StatusBadge, { props: { status: 'custom-state' } })
    expect(wrapper.text()).toContain('custom-state')
    expect(wrapper.find('.badge').classes()).toContain('badge-ghost')
  })

  it('renders the status indicator dot', () => {
    const wrapper = mount(StatusBadge, { props: { status: 'idle' } })
    const dot = wrapper.find('.rounded-full')
    expect(dot.exists()).toBe(true)
  })

  it('applies animate-pulse for thinking status', () => {
    const wrapper = mount(StatusBadge, { props: { status: 'thinking' } })
    const dot = wrapper.find('.rounded-full')
    expect(dot.classes()).toContain('animate-pulse')
  })

  it('applies animate-pulse for speaking status', () => {
    const wrapper = mount(StatusBadge, { props: { status: 'speaking' } })
    const dot = wrapper.find('.rounded-full')
    expect(dot.classes()).toContain('animate-pulse')
  })

  it('does not apply animate-pulse for idle status', () => {
    const wrapper = mount(StatusBadge, { props: { status: 'idle' } })
    const dot = wrapper.find('.rounded-full')
    expect(dot.classes()).not.toContain('animate-pulse')
  })

  it('shows a warning badge for an agent with no bound model service', () => {
    const wrapper = mount(StatusBadge, { props: { status: 'idle', serviceBound: false } })
    expect(wrapper.find('.badge').classes()).toContain('badge-warning')
    expect(wrapper.find('.badge').classes()).not.toContain('badge-success')
    expect(wrapper.text()).toContain('未分配服务')
  })

  it('keeps the unassigned warning badge even when runtime status is active', () => {
    const wrapper = mount(StatusBadge, { props: { status: 'thinking', serviceBound: false } })
    expect(wrapper.find('.badge').classes()).toContain('badge-warning')
    expect(wrapper.text()).toContain('未分配服务')
    expect(wrapper.find('.rounded-full').classes()).not.toContain('animate-pulse')
  })

  it('keeps the runtime badge when a model service is bound', () => {
    const wrapper = mount(StatusBadge, { props: { status: 'idle', serviceBound: true } })
    expect(wrapper.find('.badge').classes()).toContain('badge-success')
    expect(wrapper.text()).toContain('空闲')
  })
})
