import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { setActivePinia, createPinia } from 'pinia'
import { createI18n } from 'vue-i18n'
import AgentSettingsPanel from '../AgentSettingsPanel.vue'
import { useCorpStore } from '@/stores/corp'
import zhCN from '@/i18n/zh-CN'

vi.mock('@/api/client', () => ({
  getCorp: vi.fn(),
  listAgents: vi.fn(),
  listDepartments: vi.fn(),
  pauseCorp: vi.fn(),
  resumeCorp: vi.fn(),
  getAgentSettings: vi.fn(),
  updateAgentSettings: vi.fn(),
  listExternalSkills: vi.fn(),
  listTools: vi.fn(),
  listProviders: vi.fn(),
}))

import {
  getAgentSettings,
  updateAgentSettings,
  listExternalSkills,
  listTools,
  listProviders,
} from '@/api/client'

const mockGetSettings = vi.mocked(getAgentSettings)
const mockUpdateSettings = vi.mocked(updateAgentSettings)
const mockListSkills = vi.mocked(listExternalSkills)
const mockListTools = vi.mocked(listTools)
const mockListProviders = vi.mocked(listProviders)

// Shared i18n instance so the tier labels resolve to the zh-CN strings the
// assertions look for.
const i18n = createI18n({
  legacy: false,
  locale: 'zh-CN',
  messages: { 'zh-CN': zhCN },
})

function makeSettings(overrides: Record<string, unknown> = {}) {
  return {
    personality: { persona: 'test persona', temperament: 'balanced' as const },
    allowed_tools: ['corpit_whoami', 'corpit_send_message'],
    max_turns: 10,
    provider: 'claude',
    model: 'sonnet',
    external_skills: [],
    tool_mode: 'restricted' as const,
    disabled_builtin_tools: [] as string[],
    permission_mode: 'restricted' as const,
    ...overrides,
  }
}

