import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { mount, flushPromises, type VueWrapper, type DOMWrapper } from '@vue/test-utils'
import MemorySettings from '../MemorySettings.vue'
import * as api from '@/api/client'

// Mock the entire api/client module so no network calls happen.
vi.mock('@/api/client', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/api/client')>()
  // Anything this test does not stub explicitly becomes a vi.fn() instead
  // of the real client: a missed stub then fails loudly rather than
  // firing a real request that the store may swallow.
  const auto = Object.fromEntries(Object.keys(actual).map((k) => [k, vi.fn()]))
  return {
    ...auto,

    listCorps: vi.fn(),
    getCorpMemoryEngine: vi.fn(),
    updateCorpMemoryEngine: vi.fn(),
    probeEmbeddingModels: vi.fn(),
    startReindex: vi.fn(),
    getReindexStatus: vi.fn(),

  }
})

const corpsFixture = [{ id: 'corp-1', name: 'Acme', mission: '', status: 'running', created_at: '' }]

// radioAt returns the radio DOMWrapper at the given index, asserting presence
// so the caller does not have to repeat `!` everywhere
// (noUncheckedIndexedAccess is on for the project).
function radioAt(wrapper: VueWrapper, name: string, index: number): DOMWrapper<HTMLInputElement> {
  const radios = wrapper.findAll<HTMLInputElement>(`input[name="${name}"]`)
  const el = radios[index]
  if (!el) throw new Error(`radio[${index}] name="${name}" not found`)
  return el
}

// clickButton finds a button whose text includes the given substring and
// triggers a click, asserting it exists.
async function clickButton(wrapper: VueWrapper, textMatch: string) {
  const buttons = wrapper.findAll('button')
  const target = buttons.find((b) => b.text().includes(textMatch))
  if (!target) throw new Error(`button matching "${textMatch}" not found`)
  await target.trigger('click')
}

