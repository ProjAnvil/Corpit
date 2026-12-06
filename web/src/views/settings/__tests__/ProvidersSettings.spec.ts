/**
 * DSN_47 T7 — ProvidersSettings API style dropdown:
 *  - partner=openai shows the API style select (default/responses/chat_completions)
 *  - non-openai partners hide it
 *  - save() passes api_style bare: '' must survive as a present key
 *    (undefined would be dropped by JSON.stringify and make "default"
 *    unreachable — audit MINOR-4)
 *  - edit echoes cfg.api_style ?? ''
 *  - dialog ping-test passes the selected style (audit MINOR-2)
 */
import { describe, it, expect, vi, beforeEach } from 'vitest'
import { mount, flushPromises, type VueWrapper } from '@vue/test-utils'
import ProvidersSettings from '../ProvidersSettings.vue'
import * as api from '@/api/client'

vi.mock('vue-router', () => ({
  useRouter: () => ({ push: vi.fn() }),
}))

vi.mock('@/api/client', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/api/client')>()
  // Anything this test does not stub explicitly becomes a vi.fn() instead
  // of the real client: a missed stub then fails loudly rather than
  // firing a real request that the store may swallow.
  const auto = Object.fromEntries(Object.keys(actual).map((k) => [k, vi.fn()]))
  return {
    ...auto,

    listProviders: vi.fn(),
    createProvider: vi.fn(),
    updateProvider: vi.fn(),
    deleteProvider: vi.fn(),
    getProviderAPIKey: vi.fn(),
    pingProvider: vi.fn(),
    pingTestProvider: vi.fn(),
    getEncryptionStatus: vi.fn(),

  }
})

const openaiProvider = {
  id: 'p1',
  name: 'langchain-openai',
  type: 'langchain',
  enabled: true,
  base_url: '',
  partner: 'openai',
  api_style: 'responses',
  has_api_key: false,
  created_at: '',
}

function providerRow(id: string, partner: string, api_style?: string, model?: string) {
  return {
    id,
    name: `langchain-${partner}`,
    type: 'langchain',
    enabled: true,
    partner,
    ...(api_style ? { api_style } : {}),
    ...(model ? { model } : {}),
    has_api_key: false,
    created_at: '',
  }
}

async function mountPage() {
  const wrapper = mount(ProvidersSettings)
  await flushPromises()
  return wrapper
}

// openAdd clicks the "Add provider" header button.
async function openAddDialog(wrapper: VueWrapper) {
  const btn = wrapper.findAll('button').find((b) => b.text().includes('添加供应商'))
  if (!btn) throw new Error('add-provider button not found')
  await btn.trigger('click')
}

// findSelectByOption returns the <select> that offers the given option value,
// asserting presence (noUncheckedIndexedAccess is on for the project).
function findSelectByOption(wrapper: VueWrapper, optionValue: string) {
  const sel = wrapper
    .findAll('select')
    .find((s) => s.findAll('option').some((o) => o.element.value === optionValue))
  if (!sel) throw new Error(`select offering option "${optionValue}" not found`)
  return sel
}

function hasSelectWithOption(wrapper: VueWrapper, optionValue: string): boolean {
  return wrapper
    .findAll('select')
    .some((s) => s.findAll('option').some((o) => o.element.value === optionValue))
}

// setPartner picks the given value on the partner select (identified by its
// "anthropic" option, which only the partner select offers).
async function setPartner(wrapper: VueWrapper, partner: string) {
  const partnerSelect = findSelectByOption(wrapper, 'anthropic')
  await partnerSelect.setValue(partner)
}

async function submitForm(wrapper: VueWrapper) {
  const form = wrapper.find('form')
  if (!form.exists()) throw new Error('dialog form not found')
  await form.trigger('submit')
  await flushPromises()
}

