import { describe, it, expect, vi, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { setActivePinia, createPinia } from 'pinia'
import AgentSettingsPanel from '../AgentSettingsPanel.vue'
import { useCorpStore } from '@/stores/corp'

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
}))

import {
  getAgentSettings,
  updateAgentSettings,
  listExternalSkills,
  listTools,
} from '@/api/client'

const mockGetSettings = vi.mocked(getAgentSettings)
const mockUpdateSettings = vi.mocked(updateAgentSettings)
const mockListSkills = vi.mocked(listExternalSkills)
const mockListTools = vi.mocked(listTools)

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
    permission_mode: 'default' as const,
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

  async function mountPanel(settingsOverrides: Record<string, unknown> = {}) {
    const settings = makeSettings(settingsOverrides)
    mockGetSettings.mockResolvedValue(settings)
    mockListSkills.mockResolvedValue({ skills: [] } as any)
    mockListTools.mockResolvedValue({ tools: [] } as any)

    const wrapper = mount(AgentSettingsPanel, {
      props: { agentId: 'a1' },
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
    expect(states[0].checked).toBe(true) // Read
    expect(states[1].checked).toBe(false) // Write
    expect(states[2].checked).toBe(true) // Edit
    expect(states[3].checked).toBe(false) // Bash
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
    expect((checkboxes[3].element as HTMLInputElement).checked).toBe(true) // Bash

    // Click the Bash row to toggle it off
    const bashRow = wrapper.findAll('.checkbox-warning')[3]
    await bashRow.trigger('change')
    await flushPromises()

    // Now verify Bash is unchecked
    checkboxes = wrapper.findAll('input[type="checkbox"].checkbox-warning')
    expect((checkboxes[3].element as HTMLInputElement).checked).toBe(false)
  })
})