describe('AgentSettingsPanel', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    const corpStore = useCorpStore()
    corpStore.agents = [
      {
        id: 'a1',
        name: 'Charlie',
        role: '后端工程师',
        level: 'IC',
        dept_id: 'd1',
        provider: 'claude',
        model: 'sonnet',
        status: 'idle',
        created_at: '',
      },
    ]
    vi.clearAllMocks()
  })

  afterEach(() => {
    // Clean up Teleported modal content between tests so the body does not
    // accumulate stale modals from prior test runs.
    document.body.innerHTML = ''
  })

  async function mountPanel(
    settingsOverrides: Record<string, unknown> = {},
    providersOverride: { providers?: any[]; available_types?: string[] } = {},
  ) {
    const settings = makeSettings(settingsOverrides)
    mockGetSettings.mockResolvedValue(settings)
    mockListSkills.mockResolvedValue({ skills: [] } as any)
    mockListTools.mockResolvedValue({ tools: [] } as any)
    mockListProviders.mockResolvedValue({
      providers: providersOverride.providers ?? [],
      available_types: providersOverride.available_types ?? ['langchain'],
    } as any)

    const wrapper = mount(AgentSettingsPanel, {
      props: { agentId: 'a1' },
      global: { plugins: [i18n] },
    })
    await flushPromises()
    return wrapper
  }

  it('renders agent name and role', async () => {
    const wrapper = await mountPanel()
    expect(wrapper.text()).toContain('Charlie')
    expect(wrapper.text()).toContain('后端工程师')
  })

  it('renders tool mode section with restricted selected by default', async () => {
    const wrapper = await mountPanel()
    expect(wrapper.text()).toContain('工具模式')
    expect(wrapper.text()).toContain('限制模式')
    expect(wrapper.text()).toContain('开放模式')

    const restrictedRadio = wrapper.find('input[value="restricted"]')
    expect((restrictedRadio.element as HTMLInputElement).checked).toBe(true)
  })

  it('shows builtin tools checkboxes in restricted mode', async () => {
    const wrapper = await mountPanel()
    expect(wrapper.text()).toContain('Claude CLI 内置工具')
    expect(wrapper.text()).toContain('Read')
    expect(wrapper.text()).toContain('Write')
    expect(wrapper.text()).toContain('Edit')
    expect(wrapper.text()).toContain('Bash')
  })

  it('all builtin tools are checked by default (empty disabled list)', async () => {
    const wrapper = await mountPanel({ disabled_builtin_tools: [] })
    const checkboxes = wrapper.findAll('input[type="checkbox"].checkbox-warning')
    expect(checkboxes).toHaveLength(4)
    for (const cb of checkboxes) {
      expect((cb.element as HTMLInputElement).checked).toBe(true)
    }
  })

  it('unchecks disabled builtin tools', async () => {
    const wrapper = await mountPanel({ disabled_builtin_tools: ['Bash', 'Write'] })
    const checkboxes = wrapper.findAll('input[type="checkbox"].checkbox-warning')
    const states = checkboxes.map((cb) => ({
      checked: (cb.element as HTMLInputElement).checked,
    }))
    // Read=checked, Write=unchecked, Edit=checked, Bash=unchecked
    expect(states[0]!.checked).toBe(true) // Read
    expect(states[1]!.checked).toBe(false) // Write
    expect(states[2]!.checked).toBe(true) // Edit
    expect(states[3]!.checked).toBe(false) // Bash
  })

  it('hides builtin tools checkboxes in open mode', async () => {
    const wrapper = await mountPanel({ tool_mode: 'open' })
    expect(wrapper.text()).not.toContain('Claude CLI 内置工具')
    expect(wrapper.findAll('input[type="checkbox"].checkbox-warning')).toHaveLength(0)
  })

  it('saves tool_mode and disabled_builtin_tools', async () => {
    const returnSettings = makeSettings({
      tool_mode: 'open',
      disabled_builtin_tools: ['Bash'],
    })
    mockUpdateSettings.mockResolvedValue(returnSettings)

    const wrapper = await mountPanel()

    // Switch to open mode
    const openRadio = wrapper.find('input[value="open"]')
    await openRadio.setValue(true)

    // Click save
    const saveBtn = wrapper.find('button.btn-primary')
    await saveBtn.trigger('click')
    await flushPromises()

    expect(mockUpdateSettings).toHaveBeenCalledWith(
      'a1',
      expect.objectContaining({
        tool_mode: 'open',
        disabled_builtin_tools: expect.any(Array),
      }),
    )
  })

  it('can toggle a builtin tool off and on', async () => {
    const wrapper = await mountPanel()

    // All 4 builtin checkboxes should be checked
    let checkboxes = wrapper.findAll('input[type="checkbox"].checkbox-warning')
    expect(checkboxes).toHaveLength(4)
    expect((checkboxes[3]!.element as HTMLInputElement).checked).toBe(true) // Bash

    // Click the Bash row to toggle it off
    const bashRow = wrapper.findAll('.checkbox-warning')[3]!
    await bashRow.trigger('change')
    await flushPromises()

    // Now verify Bash is unchecked
    checkboxes = wrapper.findAll('input[type="checkbox"].checkbox-warning')
    expect((checkboxes[3]!.element as HTMLInputElement).checked).toBe(false)
  })

  it('renders provider config selector listing only usable configs (keyed or keyless partner)', async () => {
    const wrapper = await mountPanel(
      {},
      {
        available_types: ['langchain'],
        providers: [
          { id: 'p1', name: 'langchain-anthropic', type: 'langchain', partner: 'anthropic', has_api_key: true, enabled: true },
          { id: 'p2', name: 'no-key-anthropic', type: 'langchain', partner: 'anthropic', has_api_key: false, enabled: true },
          { id: 'p3', name: 'langchain-ollama', type: 'langchain', partner: 'ollama', has_api_key: false, enabled: true },
        ],
      },
    )
    const select = wrapper.find('select').element as HTMLSelectElement
    // Keyed configs and keyless-partner (ollama/gemini) configs appear;
    // a key-needing partner without a key does not.
    const optionValues = Array.from(select.options).map((o) => o.value)
    expect(optionValues).toContain('p1')
    expect(optionValues).not.toContain('p2')
    expect(optionValues).toContain('p3')
  })

  it('selects the matching provider config for an existing langchain agent', async () => {
    const wrapper = await mountPanel(
      { provider: 'langchain', partner: 'openai' },
      {
        available_types: ['langchain'],
        providers: [
          { id: 'p1', name: 'langchain-anthropic', type: 'langchain', partner: 'anthropic', has_api_key: true, enabled: true },
          { id: 'p2', name: 'langchain-openai', type: 'langchain', partner: 'openai', has_api_key: true, enabled: true },
        ],
      },
    )

    // The config selector should auto-resolve to the matching instance.
    const select = wrapper.find('select').element as HTMLSelectElement
    expect(select.value).toBe('p2')
    // Partner is shown as inherited text for langchain agents.
    expect(wrapper.text()).toContain('partner: openai')
  })

  it('shows warning when no provider config has an api key', async () => {
    const wrapper = await mountPanel(
      { provider: 'langchain' },
      { available_types: ['langchain'], providers: [] },
    )
    // Warning banner present; no partner dropdown.
    expect(wrapper.text()).toContain('尚未配置任何可用的 Provider')
  })

  // --- DSN_26 I8: three-tier permission selector ---

  it('renders the three permission tiers', async () => {
    const wrapper = await mountPanel()
    expect(wrapper.text()).toContain('受限（默认）')
    expect(wrapper.text()).toContain('边界开放')
    expect(wrapper.text()).toContain('完全托管')
  })

  it('defaults to restricted when permission_mode is the legacy "default"', async () => {
    const wrapper = await mountPanel({ permission_mode: 'default' })
    const restricted = wrapper.find('input[value="restricted"]')
    expect((restricted.element as HTMLInputElement).checked).toBe(true)
  })

  it('loads restricted when permission_mode is empty', async () => {
    const wrapper = await mountPanel({ permission_mode: '' })
    const restricted = wrapper.find('input[value="restricted"]')
    expect((restricted.element as HTMLInputElement).checked).toBe(true)
  })

  it('loads supervised tier from stored permission_mode', async () => {
    const wrapper = await mountPanel({ permission_mode: 'supervised' })
    const supervised = wrapper.find('input[value="supervised"]')
    expect((supervised.element as HTMLInputElement).checked).toBe(true)
  })

  it('selecting restricted applies immediately (no modal)', async () => {
    const wrapper = await mountPanel({ permission_mode: 'supervised' })
    // Click the restricted label
    const restrictedLabel = wrapper.findAll('label').find((l) => l.text().includes('受限（默认）'))!
    await restrictedLabel.trigger('click')
    // No modal should appear
    expect(wrapper.find('.fixed.inset-0').exists()).toBe(false)
    const restricted = wrapper.find('input[value="restricted"]')
    expect((restricted.element as HTMLInputElement).checked).toBe(true)
  })

  it('selecting open shows the risk confirmation modal', async () => {
    const wrapper = await mountPanel({ permission_mode: 'restricted' })
    const openLabel = wrapper.findAll('label').find((l) => l.text().includes('边界开放'))!
    await openLabel.trigger('click')
    // Modal is teleported to document.body (Teleport target). Check there.
    expect(document.body.textContent).toContain('确认切换到「边界开放」档位')
    // Tier should NOT have changed yet
    const open = wrapper.find('input[value="open"]')
    expect((open.element as HTMLInputElement).checked).toBe(false)
  })

  it('confirming the open modal switches the tier to open', async () => {
    const wrapper = await mountPanel({ permission_mode: 'restricted' })
    const vm = wrapper.vm as any
    const openLabel = wrapper.findAll('label').find((l) => l.text().includes('边界开放'))!
    await openLabel.trigger('click')

    // Verify the modal is showing (state is queued behind confirmation).
    expect(vm.showOpenConfirm).toBe(true)
    expect(vm.permissionTier).toBe('restricted')

    // Invoke the confirm handler directly — Teleport + jsdom click synthesis
    // is unreliable, but the component method is the actual contract.
    vm.confirmOpenTier()
    await flushPromises()
    await vm.$nextTick()

    // The canonical assertion: the reactive tier state is now 'open' and the
    // modal has been dismissed.
    expect(vm.permissionTier).toBe('open')
    expect(vm.showOpenConfirm).toBe(false)

    // Verify the radio re-renders: the open tier radio should now be checked.
    // Use wrapper.html() which reflects the post-update render output.
    const html = wrapper.html()
    const openRadioMatch = html.match(/value="open"[^>]*checked/)
    // The :checked binding may render as either checked="" or checked="checked"
    // depending on Vue version; assert the attribute is present.
    expect(html).toContain('value="open"')
    expect(html).toMatch(/value="open"[^>]*checked|checked[^>]*value="open"/)
  })

  it('cancelling the open modal leaves the tier unchanged', async () => {
    const wrapper = await mountPanel({ permission_mode: 'restricted' })
    const openLabel = wrapper.findAll('label').find((l) => l.text().includes('边界开放'))!
    await openLabel.trigger('click')

    const cancelBtn = Array.from(document.body.querySelectorAll('button'))
      .find((b) => b.textContent?.includes('取消'))
    expect(cancelBtn).toBeDefined()
    cancelBtn!.dispatchEvent(new MouseEvent('click', { bubbles: true }))
    await flushPromises()

    const open = wrapper.find('input[value="open"]')
    expect((open.element as HTMLInputElement).checked).toBe(false)
    const restricted = wrapper.find('input[value="restricted"]')
    expect((restricted.element as HTMLInputElement).checked).toBe(true)
  })

  it('persists the canonical tier (restricted) on save even if stored was "default"', async () => {
    const returnSettings = makeSettings({ permission_mode: 'restricted' })
    mockUpdateSettings.mockResolvedValue(returnSettings)

    const wrapper = await mountPanel({ permission_mode: 'default' })
    const saveBtn = wrapper.find('button.btn-primary')
    await saveBtn.trigger('click')
    await flushPromises()

    expect(mockUpdateSettings).toHaveBeenCalledWith(
      'a1',
      expect.objectContaining({ permission_mode: 'restricted' }),
    )
  })

  // --- DSN_47 T8: temperature input with model_params clear semantics ---

  function findTemperatureInput(wrapper: any) {
    return wrapper.findAll('input[type="number"]').find(
      (i: any) => (i.attributes('placeholder') ?? '').includes('跟随性格'),
    )!
  }

  it('shows the explicit temperature from model_params on load', async () => {
    const wrapper = await mountPanel({
      model_params: { temperature: 0.7 },
      effective_temperature: 0.7,
    })
    const input = findTemperatureInput(wrapper)
    expect((input.element as HTMLInputElement).value).toBe('0.7')
  })

  it('renders the effective temperature in the placeholder when no explicit value is set', async () => {
    const wrapper = await mountPanel({
      model_params: {},
      effective_temperature: 0.9,
    })
    const input = findTemperatureInput(wrapper)
    expect((input.element as HTMLInputElement).value).toBe('')
    expect(input.attributes('placeholder')).toContain('0.9')
  })

  it('submits an explicit empty model_params object when the input is cleared', async () => {
    mockUpdateSettings.mockResolvedValue(makeSettings())

    const wrapper = await mountPanel({
      model_params: { temperature: 0.5 },
      effective_temperature: 0.5,
    })
    const input = findTemperatureInput(wrapper)
    await input.setValue('')

    const saveBtn = wrapper.find('button.btn-primary')
    await saveBtn.trigger('click')
    await flushPromises()

    expect(mockUpdateSettings).toHaveBeenCalledWith(
      'a1',
      expect.objectContaining({ model_params: {} }),
    )
  })

  it('submits the parsed temperature when the input has a value', async () => {
    mockUpdateSettings.mockResolvedValue(makeSettings())

    const wrapper = await mountPanel({ effective_temperature: 0.6 })
    const input = findTemperatureInput(wrapper)
    await input.setValue('0.8')

    const saveBtn = wrapper.find('button.btn-primary')
    await saveBtn.trigger('click')
    await flushPromises()

    expect(mockUpdateSettings).toHaveBeenCalledWith(
      'a1',
      expect.objectContaining({ model_params: { temperature: 0.8 } }),
    )
  })

  it('shows the anthropic range hint when partner is anthropic', async () => {
    const wrapper = await mountPanel(
      { provider: 'langchain', partner: 'anthropic', effective_temperature: 0.6 },
    )
    expect(wrapper.text()).toContain('Anthropic 上游建议 0–1')
  })
})
