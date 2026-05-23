import { describe, it, expect, vi, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { setActivePinia, createPinia } from 'pinia'
import AISettings from '../AISettings.vue'
import { useSettingsStore } from '@/stores/settings'

vi.mock('@/api/client', () => ({
  getAISettings: vi.fn().mockResolvedValue({ stream_output: true }),
  updateAISettings: vi.fn().mockResolvedValue({ stream_output: false }),
}))

describe('AISettings', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
  })

  it('renders streaming and whole-output radio options', () => {
    const wrapper = mount(AISettings)
    const radios = wrapper.findAll('input[type="radio"]')
    expect(radios.length).toBe(2)
    expect(wrapper.text()).toContain('流式输出')
    expect(wrapper.text()).toContain('整段输出')
  })

  it('streaming radio is checked when streamOutput is true', () => {
    const store = useSettingsStore()
    store.streamOutput = true
    store.loaded = true
    const wrapper = mount(AISettings)
    const radios = wrapper.findAll('input[type="radio"]')
    expect((radios[0].element as HTMLInputElement).checked).toBe(true)
    expect((radios[1].element as HTMLInputElement).checked).toBe(false)
  })

  it('whole-output radio is checked when streamOutput is false', () => {
    const store = useSettingsStore()
    store.streamOutput = false
    store.loaded = true
    const wrapper = mount(AISettings)
    const radios = wrapper.findAll('input[type="radio"]')
    expect((radios[0].element as HTMLInputElement).checked).toBe(false)
    expect((radios[1].element as HTMLInputElement).checked).toBe(true)
  })

  it('shows recommended badge on streaming option', () => {
    const wrapper = mount(AISettings)
    expect(wrapper.text()).toContain('推荐')
  })

  it('calls setStreamOutput when toggling to whole-output', async () => {
    const store = useSettingsStore()
    store.streamOutput = true
    store.loaded = true
    const spy = vi.spyOn(store, 'setStreamOutput').mockResolvedValue()
    const wrapper = mount(AISettings)
    const radios = wrapper.findAll('input[type="radio"]')
    // Click the whole-output radio
    await radios[1].trigger('change')
    await flushPromises()
    expect(spy).toHaveBeenCalledWith(false)
  })
})
