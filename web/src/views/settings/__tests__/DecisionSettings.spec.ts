import { describe, it, expect, vi, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import DecisionSettings from '../DecisionSettings.vue'
import { getCorpDecisionEngine, updateCorpDecisionEngine, testCorpDecisionEngine } from '@/api/client'
import type { DecisionEngineConfig } from '@/types'

vi.mock('@/api/client', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/api/client')>()
  // Anything this test does not stub explicitly becomes a vi.fn() instead
  // of the real client: a missed stub then fails loudly rather than
  // firing a real request that the store may swallow.
  const auto = Object.fromEntries(Object.keys(actual).map((k) => [k, vi.fn()]))
  return {
    ...auto,

    listCorps: vi.fn().mockResolvedValue({ corps: [{ id: 'c1', name: 'Corp One' }] }),
    getCorpDecisionEngine: vi.fn(),
    updateCorpDecisionEngine: vi.fn(),
    testCorpDecisionEngine: vi.fn(),

  }
})

// vue-i18n: keys resolve through the real instance in the test setup; fall
// back to key text so assertions stay stable in both locales.
vi.mock('vue-i18n', () => ({
  useI18n: () => ({ t: (k: string) => k }),
}))

const defaultCfg: DecisionEngineConfig = { type: 'builtin' }

function mountPage() {
  return mount(DecisionSettings)
}

async function mounted() {
  const w = mountPage()
  await flushPromises()
  return w
}

describe('DecisionSettings', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    vi.mocked(getCorpDecisionEngine).mockResolvedValue(defaultCfg)
    vi.mocked(updateCorpDecisionEngine).mockResolvedValue(defaultCfg)
  })

  it('loads the persisted config and defaults to builtin', async () => {
    const w = await mounted()
    expect(getCorpDecisionEngine).toHaveBeenCalledWith('c1')
    // Engine radios: builtin selected, systemone form hidden.
    const builtin = w.find('input[value="builtin"]')
    expect((builtin.element as HTMLInputElement).checked).toBe(true)
    expect(w.text()).not.toContain('settings.decisionBackend')
  })

  it('reveals the systemone form (backend/mode/advanced) on selection', async () => {
    vi.mocked(getCorpDecisionEngine).mockResolvedValue({
      type: 'systemone',
      threshold: 0.7,
      systemone: { backend: 'ollama', base_url: 'http://localhost:11434', model: 'tev1:0.8b', api_key_configured: false },
    })
    const w = await mounted()

    const sys = w.find('input[value="systemone"]')
    expect((sys.element as HTMLInputElement).checked).toBe(true)
    // Backend picker + test button visible.
    expect(w.text()).toContain('settings.decisionBackend')
    expect(w.text()).toContain('settings.decisionTest')
  })

  it('disables save until the typesafe backend has a key', async () => {
    vi.mocked(getCorpDecisionEngine).mockResolvedValue({
      type: 'systemone',
      systemone: { backend: 'typesafe', base_url: 'https://api.example.com', api_key_configured: false },
    })
    let w = await mounted()
    await w.find('input[value="typesafe"]').setValue()
    const saveBtn = w.findAll('button').find((b) => b.text().includes('settings.decisionSave'))!
    expect((saveBtn.element as HTMLButtonElement).disabled).toBe(true)
    expect(w.text()).toContain('settings.decisionSaveNeedKey')

    // Typing a key re-enables save.
    const keyInput = w.find('input[type="password"]')
    await keyInput.setValue('sk-live')
    expect((saveBtn.element as HTMLButtonElement).disabled).toBe(false)
  })

  it('keeps save enabled for typesafe when a key is already stored', async () => {
    vi.mocked(getCorpDecisionEngine).mockResolvedValue({
      type: 'systemone',
      systemone: { backend: 'typesafe', base_url: 'https://api.example.com', api_key_configured: true },
    })
    const w = await mounted()
    const saveBtn = w.findAll('button').find((b) => b.text().includes('settings.decisionSave'))!
    expect((saveBtn.element as HTMLButtonElement).disabled).toBe(false)
  })

  it('saves the segment and applies the response', async () => {
    vi.mocked(getCorpDecisionEngine).mockResolvedValue(defaultCfg)
    vi.mocked(updateCorpDecisionEngine).mockResolvedValue({
      type: 'systemone',
      threshold: 0.6,
      systemone: { backend: 'ollama', base_url: 'http://localhost:11434', model: 'tev1:0.8b', api_key_configured: false },
    })
    const w = await mounted()

    await w.find('input[value="systemone"]').setValue()
    const saveBtn = w.findAll('button').find((b) => b.text().includes('settings.decisionSave'))!
    await saveBtn.trigger('click')
    await flushPromises()

    expect(updateCorpDecisionEngine).toHaveBeenCalledTimes(1)
    const [corpId, cfg] = vi.mocked(updateCorpDecisionEngine).mock.calls[0]!
    expect(corpId).toBe('c1')
    expect(cfg.type).toBe('systemone')
    expect(cfg.systemone?.backend).toBe('ollama')
    // Saved flash visible.
    expect(w.text()).toContain('settings.decisionSaved')
  })

  it('tests the connection with unsaved form values and reports the verdict', async () => {
    vi.mocked(getCorpDecisionEngine).mockResolvedValue({
      type: 'systemone',
      systemone: { backend: 'ollama', base_url: 'http://localhost:11434', model: 'tev1:0.8b' },
    })
    vi.mocked(testCorpDecisionEngine).mockResolvedValue({
      ok: true, engine: 'systemone', probability: 0.91, reply: true, latency_ms: 42,
    })
    const w = await mounted()

    const testBtn = w.findAll('button').find((b) => b.text().includes('settings.decisionTest'))!
    await testBtn.trigger('click')
    await flushPromises()

    expect(testCorpDecisionEngine).toHaveBeenCalledTimes(1)
    const [, cfg] = vi.mocked(testCorpDecisionEngine).mock.calls[0]!
    expect(cfg.systemone?.base_url).toBe('http://localhost:11434')
    expect(w.text()).toContain('settings.decisionTestOk')
    expect(w.text()).toContain('0.91')
  })

  it('surfaces a failed connection test with the engine error', async () => {
    vi.mocked(getCorpDecisionEngine).mockResolvedValue({
      type: 'systemone',
      systemone: { backend: 'ollama', base_url: 'http://localhost:11434', model: 'tev1:0.8b' },
    })
    vi.mocked(testCorpDecisionEngine).mockResolvedValue({
      ok: false, engine: 'systemone', error: 'connection refused',
    })
    const w = await mounted()

    const testBtn = w.findAll('button').find((b) => b.text().includes('settings.decisionTest'))!
    await testBtn.trigger('click')
    await flushPromises()

    expect(w.text()).toContain('settings.decisionTestFailed')
    expect(w.text()).toContain('connection refused')
  })
})
