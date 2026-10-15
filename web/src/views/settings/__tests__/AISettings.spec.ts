import { describe, it, expect, vi, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { setActivePinia, createPinia } from 'pinia'
import AISettings from '../AISettings.vue'
import { useSettingsStore } from '@/stores/settings'

vi.mock('@/api/client', () => ({
  getAISettings: vi.fn().mockResolvedValue({
    stream_output: true,
    agent_backend: 'langchain',
    langchain_partner: 'anthropic',
  }),
  updateAISettings: vi.fn().mockResolvedValue({
    stream_output: false,
    agent_backend: 'langchain',
    langchain_partner: 'anthropic',
  }),
}))

describe('AISettings', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
  })

  it('renders streaming and whole-output radio options', () => {
    const wrapper = mount(AISettings)
    const radios = wrapper.findAll('input[name="output-mode"]')
    expect(radios.length).toBe(2)
    expect(wrapper.text()).toContain('流式输出')
    expect(wrapper.text()).toContain('整段输出')
  })

  it('streaming radio is checked when streamOutput is true', () => {
    const store = useSettingsStore()
    store.streamOutput = true
    store.loaded = true
    const wrapper = mount(AISettings)
    const radios = wrapper.findAll('input[name="output-mode"]')
    expect((radios[0]!.element as HTMLInputElement).checked).toBe(true)
    expect((radios[1]!.element as HTMLInputElement).checked).toBe(false)
  })

  it('whole-output radio is checked when streamOutput is false', () => {
    const store = useSettingsStore()
    store.streamOutput = false
    store.loaded = true
    const wrapper = mount(AISettings)
    const radios = wrapper.findAll('input[name="output-mode"]')
    expect((radios[0]!.element as HTMLInputElement).checked).toBe(false)
    expect((radios[1]!.element as HTMLInputElement).checked).toBe(true)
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
    const radios = wrapper.findAll('input[name="output-mode"]')
    // Click the whole-output radio
    await radios[1]!.trigger('change')
    await flushPromises()
    expect(spy).toHaveBeenCalledWith(false)
  })

  // DSN_45: langchain is the sole engine; the Claude Agent SDK card is gone
  // and there is no backend radio left to click.
  it('renders the single langchain engine card', () => {
    const store = useSettingsStore()
    store.agentBackend = 'langchain'
    store.loaded = true
    const wrapper = mount(AISettings)
    expect(wrapper.text()).toContain('代理引擎')
    expect(wrapper.text()).toContain('LangChain')
    expect(wrapper.text()).not.toContain('Claude Agent SDK')
    expect(wrapper.findAll('input[name="agent-backend"]').length).toBe(0)
  })

  it('always shows the partner cards', () => {
    const store = useSettingsStore()
    store.agentBackend = 'langchain'
    store.loaded = true
    const wrapper = mount(AISettings)
    expect(wrapper.findAll('input[name="langchain-partner"]').length).toBe(4)
  })

  it('shows partner cards when langchain is selected', () => {
    const store = useSettingsStore()
    store.agentBackend = 'langchain'
    store.langChainPartner = 'openai'
    store.loaded = true
    const wrapper = mount(AISettings)
    expect(wrapper.text()).toContain('模型后端')
    const radios = wrapper.findAll('input[name="langchain-partner"]')
    expect(radios.length).toBe(4)
    expect(wrapper.text()).toContain('Anthropic')
    expect(wrapper.text()).toContain('OpenAI')
    expect(wrapper.text()).toContain('Ollama')
    expect(wrapper.text()).toContain('Google Gemini')
    expect((radios[1]!.element as HTMLInputElement).checked).toBe(true)
  })

  it('calls setLangChainPartner when selecting a partner', async () => {
    const store = useSettingsStore()
    store.agentBackend = 'langchain'
    store.langChainPartner = 'anthropic'
    store.loaded = true
    const spy = vi.spyOn(store, 'setLangChainPartner').mockResolvedValue()
    const wrapper = mount(AISettings)
    const radios = wrapper.findAll('input[name="langchain-partner"]')
    await radios[2]!.trigger('change')
    await flushPromises()
    expect(spy).toHaveBeenCalledWith('ollama')
  })

  it('saves the partner through updateAISettings', async () => {
    const { updateAISettings } = await import('@/api/client')
    const store = useSettingsStore()
    store.agentBackend = 'langchain'
    store.loaded = true
    const wrapper = mount(AISettings)
    const partnerRadios = wrapper.findAll('input[name="langchain-partner"]')
    expect(partnerRadios.length).toBe(4)
    await partnerRadios[2]!.trigger('change')
    await flushPromises()
    expect(updateAISettings).toHaveBeenCalledWith({ langchain_partner: 'ollama' })
  })
})
