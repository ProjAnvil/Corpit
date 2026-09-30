import { describe, it, expect, vi, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { setActivePinia, createPinia } from 'pinia'
import AISettings from '../AISettings.vue'
import { useSettingsStore } from '@/stores/settings'

vi.mock('@/api/client', () => ({
  getAISettings: vi.fn().mockResolvedValue({
    stream_output: true,
    agent_backend: 'claude_sdk',
    langchain_partner: 'anthropic',
  }),
  updateAISettings: vi.fn().mockResolvedValue({
    stream_output: false,
    agent_backend: 'claude_sdk',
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

  it('renders agent backend cards', () => {
    const store = useSettingsStore()
    store.agentBackend = 'claude_sdk'
    store.loaded = true
    const wrapper = mount(AISettings)
    expect(wrapper.text()).toContain('代理引擎')
    expect(wrapper.text()).toContain('Claude Agent SDK')
    expect(wrapper.text()).toContain('LangChain')
    expect(wrapper.text()).toContain('默认')
    const radios = wrapper.findAll('input[name="agent-backend"]')
    expect(radios.length).toBe(2)
    expect((radios[0]!.element as HTMLInputElement).checked).toBe(true)
    expect((radios[1]!.element as HTMLInputElement).checked).toBe(false)
  })

  it('hides partner cards unless langchain is selected', () => {
    const store = useSettingsStore()
    store.agentBackend = 'claude_sdk'
    store.loaded = true
    const wrapper = mount(AISettings)
    expect(wrapper.findAll('input[name="langchain-partner"]').length).toBe(0)
  })

  it('shows partner cards when langchain is selected', () => {
    const store = useSettingsStore()
    store.agentBackend = 'langchain'
    store.langChainPartner = 'openai'
    store.loaded = true
    const wrapper = mount(AISettings)
    expect(wrapper.text()).toContain('模型后端')
    const radios = wrapper.findAll('input[name="langchain-partner"]')
    expect(radios.length).toBe(3)
    expect(wrapper.text()).toContain('Anthropic')
    expect(wrapper.text()).toContain('OpenAI')
    expect(wrapper.text()).toContain('Ollama')
    expect((radios[1]!.element as HTMLInputElement).checked).toBe(true)
  })

  it('calls setAgentBackend when selecting langchain', async () => {
    const store = useSettingsStore()
    store.agentBackend = 'claude_sdk'
    store.loaded = true
    const spy = vi.spyOn(store, 'setAgentBackend').mockResolvedValue()
    const wrapper = mount(AISettings)
    const radios = wrapper.findAll('input[name="agent-backend"]')
    await radios[1]!.trigger('change')
    await flushPromises()
    expect(spy).toHaveBeenCalledWith('langchain')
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

  it('saves backend and partner through updateAISettings', async () => {
    const { updateAISettings } = await import('@/api/client')
    const store = useSettingsStore()
    store.agentBackend = 'claude_sdk'
    store.loaded = true
    const wrapper = mount(AISettings)
    const backendRadios = wrapper.findAll('input[name="agent-backend"]')
    await backendRadios[1]!.trigger('change')
    await flushPromises()
    expect(updateAISettings).toHaveBeenCalledWith({ agent_backend: 'langchain' })
    // Partner group now visible; select a partner
    const partnerRadios = wrapper.findAll('input[name="langchain-partner"]')
    expect(partnerRadios.length).toBe(3)
    await partnerRadios[2]!.trigger('change')
    await flushPromises()
    expect(updateAISettings).toHaveBeenCalledWith({ langchain_partner: 'ollama' })
  })
})
