import { describe, it, expect } from 'vitest'
import { mount } from '@vue/test-utils'
import { h } from 'vue'
import { Users } from 'lucide-vue-next'
import KpiCard from '../KpiCard.vue'

describe('KpiCard', () => {
  it('renders the label and main value', () => {
    const wrapper = mount(KpiCard, {
      props: { icon: Users, color: 'primary', label: 'Agent 总数', value: 12 },
    })
    expect(wrapper.text()).toContain('Agent 总数')
    expect(wrapper.text()).toContain('12')
  })

  it('renders the icon component', () => {
    const wrapper = mount(KpiCard, {
      props: { icon: Users, color: 'primary', label: 'X', value: 1 },
    })
    expect(wrapper.findComponent(Users).exists()).toBe(true)
  })

  it('applies the correct color tile class', () => {
    const wrapper = mount(KpiCard, {
      props: { icon: Users, color: 'success', label: 'X', value: 1 },
    })
    const tile = wrapper.find('.w-9')
    expect(tile.classes()).toContain('bg-success/15')
    expect(tile.classes()).toContain('text-success')
  })

  it('renders the sub slot when provided', () => {
    const wrapper = mount(KpiCard, {
      props: { icon: Users, color: 'primary', label: 'X', value: 1 },
      slots: {
        sub: () => h('div', { class: 'sub-content' }, '副信息'),
      },
    })
    expect(wrapper.find('.sub-content').exists()).toBe(true)
    expect(wrapper.text()).toContain('副信息')
  })

  it('omits the sub region when no slot is provided', () => {
    const wrapper = mount(KpiCard, {
      props: { icon: Users, color: 'primary', label: 'X', value: 1 },
    })
    expect(wrapper.find('.sub-content').exists()).toBe(false)
  })

  it('supports string values', () => {
    const wrapper = mount(KpiCard, {
      props: { icon: Users, color: 'info', label: '最近活跃', value: '5分钟前' },
    })
    expect(wrapper.text()).toContain('5分钟前')
  })
})
