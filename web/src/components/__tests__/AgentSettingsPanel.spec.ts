/**
 * DSN_47 T24 — AgentSettingsPanel is a read-only card now (AC-2): all
 * editing converged into the team-page member detail. These tests cover the
 * read-only rendering and the "go to member detail" deep links only; the
 * former editing-behavior cases (tool-mode radios, builtin checkboxes,
 * three-tier selector, temperature input, provider select, handleSave) were
 * deleted with the editors — the tier cases moved to AgentsView.spec.ts in
 * T23.
 */
import { describe, it, expect, vi, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { setActivePinia, createPinia } from 'pinia'
import { createI18n } from 'vue-i18n'
import AgentSettingsPanel from '../AgentSettingsPanel.vue'
import { useCorpStore } from '@/stores/corp'
import zhCN from '@/i18n/zh-CN'

vi.mock('@/api/client', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/api/client')>()
  // Anything this test does not stub explicitly becomes a vi.fn() instead
  // of the real client: a missed stub then fails loudly rather than
  // firing a real request that the store may swallow.
  const auto = Object.fromEntries(Object.keys(actual).map((k) => [k, vi.fn()]))
  return {
    ...auto,

    getAgentSettings: vi.fn(),
    listAgentSkills: vi.fn(),
    listTools: vi.fn(),
    listProviders: vi.fn(),

  }
})

import { getAgentSettings, listAgentSkills } from '@/api/client'

const mockGetSettings = vi.mocked(getAgentSettings)
const mockListSkills = vi.mocked(listAgentSkills)

// Shared i18n instance so the tier labels resolve to the zh-CN strings the
// assertions look for.
const i18n = createI18n({
  legacy: false,
  locale: 'zh-CN',
  messages: { 'zh-CN': zhCN },
})

// RouterLink stub: the panel is mounted without a real router; the stub
// renders the target as a data attribute so the deep links are assertable.
const RouterLinkStub = {
  props: ['to'],
  template: '<a class="panel-link" :data-to="to"><slot /></a>',
}

function makeSettings(overrides: Record<string, unknown> = {}) {
  return {
    personality: { persona: 'test persona', temperament: 'balanced' as const },
    allowed_tools: ['corpit_whoami'],
    max_turns: 10,
    provider: 'langchain',
    provider_profile: 'langchain-anthropic',
    partner: 'anthropic',
    model: 'sonnet',
    external_skills: [],
    tool_mode: 'restricted' as const,
    disabled_builtin_tools: [] as string[],
    permission_mode: 'restricted' as const,
    ...overrides,
  }
}

describe('AgentSettingsPanel (read-only card, DSN_47 T24)', () => {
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
    mockGetSettings.mockResolvedValue(makeSettings(settingsOverrides) as never)
    mockListSkills.mockResolvedValue({ skills: [] } as never)

    const wrapper = mount(AgentSettingsPanel, {
      props: { agentId: 'a1' },
      global: {
        plugins: [i18n],
        components: { RouterLink: RouterLinkStub },
      },
    })
    await flushPromises()
    return wrapper
  }

  it('renders agent name and role', async () => {
    const wrapper = await mountPanel()
    expect(wrapper.text()).toContain('Charlie')
    expect(wrapper.text()).toContain('后端工程师')
  })

  it('renders persona and temperament read-only (no editable fields)', async () => {
    const wrapper = await mountPanel()
    expect(wrapper.text()).toContain('test persona')
    expect(wrapper.text()).toContain('张弛有度')
    // No editing affordances anywhere in the panel.
    expect(wrapper.findAll('textarea')).toHaveLength(0)
    expect(wrapper.findAll('input')).toHaveLength(0)
    expect(wrapper.findAll('select')).toHaveLength(0)
  })

  it('has no save button and no handleSave (AC-2)', async () => {
    const wrapper = await mountPanel()
    expect(wrapper.text()).not.toContain('保存设置')
    expect(wrapper.findAll('button.btn-primary')).toHaveLength(0)
    // No editing logic remains on the instance (the compile-time import
    // removal is additionally covered by the AC-2 grep).
    expect(wrapper.vm as any).not.toHaveProperty('handleSave')
    expect(wrapper.vm as any).not.toHaveProperty('saving')
  })

  it('renders the tool-mode badge (restricted) with the enabled builtin tools summary', async () => {
    const wrapper = await mountPanel({ disabled_builtin_tools: ['Bash'] })
    expect(wrapper.text()).toContain('限制模式')
    expect(wrapper.text()).toContain('启用内置工具：Read / Write / Edit')
  })

  it('renders the tool-mode badge (open) without the builtin tools summary', async () => {
    const wrapper = await mountPanel({ tool_mode: 'open' })
    expect(wrapper.text()).toContain('开放模式')
    expect(wrapper.text()).not.toContain('启用内置工具')
  })

  it('normalizes the legacy "default" permission_mode to the restricted tier badge', async () => {
    const wrapper = await mountPanel({ permission_mode: 'default' })
    expect(wrapper.text()).toContain('受限（默认）')
  })

  it('renders the supervised tier badge from the stored permission_mode', async () => {
    const wrapper = await mountPanel({ permission_mode: 'supervised' })
    expect(wrapper.text()).toContain('完全托管')
  })

  it('renders model info read-only (profile / partner / model / maxTurns)', async () => {
    const wrapper = await mountPanel({ model: 'claude-sonnet-4', max_turns: 20 })
    expect(wrapper.text()).toContain('langchain-anthropic')
    expect(wrapper.text()).toContain('anthropic')
    expect(wrapper.text()).toContain('claude-sonnet-4')
    expect(wrapper.text()).toContain('20')
  })

  it('links every former editor block to the member detail with the right ?tab=', async () => {
    const wrapper = await mountPanel()
    // AgentSkillsReadonly keeps its own deep link into the skills center;
    // only the /agents deep links belong to the former editor blocks.
    const targets = wrapper.findAll('a.panel-link')
      .map((a) => a.attributes('data-to'))
      .filter((to) => to!.startsWith('/agents/'))
    // persona → personality, tools → tools (tool mode + permission tier), model → model
    expect(targets).toContain('/agents/a1?tab=personality')
    expect(targets.filter((to) => to === '/agents/a1?tab=tools').length).toBe(2)
    expect(targets).toContain('/agents/a1?tab=model')
    // No other member-detail link shapes
    expect(targets.every((to) => /^\/agents\/a1\?tab=(personality|tools|model)$/.test(to!))).toBe(true)
  })
})
