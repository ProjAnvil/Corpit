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
})
