import { describe, it, expect } from 'vitest'
import { mount } from '@vue/test-utils'
import DashboardCtaBar from '../DashboardCtaBar.vue'

describe('DashboardCtaBar', () => {
  it('renders three CTA buttons', () => {
    const wrapper = mount(DashboardCtaBar)
    expect(wrapper.find('[data-testid="cta-create"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="cta-team"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="cta-tasks"]').exists()).toBe(true)
  })

  it('primary CTA uses btn-primary', () => {
    const wrapper = mount(DashboardCtaBar)
    expect(wrapper.find('[data-testid="cta-create"]').classes()).toContain('btn-primary')
  })

  it('view-team CTA uses btn-outline', () => {
    const wrapper = mount(DashboardCtaBar)
    expect(wrapper.find('[data-testid="cta-team"]').classes()).toContain('btn-outline')
  })

  it('view-tasks CTA uses btn-ghost', () => {
    const wrapper = mount(DashboardCtaBar)
    expect(wrapper.find('[data-testid="cta-tasks"]').classes()).toContain('btn-ghost')
  })

  it('emits create when the primary CTA is clicked', async () => {
    const wrapper = mount(DashboardCtaBar)
    await wrapper.find('[data-testid="cta-create"]').trigger('click')
    expect(wrapper.emitted('create')).toBeTruthy()
    expect(wrapper.emitted('create')).toHaveLength(1)
  })

  it('emits navigate with /agents when view-team is clicked', async () => {
    const wrapper = mount(DashboardCtaBar)
    await wrapper.find('[data-testid="cta-team"]').trigger('click')
    expect(wrapper.emitted('navigate')).toBeTruthy()
    expect(wrapper.emitted('navigate')![0]).toEqual(['/agents'])
  })

  it('emits navigate with /tasks when view-tasks is clicked', async () => {
    const wrapper = mount(DashboardCtaBar)
    await wrapper.find('[data-testid="cta-tasks"]').trigger('click')
    expect(wrapper.emitted('navigate')![0]).toEqual(['/tasks'])
  })
})
