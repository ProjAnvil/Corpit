import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { mount, flushPromises, type VueWrapper, type DOMWrapper } from '@vue/test-utils'
import MemorySettings from '../MemorySettings.vue'
import * as api from '@/api/client'

// Mock the entire api/client module so no network calls happen.
vi.mock('@/api/client', () => ({
  listCorps: vi.fn(),
  getCorpMemoryEngine: vi.fn(),
  updateCorpMemoryEngine: vi.fn(),
  probeEmbeddingModels: vi.fn(),
  startReindex: vi.fn(),
  getReindexStatus: vi.fn(),
}))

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
    // Default: corp has no persisted memory_engine → backend returns fts5.
    vi.mocked(api.getCorpMemoryEngine).mockResolvedValue({ type: 'fts5' })
    vi.mocked(api.getReindexStatus).mockResolvedValue({ status: 'idle', added: 0, started_at: '' })
    vi.mocked(api.updateCorpMemoryEngine).mockResolvedValue({
      ok: true,
      corp_id: 'corp-1',
      engine_type: 'fts5',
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

  it('renders three engine options with FTS5 default-checked', async () => {
    const wrapper = mount(MemorySettings)
    await flushPromises()
    const radios = wrapper.findAll('input[name="engine-type"]')
    expect(radios).toHaveLength(3)
    expect(radioAt(wrapper, 'engine-type', 0).element.value).toBe('fts5')
    expect(radioAt(wrapper, 'engine-type', 0).element.checked).toBe(true)
    expect(radioAt(wrapper, 'engine-type', 1).element.value).toBe('chromem')
    expect(radioAt(wrapper, 'engine-type', 2).element.value).toBe('hybrid')
  })

  it('hides embedding config when FTS5 is selected', async () => {
    const wrapper = mount(MemorySettings)
    await flushPromises()
    expect(wrapper.text()).not.toContain('Embedding 配置')
  })

  it('shows embedding config when switching to chromem', async () => {
    const wrapper = mount(MemorySettings)
    await flushPromises()
    await radioAt(wrapper, 'engine-type', 1).setValue()
    expect(wrapper.text()).toContain('Embedding 配置')
    expect(wrapper.text()).not.toContain('Hybrid 权重')
  })

  it('shows hybrid weights when switching to hybrid', async () => {
    const wrapper = mount(MemorySettings)
    await flushPromises()
    await radioAt(wrapper, 'engine-type', 2).setValue()
    expect(wrapper.text()).toContain('Embedding 配置')
    expect(wrapper.text()).toContain('Hybrid 权重')
  })

  it('defaults embedding provider to ollama and hides API key field', async () => {
    const wrapper = mount(MemorySettings)
    await flushPromises()
    await radioAt(wrapper, 'engine-type', 2).setValue()
    expect(radioAt(wrapper, 'embed-provider', 0).element.value).toBe('ollama')
    expect(radioAt(wrapper, 'embed-provider', 0).element.checked).toBe(true)
    // No API Key password input rendered when ollama is selected.
    expect(wrapper.find('input[type="password"]').exists()).toBe(false)
  })

  it('disables baseURL field and shows API key input when switching to openai', async () => {
    const wrapper = mount(MemorySettings)
    await flushPromises()
    // Reveal embedding config first, then switch provider to openai.
    await radioAt(wrapper, 'engine-type', 1).setValue()
    await radioAt(wrapper, 'embed-provider', 1).setValue()
    const urlInput = wrapper.find('input[type="url"]')
    expect((urlInput.element as HTMLInputElement).disabled).toBe(true)
    expect(wrapper.find('input[type="password"]').exists()).toBe(true)
  })

  it('probes models and surfaces recommended ones first', async () => {
    vi.mocked(api.probeEmbeddingModels).mockResolvedValue({
      models: [
        { name: 'llama3:latest', recommended: false },
        { name: 'nomic-embed-text:latest', recommended: true },
      ],
    })
    const wrapper = mount(MemorySettings)
    await flushPromises()
    await radioAt(wrapper, 'engine-type', 1).setValue()
    await clickButton(wrapper, '探测模型')
    await flushPromises()
    expect(api.probeEmbeddingModels).toHaveBeenCalledWith({
      provider: 'ollama',
      base_url: 'http://localhost:11434',
      api_key: undefined,
    })
    const badges = wrapper.findAll('.badge')
    const badgeTexts = badges.map((b) => b.text())
    const recommendedIdx = badgeTexts.findIndex((t) => t.includes('nomic-embed-text'))
    const otherIdx = badgeTexts.findIndex((t) => t.includes('llama3'))
    expect(recommendedIdx).toBeGreaterThanOrEqual(0)
    expect(otherIdx).toBeGreaterThan(recommendedIdx)
  })

  it('surfaces probe error message on failure', async () => {
    vi.mocked(api.probeEmbeddingModels).mockRejectedValue(new Error('远端不可达'))
    const wrapper = mount(MemorySettings)
    await flushPromises()
    await radioAt(wrapper, 'engine-type', 1).setValue()
    await clickButton(wrapper, '探测模型')
    await flushPromises()
    expect(wrapper.text()).toContain('远端不可达')
  })

  it('calls updateCorpMemoryEngine with FTS5 config on save', async () => {
    const wrapper = mount(MemorySettings)
    await flushPromises()
    await clickButton(wrapper, '保存配置')
    await flushPromises()
    expect(api.updateCorpMemoryEngine).toHaveBeenCalledWith('corp-1', { type: 'fts5' })
  })

  it('includes chromem_options with ollama provider when saving as chromem', async () => {
    const wrapper = mount(MemorySettings)
    await flushPromises()
    await radioAt(wrapper, 'engine-type', 1).setValue()
    await clickButton(wrapper, '保存配置')
    await flushPromises()
    expect(api.updateCorpMemoryEngine).toHaveBeenCalledWith('corp-1', {
      type: 'chromem',
      chromem_options: {
        embedding_provider: 'ollama',
        embedding_base_url: 'http://localhost:11434',
      },
    })
  })

  it('includes hybrid_options when saving as hybrid', async () => {
    const wrapper = mount(MemorySettings)
    await flushPromises()
    await radioAt(wrapper, 'engine-type', 2).setValue()
    await clickButton(wrapper, '保存配置')
    await flushPromises()
    const call = vi.mocked(api.updateCorpMemoryEngine).mock.calls[0]
    expect(call?.[0]).toBe('corp-1')
    expect(call?.[1].type).toBe('hybrid')
    expect(call?.[1].hybrid_options).toEqual({
      fts5_weight: 0.3,
      vector_weight: 0.7,
    })
  })

  it('prompts for reindex when switching engine to chromem and user accepts', async () => {
    vi.mocked(api.updateCorpMemoryEngine).mockResolvedValue({
      ok: true,
      corp_id: 'corp-1',
      engine_type: 'chromem',
    })
    vi.spyOn(window, 'confirm').mockReturnValue(true)
    vi.mocked(api.startReindex).mockResolvedValue({
      status: 'running',
      added: 0,
      started_at: new Date().toISOString(),
    })
    vi.mocked(api.getReindexStatus).mockResolvedValue({
      status: 'completed',
      added: 5,
      started_at: new Date().toISOString(),
    })
    const wrapper = mount(MemorySettings)
    await flushPromises()
    await radioAt(wrapper, 'engine-type', 1).setValue()
    await clickButton(wrapper, '保存配置')
    await flushPromises()
    expect(api.startReindex).toHaveBeenCalledWith('corp-1')
    // Reindex status section should appear; startReindex snapshot has
    // status="running" so the poller is armed — we assert the snapshot is
    // rendered rather than waiting for the 1.5s interval.
    expect(wrapper.text()).toContain('running')
  })

  it('disables save button while no corp is selected', async () => {
    vi.mocked(api.listCorps).mockResolvedValue({ corps: [] })
    const wrapper = mount(MemorySettings)
    await flushPromises()
    const buttons = wrapper.findAll('button')
    const saveBtn = buttons.find((b) => b.text().includes('保存配置'))
    expect(saveBtn).toBeDefined()
    expect((saveBtn!.element as HTMLButtonElement).disabled).toBe(true)
  })

  it('fetches existing reindex status on mount', async () => {
    vi.mocked(api.getReindexStatus).mockResolvedValue({
      status: 'running',
      added: 3,
      started_at: new Date().toISOString(),
    })
    const wrapper = mount(MemorySettings)
    await flushPromises()
    expect(api.getReindexStatus).toHaveBeenCalledWith('corp-1')
    expect(wrapper.text()).toContain('已索引 3 条')
  })

  // --- Config repopulation (GET /corps/:id/memory-engine) ---

  it('calls getCorpMemoryEngine on mount to repopulate the form', async () => {
    mount(MemorySettings)
    await flushPromises()
    expect(api.getCorpMemoryEngine).toHaveBeenCalledWith('corp-1')
  })

  it('repopulates chromem engine type and embedding fields from saved config', async () => {
    vi.mocked(api.getCorpMemoryEngine).mockResolvedValue({
      type: 'chromem',
      chromem_options: {
        embedding_provider: 'ollama',
        embedding_model: 'nomic-embed-text',
        embedding_base_url: 'http://ollama.local:11434',
      },
    })
    const wrapper = mount(MemorySettings)
    await flushPromises()
    // Engine radio should reflect the saved chromem selection.
    expect(radioAt(wrapper, 'engine-type', 1).element.checked).toBe(true)
    // Embedding config section should be visible (only when chromem/hybrid).
    expect(wrapper.text()).toContain('Embedding 配置')
    // Provider should be ollama (the first radio).
    expect(radioAt(wrapper, 'embed-provider', 0).element.checked).toBe(true)
    // Base URL input should carry the saved value (only one url input).
    const urlInput = wrapper.find('input[type="url"]')
    expect((urlInput.element as HTMLInputElement).value).toBe('http://ollama.local:11434')
    // Model input (datalist-bound text input) should carry the saved model.
    // The first text input in the embedding section is the model field.
    const textInputs = wrapper.findAll('input[type="text"]')
    const modelInput = textInputs.find((ti) =>
      (ti.element as HTMLInputElement).value === 'nomic-embed-text',
    )
    expect(modelInput).toBeDefined()
  })

  it('repopulates hybrid weights from saved config', async () => {
    vi.mocked(api.getCorpMemoryEngine).mockResolvedValue({
      type: 'hybrid',
      hybrid_options: { fts5_weight: 0.25, vector_weight: 0.75 },
    })
    const wrapper = mount(MemorySettings)
    await flushPromises()
    // Engine radio should reflect hybrid.
    expect(radioAt(wrapper, 'engine-type', 2).element.checked).toBe(true)
    // Hybrid weights section should be visible.
    expect(wrapper.text()).toContain('Hybrid 权重')
    // Range inputs should carry the saved weights.
    const ranges = wrapper.findAll('input[type="range"]')
    expect(ranges).toHaveLength(2)
    const ftsRange = ranges[0]?.element as HTMLInputElement | undefined
    const vecRange = ranges[1]?.element as HTMLInputElement | undefined
    expect(ftsRange).toBeDefined()
    expect(vecRange).toBeDefined()
    expect(ftsRange!.valueAsNumber).toBeCloseTo(0.25, 5)
    expect(vecRange!.valueAsNumber).toBeCloseTo(0.75, 5)
  })

  it('falls back to FTS5 default when corp has no saved config', async () => {
    // Backend returns {"type":"fts5"} for legacy corps.
    vi.mocked(api.getCorpMemoryEngine).mockResolvedValue({ type: 'fts5' })
    const wrapper = mount(MemorySettings)
    await flushPromises()
    expect(radioAt(wrapper, 'engine-type', 0).element.checked).toBe(true)
    // Embedding config section must not appear for FTS5.
    expect(wrapper.text()).not.toContain('Embedding 配置')
  })

  it('surfaces config read error but does not block the form', async () => {
    vi.mocked(api.getCorpMemoryEngine).mockRejectedValue(new Error('corp not found'))
    const wrapper = mount(MemorySettings)
    await flushPromises()
    expect(wrapper.text()).toContain('读取已保存配置失败')
    // Save button should still be usable (corp is selected from corpsFixture).
    const buttons = wrapper.findAll('button')
    const saveBtn = buttons.find((b) => b.text().includes('保存配置'))
    expect(saveBtn).toBeDefined()
    expect((saveBtn!.element as HTMLButtonElement).disabled).toBe(false)
  })

  it('reloads config when the user picks a different corp', async () => {
    vi.mocked(api.listCorps).mockResolvedValue({
      corps: [
        ...corpsFixture,
        { id: 'corp-2', name: 'Beta', mission: '', status: 'running', created_at: '' },
      ],
    })
    vi.mocked(api.getCorpMemoryEngine)
      .mockResolvedValueOnce({ type: 'fts5' }) // initial corp-1
      .mockResolvedValueOnce({ type: 'chromem', chromem_options: { embedding_provider: 'ollama' } }) // corp-2
    const wrapper = mount(MemorySettings)
    await flushPromises()
    expect(api.getCorpMemoryEngine).toHaveBeenNthCalledWith(1, 'corp-1')

    // Switch the corp selector. setValue also fires `change`, which is what
    // the @change handler listens on — no separate trigger needed.
    const select = wrapper.find('select')
    await select.setValue('corp-2')
    await flushPromises()
    expect(api.getCorpMemoryEngine).toHaveBeenNthCalledWith(2, 'corp-2')
    // Engine radio should now reflect the second corp's chromem config.
    expect(radioAt(wrapper, 'engine-type', 1).element.checked).toBe(true)
  })
})
