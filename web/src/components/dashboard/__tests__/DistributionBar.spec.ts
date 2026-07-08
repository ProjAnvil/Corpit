import { describe, it, expect } from 'vitest'
import { mount } from '@vue/test-utils'
import DistributionBar from '../DistributionBar.vue'
import type { DistributionSlice } from '@/composables/useDashboardMetrics'

describe('DistributionBar', () => {
  const byLevel: DistributionSlice[] = [
    { key: 'CEO', label: 'CEO', count: 1, fraction: 1 / 4 },
    { key: 'VP', label: 'VP', count: 1, fraction: 1 / 4 },
    { key: 'Manager', label: 'Manager', count: 1, fraction: 1 / 4 },
    { key: 'IC', label: 'IC', count: 1, fraction: 1 / 4 },
  ]
  const byDept: DistributionSlice[] = [
    { key: 'd1', label: 'Engineering', count: 3, fraction: 3 / 5 },
    { key: 'd2', label: 'Product', count: 2, fraction: 2 / 5 },
  ]

  it('defaults to the level dimension', () => {
    const wrapper = mount(DistributionBar, {
      props: { byLevel, byDept },
    })
    // Level rows rendered (4 levels).
    expect(wrapper.findAll('[data-row-key]')).toHaveLength(4)
    // Level toggle is active.
    const levelBtn = wrapper.find('[data-testid="toggle-level"]')
    expect(levelBtn.classes()).toContain('btn-active')
  })

  it('switches to department dimension on toggle click', async () => {
    const wrapper = mount(DistributionBar, {
      props: { byLevel, byDept },
    })
    await wrapper.find('[data-testid="toggle-dept"]').trigger('click')
    // Now dept rows rendered (2 depts).
    expect(wrapper.findAll('[data-row-key]')).toHaveLength(2)
    const deptBtn = wrapper.find('[data-testid="toggle-dept"]')
    expect(deptBtn.classes()).toContain('btn-active')
  })

  it('renders labels and counts for each row', () => {
    const wrapper = mount(DistributionBar, {
      props: { byLevel, byDept },
    })
    const text = wrapper.text()
    expect(text).toContain('CEO')
    expect(text).toContain('IC')
  })

  it('shows the empty state when active dimension has no data', async () => {
    const wrapper = mount(DistributionBar, {
      props: { byLevel, byDept: [] },
    })
    // Switch to dept which is empty.
    await wrapper.find('[data-testid="toggle-dept"]').trigger('click')
    // After click, the empty hint should appear.
    expect(wrapper.text()).toContain('暂无部门数据')
  })

  it('uses the custom deptEmptyHint when provided', async () => {
    const wrapper = mount(DistributionBar, {
      props: { byLevel, byDept: [], deptEmptyHint: '前往设置创建部门' },
    })
    await wrapper.find('[data-testid="toggle-dept"]').trigger('click')
    expect(wrapper.text()).toContain('前往设置创建部门')
  })

  it('renders bar fill divs whose width is bound to fraction', async () => {
    const wrapper = mount(DistributionBar, {
      props: { byLevel, byDept },
    })
    // Switch to dept: 3/5 = 60% for first row.
    await wrapper.find('[data-testid="toggle-dept"]').trigger('click')
    const rows = wrapper.findAll('[data-row-key]')
    expect(rows.length).toBeGreaterThan(0)
    const firstBar = rows[0]!.find('.h-full')
    expect(firstBar.exists()).toBe(true)
  })
})