describe('ProvidersSettings — API style dropdown (DSN_47 T7)', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    vi.mocked(api.listProviders).mockResolvedValue({ providers: [], available_types: ['langchain'] })
    vi.mocked(api.getEncryptionStatus).mockResolvedValue({
      initialized: true,
      has_encrypted_data: false,
      encrypted_count: 0,
    })
    vi.mocked(api.createProvider).mockResolvedValue(openaiProvider)
    vi.mocked(api.updateProvider).mockResolvedValue(openaiProvider)
    vi.mocked(api.pingTestProvider).mockResolvedValue({ ok: true })
  })

  it('shows the API style dropdown with three options when partner is openai', async () => {
    const wrapper = await mountPage()
    await openAddDialog(wrapper)
    await setPartner(wrapper, 'openai')
    expect(hasSelectWithOption(wrapper, 'responses')).toBe(true)
    const styleSelect = findSelectByOption(wrapper, 'responses')
    const optionValues = styleSelect.findAll('option').map((o) => o.element.value)
    expect(optionValues).toEqual(['', 'responses', 'chat_completions'])
    expect((styleSelect.element as HTMLSelectElement).value).toBe('')
    expect(wrapper.text()).toContain('API 风格')
    expect(wrapper.text()).toContain('默认（按 BaseURL 自动）')
  })

  it('hides the API style dropdown for non-openai partners', async () => {
    const wrapper = await mountPage()
    await openAddDialog(wrapper)
    await setPartner(wrapper, 'anthropic')
    expect(hasSelectWithOption(wrapper, 'responses')).toBe(false)
    expect(wrapper.text()).not.toContain('API 风格')
  })

  it('sends api_style bare in the create payload — empty string stays a present key', async () => {
    const wrapper = await mountPage()
    await openAddDialog(wrapper)
    await setPartner(wrapper, 'openai')
    // Leave style at '' (default) and submit.
    await submitForm(wrapper)
    expect(api.createProvider).toHaveBeenCalledTimes(1)
    const payload = vi.mocked(api.createProvider).mock.calls[0]?.[0]
    if (!payload) throw new Error('createProvider not called with a payload')
    expect(payload.api_style).toBe('')
    // The serialization guard: undefined would drop the key entirely.
    expect(JSON.stringify(payload)).toContain('"api_style":""')
    // An untouched model input stays out of the create payload.
    expect(payload.model).toBeUndefined()
  })

  it('sends the custom model in the create payload and the dialog ping', async () => {
    const wrapper = await mountPage()
    await openAddDialog(wrapper)
    await setPartner(wrapper, 'openai')
    const modelInput = wrapper.find('input[placeholder*="自定义模型 ID"]')
    if (!modelInput.exists()) throw new Error('model input not found')
    await modelInput.setValue('deepseek-v4-flash')
    // Trigger the in-dialog ping first — it must carry the pinned model.
    const pingBtn = wrapper.findAll('button').find((b) => b.text().includes('测试连接'))
    if (pingBtn) {
      await pingBtn.trigger('click')
      await flushPromises()
      expect(api.pingTestProvider).toHaveBeenCalled()
      const pingPayload = vi.mocked(api.pingTestProvider).mock.calls[0]?.[0]
      expect(pingPayload?.model).toBe('deepseek-v4-flash')
    }
    await submitForm(wrapper)
    expect(api.createProvider).toHaveBeenCalledTimes(1)
    const payload = vi.mocked(api.createProvider).mock.calls[0]?.[0]
    if (!payload) throw new Error('createProvider not called with a payload')
    expect(payload.model).toBe('deepseek-v4-flash')
  })

  it('echoes the pinned model when editing and sends it bare on update (empty clears)', async () => {
    vi.mocked(api.listProviders).mockResolvedValue({
      providers: [providerRow('p1', 'openai', undefined, 'glm-5')],
      available_types: ['langchain'],
    })
    const wrapper = await mountPage()
    await flushPromises()
    // The card surfaces the pinned model.
    expect(wrapper.text()).toContain('model: glm-5')
    // Open edit — the model input prefills from the row.
    const editBtn = wrapper.findAll('button').find((b) => b.attributes('title') === '编辑')
    if (!editBtn) throw new Error('edit button not found')
    await editBtn.trigger('click')
    await flushPromises()
    const modelInput = wrapper.find('input[placeholder*="自定义模型 ID"]')
    if (!modelInput.exists()) throw new Error('model input not found')
    expect((modelInput.element as HTMLInputElement).value).toBe('glm-5')
    // Clear it and submit: the bare '' must reach the update payload.
    await modelInput.setValue('')
    await submitForm(wrapper)
    expect(api.updateProvider).toHaveBeenCalled()
    const payload = vi.mocked(api.updateProvider).mock.calls[0]?.[1]
    if (!payload) throw new Error('updateProvider called without a payload')
    expect(payload.model).toBe('')
    expect(JSON.stringify(payload)).toContain('"model":""')
  })

  it('echoes api_style when editing and sends the selected style bare on update', async () => {
    vi.mocked(api.listProviders).mockResolvedValue({
      providers: [providerRow('p1', 'openai', 'responses')],
      available_types: ['langchain'],
    })
    const wrapper = await mountPage()
    const editBtn = wrapper.find('button[title="编辑"]')
    if (!editBtn.exists()) throw new Error('edit button not found')
    await editBtn.trigger('click')
    const styleSelect = findSelectByOption(wrapper, 'responses')
    expect((styleSelect.element as HTMLSelectElement).value).toBe('responses')
    // Switch back to default ('') and save — must clear the backend key.
    await styleSelect.setValue('')
    await submitForm(wrapper)
    expect(api.updateProvider).toHaveBeenCalledTimes(1)
    const payload = vi.mocked(api.updateProvider).mock.calls[0]?.[1]
    if (!payload) throw new Error('updateProvider not called with a payload')
    expect(payload.api_style).toBe('')
    expect(JSON.stringify(payload)).toContain('"api_style":""')
  })

  it('passes the selected api_style to the dialog ping test for openai', async () => {
    vi.mocked(api.listProviders).mockResolvedValue({
      providers: [providerRow('p1', 'openai', 'chat_completions')],
      available_types: ['langchain'],
    })
    const wrapper = await mountPage()
    const editBtn = wrapper.find('button[title="编辑"]')
    if (!editBtn.exists()) throw new Error('edit button not found')
    await editBtn.trigger('click')
    const pingBtn = wrapper.findAll('button').find((b) => b.text().includes('测试连接'))
    if (!pingBtn) throw new Error('ping-test button not found')
    await pingBtn.trigger('click')
    await flushPromises()
    expect(api.pingTestProvider).toHaveBeenCalledTimes(1)
    expect(api.pingTestProvider).toHaveBeenCalledWith(
      expect.objectContaining({ api_style: 'chat_completions', partner: 'openai' }),
    )
  })

  it('omits api_style from the dialog ping test for non-openai partners', async () => {
    vi.mocked(api.listProviders).mockResolvedValue({
      providers: [providerRow('p2', 'anthropic')],
      available_types: ['langchain'],
    })
    const wrapper = await mountPage()
    const editBtn = wrapper.find('button[title="编辑"]')
    if (!editBtn.exists()) throw new Error('edit button not found')
    await editBtn.trigger('click')
    const pingBtn = wrapper.findAll('button').find((b) => b.text().includes('测试连接'))
    if (!pingBtn) throw new Error('ping-test button not found')
    await pingBtn.trigger('click')
    await flushPromises()
    expect(api.pingTestProvider).toHaveBeenCalledTimes(1)
    const payload = vi.mocked(api.pingTestProvider).mock.calls[0]?.[0]
    if (!payload) throw new Error('pingTestProvider not called with a payload')
    expect(payload.api_style).toBeUndefined()
    expect(JSON.stringify(payload)).not.toContain('api_style')
  })
})