describe('MemorySettings', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    vi.mocked(api.listCorps).mockResolvedValue({ corps: corpsFixture })
    // Default: corp has no persisted memory_engine → backend returns ladym.
    vi.mocked(api.getCorpMemoryEngine).mockResolvedValue({ type: 'ladym' })
    vi.mocked(api.getReindexStatus).mockResolvedValue({ status: 'idle', added: 0, started_at: '' })
    vi.mocked(api.updateCorpMemoryEngine).mockResolvedValue({
      ok: true,
      corp_id: 'corp-1',
      engine_type: 'ladym',
    })
    vi.mocked(api.probeEmbeddingModels).mockResolvedValue({ models: [] })
    vi.mocked(api.startReindex).mockResolvedValue({
      status: 'completed',
      added: 0,
      started_at: '',
    })
    // jsdom confirm returns false by default; tests that need "yes" override it.
    vi.spyOn(window, 'confirm').mockReturnValue(false)
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('renders LadyM as the sole engine (no engine-type picker)', async () => {
    const wrapper = mount(MemorySettings)
    await flushPromises()
    // No engine-type radios — LadyM is the only engine (DSN_38).
    expect(wrapper.findAll('input[name="engine-type"]')).toHaveLength(0)
    expect(wrapper.text()).toContain('LadyM')
    expect(wrapper.text()).toContain('标准引擎')
  })

  it('defaults to hashing embedding with no remote fields', async () => {
    const wrapper = mount(MemorySettings)
    await flushPromises()
    expect(radioAt(wrapper, 'embed-provider', 0).element.value).toBe('hashing')
    expect(radioAt(wrapper, 'embed-provider', 0).element.checked).toBe(true)
    // Hashing hides the base URL / model / API key remote fields.
    expect(wrapper.find('input[type="url"]').exists()).toBe(false)
    expect(wrapper.find('input[type="password"]').exists()).toBe(false)
  })

  it('shows remote embedding fields when switching to ollama', async () => {
    const wrapper = mount(MemorySettings)
    await flushPromises()
    await radioAt(wrapper, 'embed-provider', 1).setValue()
    expect(wrapper.find('input[type="url"]').exists()).toBe(true)
    // No API Key input for ollama.
    expect(wrapper.find('input[type="password"]').exists()).toBe(false)
  })

  it('shows API key input when switching embedding to openai', async () => {
    const wrapper = mount(MemorySettings)
    await flushPromises()
    await radioAt(wrapper, 'embed-provider', 2).setValue()
    const urlInput = wrapper.find('input[type="url"]')
    expect((urlInput.element as HTMLInputElement).disabled).toBe(true)
    expect(wrapper.find('input[type="password"]').exists()).toBe(true)
  })

  it('probes models and surfaces recommended ones first', async () => {
    vi.mocked(api.probeEmbeddingModels).mockResolvedValue({
      models: [
        { name: 'llama3:latest', recommended: false },
        { name: 'nomic-embed-text', recommended: true },
      ],
    })

    const wrapper = mount(MemorySettings)
    await flushPromises()
    await radioAt(wrapper, 'embed-provider', 1).setValue()
    await clickButton(wrapper, '探测模型')
    await flushPromises()

    const badges = wrapper.findAll('.badge-sm').filter((b) => b.text().includes('embed') || b.text().includes('llama'))
    expect(badges.length).toBeGreaterThanOrEqual(2)
    // Recommended model first.
    expect(badges[0]!.text()).toContain('nomic-embed-text')
  })

  it('surfaces probe error message on failure', async () => {
    vi.mocked(api.probeEmbeddingModels).mockRejectedValue(new Error('connection refused'))

    const wrapper = mount(MemorySettings)
    await flushPromises()
    await radioAt(wrapper, 'embed-provider', 1).setValue()
    await clickButton(wrapper, '探测模型')
    await flushPromises()

    expect(wrapper.text()).toContain('connection refused')
  })

  it('saves a minimal ladym config with hashing defaults', async () => {
    const wrapper = mount(MemorySettings)
    await flushPromises()
    await clickButton(wrapper, '保存配置')
    await flushPromises()

    expect(api.updateCorpMemoryEngine).toHaveBeenCalledTimes(1)
    const call = vi.mocked(api.updateCorpMemoryEngine).mock.calls[0]
    expect(call?.[0]).toBe('corp-1')
    expect(call?.[1]).toEqual({ type: 'ladym' })
    expect(wrapper.text()).toContain('已保存')
  })

  it('includes ladym_options with ollama embedding when configured', async () => {
    const wrapper = mount(MemorySettings)
    await flushPromises()
    await radioAt(wrapper, 'embed-provider', 1).setValue()
    await wrapper.find('input[type="text"]').setValue('nomic-embed-text')
    await clickButton(wrapper, '保存配置')
    await flushPromises()

    const call = vi.mocked(api.updateCorpMemoryEngine).mock.calls[0]
    expect(call?.[1]).toEqual({
      type: 'ladym',
      ladym_options: {
        embedding: 'ollama',
        embedding_base_url: 'http://localhost:11434',
        embedding_model: 'nomic-embed-text',
      },
    })
  })

  it('includes llm options when switching System-2 LLM to ollama', async () => {
    const wrapper = mount(MemorySettings)
    await flushPromises()
    await radioAt(wrapper, 'llm-provider', 1).setValue()
    const inputs = wrapper.findAll('input[type="text"]')
    // The LLM model input is the last text input on the page.
    await inputs[inputs.length - 1]!.setValue('qwen3:8b')
    await clickButton(wrapper, '保存配置')
    await flushPromises()

    const call = vi.mocked(api.updateCorpMemoryEngine).mock.calls[0]
    expect(call?.[1]).toEqual({
      type: 'ladym',
      ladym_options: {
        llm_provider: 'ollama',
        llm_base_url: 'http://localhost:11434',
        llm_model: 'qwen3:8b',
      },
    })
  })

  it('prompts for reindex when saving a non-hashing embedding and user accepts', async () => {
    vi.spyOn(window, 'confirm').mockReturnValue(true)

    const wrapper = mount(MemorySettings)
    await flushPromises()
    await radioAt(wrapper, 'embed-provider', 1).setValue()
    await clickButton(wrapper, '保存配置')
    await flushPromises()

    expect(window.confirm).toHaveBeenCalled()
    expect(api.startReindex).toHaveBeenCalledWith('corp-1')
  })

  it('does not prompt for reindex when saving hashing defaults', async () => {
    const wrapper = mount(MemorySettings)
    await flushPromises()
    await clickButton(wrapper, '保存配置')
    await flushPromises()

    expect(window.confirm).not.toHaveBeenCalled()
    expect(api.startReindex).not.toHaveBeenCalled()
  })

  it('disables save button while no corp is selected', async () => {
    vi.mocked(api.listCorps).mockResolvedValue({ corps: [] })
    const wrapper = mount(MemorySettings)
    await flushPromises()

    const buttons = wrapper.findAll('button')
    const save = buttons.find((b) => b.text().includes('保存配置'))
    expect(save).toBeDefined()
    expect((save!.element as HTMLButtonElement).disabled).toBe(true)
  })

  it('fetches existing reindex status on mount', async () => {
    mount(MemorySettings)
    await flushPromises()
    expect(api.getReindexStatus).toHaveBeenCalledWith('corp-1')
  })

  it('calls getCorpMemoryEngine on mount to repopulate the form', async () => {
    mount(MemorySettings)
    await flushPromises()
    expect(api.getCorpMemoryEngine).toHaveBeenCalledWith('corp-1')
  })

  it('repopulates ladym options from saved config', async () => {
    vi.mocked(api.getCorpMemoryEngine).mockResolvedValue({
      type: 'ladym',
      ladym_options: {
        embedding: 'ollama',
        embedding_model: 'nomic-embed-text',
        embedding_base_url: 'http://gpu-box:11434',
        llm_provider: 'ollama',
        llm_model: 'qwen3:8b',
      },
    })

    const wrapper = mount(MemorySettings)
    await flushPromises()

    // Embedding provider radio reflects the saved config.
    expect(radioAt(wrapper, 'embed-provider', 1).element.checked).toBe(true)
    // Base URL + model inputs are populated.
    expect((wrapper.find('input[type="url"]').element as HTMLInputElement).value).toBe('http://gpu-box:11434')
    const textInputs = wrapper.findAll('input[type="text"]')
    const values = textInputs.map((i) => (i.element as HTMLInputElement).value)
    expect(values).toContain('nomic-embed-text')
    expect(values).toContain('qwen3:8b')
    // LLM provider radio reflects the saved config.
    expect(radioAt(wrapper, 'llm-provider', 1).element.checked).toBe(true)
  })

  it('falls back to hashing default when corp has no saved options', async () => {
    vi.mocked(api.getCorpMemoryEngine).mockResolvedValue({ type: 'ladym' })

    const wrapper = mount(MemorySettings)
    await flushPromises()

    expect(radioAt(wrapper, 'embed-provider', 0).element.checked).toBe(true)
    expect(radioAt(wrapper, 'llm-provider', 0).element.checked).toBe(true)
  })

  it('surfaces save error message on failure', async () => {
    vi.mocked(api.updateCorpMemoryEngine).mockRejectedValue(
      new Error('no longer exists: LadyM is the only engine'),
    )

    const wrapper = mount(MemorySettings)
    await flushPromises()
    await clickButton(wrapper, '保存配置')
    await flushPromises()

    expect(wrapper.text()).toContain('no longer exists')
  })
})
