import { describe, it, expect } from 'vitest'
import { mount } from '@vue/test-utils'
import StatusDonutChart from '../StatusDonutChart.vue'
import type { StatusSlice } from '@/composables/useDashboardMetrics'

describe('StatusDonutChart', () => {
  function makeSlices(): StatusSlice[] {
    return [
      { key: 'idle', label: '空闲', count: 9, fraction: 9 / 12, colorClass: 'stroke-success' },
      { key: 'thinking', label: '思考中', count: 2, fraction: 2 / 12, colorClass: 'stroke-warning' },
      { key: 'speaking', label: '发言中', count: 1, fraction: 1 / 12, colorClass: 'stroke-info' },
    ]
  }

  it('renders the center total', () => {
    const wrapper = mount(StatusDonutChart, {
      props: { slices: makeSlices(), total: 12 },
    })
    expect(wrapper.text()).toContain('12')
  })

  it('renders one <circle> per slice with the daisyUI semantic color class', () => {
    const wrapper = mount(StatusDonutChart, {
      props: { slices: makeSlices(), total: 12 },
    })
    const circles = wrapper.findAll('circle[data-segment]')
    expect(circles).toHaveLength(3)
    expect(circles[0]!.classes()).toContain('stroke-success')
    expect(circles[1]!.classes()).toContain('stroke-warning')
    expect(circles[2]!.classes()).toContain('stroke-info')
  })

  it('each segment circle carries a stroke-dasharray attribute', () => {
    const wrapper = mount(StatusDonutChart, {
      props: { slices: makeSlices(), total: 12 },
    })
    const circles = wrapper.findAll('circle[data-segment]')
    for (const c of circles) {
      const da = c.attributes('stroke-dasharray')
      expect(da).toBeTruthy()
      // Format: "<segmentLen> <gapLen>"
      expect(da!).toMatch(/^\d+(\.\d+)? \d+(\.\d+)?$/)
    }
  })

  it('renders the legend with label + count + percentage', () => {
    const wrapper = mount(StatusDonutChart, {
      props: { slices: makeSlices(), total: 12 },
    })
    const text = wrapper.text()
    expect(text).toContain('空闲')
    expect(text).toContain('思考中')
    expect(text).toContain('发言中')
    // Percentages (rounded): 75%, 17%, 8%
    expect(text).toContain('75%')
  })

  it('shows the empty state when total is 0', () => {
    const wrapper = mount(StatusDonutChart, {
      props: { slices: [], total: 0 },
    })
    expect(wrapper.text()).toContain('暂无 Agent 数据')
    // No segment circles rendered.
    expect(wrapper.findAll('circle[data-segment]')).toHaveLength(0)
  })

  it('renders the background track circle with stroke-base-300', () => {
    const wrapper = mount(StatusDonutChart, {
      props: { slices: makeSlices(), total: 12 },
    })
    const track = wrapper.find('circle.stroke-base-300')
    expect(track.exists()).toBe(true)
  })
})
