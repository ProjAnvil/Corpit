import { describe, it, expect, beforeEach } from 'vitest'
import { mount } from '@vue/test-utils'
import { setActivePinia, createPinia } from 'pinia'
import ToastHost from '../ToastHost.vue'
import { useToastStore } from '@/stores/toast'

describe('ToastHost', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
  })

  it('renders nothing when there are no toasts', () => {
    const wrapper = mount(ToastHost)
    expect(wrapper.find('.toast').exists()).toBe(false)
  })

  it('renders toast container with daisyUI positioning classes', () => {
    const store = useToastStore()
    store.push('hi')
    const wrapper = mount(ToastHost)
    const container = wrapper.find('.toast')
    expect(container.exists()).toBe(true)
    expect(container.classes()).toContain('toast-bottom')
    expect(container.classes()).toContain('toast-end')
  })

  it('renders each toast with the matching alert class', () => {
    const store = useToastStore()
    store.push('普通信息')
    store.push('成功了', 'success')
    store.push('出错了', 'error')
    const wrapper = mount(ToastHost)

    const alerts = wrapper.findAll('.alert')
    expect(alerts).toHaveLength(3)
    expect(alerts[0]!.classes()).toContain('alert-info')
    expect(alerts[0]!.text()).toContain('普通信息')
    expect(alerts[1]!.classes()).toContain('alert-success')
    expect(alerts[1]!.text()).toContain('成功了')
    expect(alerts[2]!.classes()).toContain('alert-error')
    expect(alerts[2]!.text()).toContain('出错了')
  })

  it('dismisses a toast on click', async () => {
    const store = useToastStore()
    store.push('点我关闭', 'info', 60_000)
    const wrapper = mount(ToastHost)

    await wrapper.find('.alert').trigger('click')
    expect(store.toasts).toHaveLength(0)
    expect(wrapper.find('.alert').exists()).toBe(false)
  })
})
