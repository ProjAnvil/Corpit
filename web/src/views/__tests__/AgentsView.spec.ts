/**
 * DSN_47 T20 — AgentsView profile-tab basic info editing:
 *   - the form prefills from the selected agent (role / level / dept)
 *   - save calls PATCH updateAgentBasic with the whole triple and refreshes
 *     the agent list
 */
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { setActivePinia, createPinia } from 'pinia'
import { createI18n } from 'vue-i18n'
import AgentsView from '../AgentsView.vue'
import { useCorpStore } from '@/stores/corp'
import zhCN from '@/i18n/zh-CN'
import * as api from '@/api/client'
import type { Agent } from '@/types'

// Mutable route stub so tests can drive ?tab= deep links (DSN_47 T22) and
// the permission-tier cases (T23).
const routeMock = vi.hoisted(() => ({ params: { id: 'a1' } as { id?: string }, query: {} as Record<string, string> }))

vi.mock('vue-router', () => ({
  useRoute: () => routeMock,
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

    getAgentSettings: vi.fn().mockResolvedValue({
      personality: { persona: '', temperament: 'balanced' },
      allowed_tools: [],
      max_turns: 10,
      provider: 'langchain',
      model: '',
      tool_mode: 'restricted',
      disabled_builtin_tools: [],
    }),
    updateAgentSettings: vi.fn(),
    listTools: vi.fn().mockResolvedValue({ tools: [] }),
    listProviders: vi.fn().mockResolvedValue({ available_types: [], providers: [] }),
    createAgent: vi.fn(),
    deleteAgent: vi.fn(),
    batchDeleteAgents: vi.fn(),
    listRoleTemplates: vi.fn().mockResolvedValue({ templates: [] }),
    updateAgentBasic: vi.fn().mockResolvedValue({}),
    listApprovalRules: vi.fn().mockResolvedValue({ rules: [] }),
    removeApprovalRule: vi.fn(),
    // Read-only subcomponents rendered on the tools / skills tabs.
    listMcpServices: vi.fn().mockResolvedValue({ services: [] }),
    listAgentSkills: vi.fn().mockResolvedValue({ skills: [] }),

  }
})

const i18n = createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': zhCN } })

function makeAgent(overrides = {}) {
  return {
    id: 'a1', name: 'Alice', role: 'Dev', level: 'IC', dept_id: 'd1',
    provider: 'langchain', model: '', status: 'idle',
    created_at: '2026-01-01T00:00:00Z', ...overrides,
  }
}

async function mountView() {
  const corpStore = useCorpStore()
  corpStore.agents = [makeAgent()]
  corpStore.departments = [{ id: 'd1', name: '工程部', created_at: '' }]
  const wrapper = mount(AgentsView, { global: { plugins: [i18n] } })
  await flushPromises()
  return wrapper
}

describe('AgentsView basic info editing (DSN_47 T20)', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
  })

  it('prefills role / level / dept from the agent', async () => {
    const wrapper = await mountView()
    expect((wrapper.find('input[type="text"]').element as HTMLInputElement).value).toBe('Dev')
    const selects = wrapper.findAll('select')
    expect((selects[0]!.element as HTMLSelectElement).value).toBe('IC')
    expect((selects[1]!.element as HTMLSelectElement).value).toBe('d1')
  })

  it('saves via updateAgentBasic with the whole triple and refreshes the list', async () => {
    const corpStore = useCorpStore()
    const fetchSpy = vi.spyOn(corpStore, 'fetchAgents').mockResolvedValue()
    const wrapper = await mountView()

    await wrapper.find('input[type="text"]').setValue('Architect')
    const selects = wrapper.findAll('select')
    await selects[0]!.setValue('VP')
    await selects[1]!.setValue('') // "no department" — explicit unbind
    const saveBtn = wrapper.findAll('button').find((b) => b.text().includes('保存基本信息'))
    expect(saveBtn).toBeDefined()
    await saveBtn!.trigger('click')
    await flushPromises()

    expect(api.updateAgentBasic).toHaveBeenCalledWith('a1', {
      role: 'Architect', level: 'VP', dept_id: '',
    })
    expect(fetchSpy).toHaveBeenCalled()
  })
})

// ---------------------------------------------------------------------------
// DSN_47 T23 — three-tier permission editor, migrated verbatim from
// AgentSettingsPanel.spec.ts (9 cases, :255-363 in the pre-T24 baseline).
// AgentsView mount is heavyweight: corpStore, router/route stubs and the
// listRoleTemplates/listApprovalRules/listMcpServices mocks above. Cases are
// simplified to "mount → switch to the tools tab → assert".
// ---------------------------------------------------------------------------

function makeAgentSettings(overrides: Record<string, unknown> = {}) {
  return {
    personality: { persona: 'test persona', temperament: 'balanced' as const },
    allowed_tools: ['corpit_whoami'],
    max_turns: 10,
    provider: 'langchain',
    model: '',
    partner: '',
    tool_mode: 'restricted' as const,
    disabled_builtin_tools: [] as string[],
    permission_mode: 'restricted' as const,
    ...overrides,
  }
}

async function mountAgentDetail(settingsOverrides: Record<string, unknown> = {}) {
  vi.mocked(api.getAgentSettings).mockResolvedValue(makeAgentSettings(settingsOverrides) as never)
  const corpStore = useCorpStore()
  corpStore.agents = [makeAgent()]
  const wrapper = mount(AgentsView, { global: { plugins: [i18n] } })
  await flushPromises()
  return wrapper
}

async function switchToToolsTab(wrapper: ReturnType<typeof mount>) {
  const tabBtn = wrapper.findAll('button').find((b) => b.text() === '工具权限')
  expect(tabBtn).toBeDefined()
  await tabBtn!.trigger('click')
  await flushPromises() // AgentMcpReadonly loads its summary
}

function tierRadio(wrapper: ReturnType<typeof mount>, value: string) {
  return wrapper.find(`input[name="permissionTier"][value="${value}"]`)
}

describe('AgentsView permission tier editor (DSN_47 T23)', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
    routeMock.query = {}
  })

  afterEach(() => {
    // Clean up the Teleported open-confirm modal between tests.
    document.body.innerHTML = ''
  })

  it('renders the three permission tiers on the tools tab', async () => {
    const wrapper = await mountAgentDetail()
    await switchToToolsTab(wrapper)
    expect(wrapper.text()).toContain('受限（默认）')
    expect(wrapper.text()).toContain('边界开放')
    expect(wrapper.text()).toContain('完全托管')
  })

  it('defaults to restricted when permission_mode is the legacy "default"', async () => {
    const wrapper = await mountAgentDetail({ permission_mode: 'default' })
    await switchToToolsTab(wrapper)
    expect((tierRadio(wrapper, 'restricted').element as HTMLInputElement).checked).toBe(true)
  })

  it('loads restricted when permission_mode is empty', async () => {
    const wrapper = await mountAgentDetail({ permission_mode: '' })
    await switchToToolsTab(wrapper)
    expect((tierRadio(wrapper, 'restricted').element as HTMLInputElement).checked).toBe(true)
  })

  it('loads supervised tier from stored permission_mode', async () => {
    const wrapper = await mountAgentDetail({ permission_mode: 'supervised' })
    await switchToToolsTab(wrapper)
    expect((tierRadio(wrapper, 'supervised').element as HTMLInputElement).checked).toBe(true)
  })

  it('selecting restricted applies immediately (no modal)', async () => {
    const wrapper = await mountAgentDetail({ permission_mode: 'supervised' })
    await switchToToolsTab(wrapper)
    const restrictedLabel = wrapper.findAll('label').find((l) => l.text().includes('受限（默认）'))!
    await restrictedLabel.trigger('click')
    // No confirmation modal should appear (Teleported content lives on body).
    expect(document.body.textContent).not.toContain('确认切换到「边界开放」档位')
    expect((tierRadio(wrapper, 'restricted').element as HTMLInputElement).checked).toBe(true)
  })

  it('selecting open shows the risk confirmation modal', async () => {
    const wrapper = await mountAgentDetail({ permission_mode: 'restricted' })
    await switchToToolsTab(wrapper)
    const openLabel = wrapper.findAll('label').find((l) => l.text().includes('边界开放'))!
    await openLabel.trigger('click')
    // Modal is teleported to document.body (Teleport target). Check there.
    expect(document.body.textContent).toContain('确认切换到「边界开放」档位')
    // Tier should NOT have changed yet
    expect((tierRadio(wrapper, 'open').element as HTMLInputElement).checked).toBe(false)
  })

  it('confirming the open modal switches the tier to open', async () => {
    const wrapper = await mountAgentDetail({ permission_mode: 'restricted' })
    await switchToToolsTab(wrapper)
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
    const html = wrapper.html()
    expect(html).toContain('value="open"')
    expect(html).toMatch(/value="open"[^>]*checked|checked[^>]*value="open"/)
  })

  it('cancelling the open modal leaves the tier unchanged', async () => {
    const wrapper = await mountAgentDetail({ permission_mode: 'restricted' })
    await switchToToolsTab(wrapper)
    const openLabel = wrapper.findAll('label').find((l) => l.text().includes('边界开放'))!
    await openLabel.trigger('click')

    const cancelBtn = Array.from(document.body.querySelectorAll('button'))
      .find((b) => b.textContent?.includes('取消'))
    expect(cancelBtn).toBeDefined()
    cancelBtn!.dispatchEvent(new MouseEvent('click', { bubbles: true }))
    await flushPromises()

    expect((tierRadio(wrapper, 'open').element as HTMLInputElement).checked).toBe(false)
    expect((tierRadio(wrapper, 'restricted').element as HTMLInputElement).checked).toBe(true)
  })

  it('persists the canonical tier (restricted) on save even if stored was "default"', async () => {
    vi.mocked(api.updateAgentSettings).mockResolvedValue(makeAgentSettings() as never)
    const wrapper = await mountAgentDetail({ permission_mode: 'default' })
    await switchToToolsTab(wrapper)

    const saveBtn = wrapper.findAll('button').find((b) => b.text().includes('保存设置'))
    expect(saveBtn).toBeDefined()
    await saveBtn!.trigger('click')
    await flushPromises()

    expect(api.updateAgentSettings).toHaveBeenCalledWith(
      'a1',
      expect.objectContaining({ permission_mode: 'restricted' }),
    )
  })
})

// ---------------------------------------------------------------------------
// DSN_47 T25 — the approval-rules tab is read-only now (AC-7): rules are
// managed centrally in /settings/permissions.
// ---------------------------------------------------------------------------

describe('AgentsView approval tab is read-only (DSN_47 T25)', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
    routeMock.query = {}
  })

  it('lists rules without delete buttons and links to the permission boundary settings', async () => {
    vi.mocked(api.listApprovalRules).mockResolvedValue({
      rules: [{ id: 'r1', agent_id: 'a1', tool_name: 'Bash', decision: 'always_allow' }],
    } as never)
    const wrapper = await mountAgentDetail()
    const tabBtn = wrapper.findAll('button').find((b) => b.text() === '权限审批')
    expect(tabBtn).toBeDefined()
    await tabBtn!.trigger('click')
    await flushPromises()

    // The rule is listed read-only…
    expect(wrapper.text()).toContain('Bash')
    expect(wrapper.text()).toContain('始终允许')
    // …with no per-rule delete affordance…
    expect(wrapper.findAll('button').some((b) => b.attributes('title') === '删除规则')).toBe(false)
    expect(wrapper.vm as any).not.toHaveProperty('handleRemoveRule')
    // …and a pointer to the central permission boundary settings.
    expect(wrapper.text()).toContain('审批规则在权限边界设置中统一管理')
    expect(wrapper.html()).toContain('/settings/permissions')
  })
})

// ---------------------------------------------------------------------------
// DSN_47 T34 (AC-1) — the MCP slice is exclusively owned by useMcpAssembly:
// AgentsView's own handleSave must never carry mcp_services / allow_all_mcp
// (currently satisfied statically, this guard prevents future regressions).
// ---------------------------------------------------------------------------

describe('AgentsView handleSave does not touch the MCP slice (DSN_47 T34)', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
    routeMock.query = {}
  })

  it('handleSave payload excludes mcp_services / allow_all_mcp', async () => {
    vi.mocked(api.updateAgentSettings).mockResolvedValue(makeAgentSettings() as never)
    const wrapper = await mountAgentDetail()
    const saveBtn = wrapper.findAll('button').find((b) => b.text().includes('保存设置'))
    expect(saveBtn).toBeDefined()
    await saveBtn!.trigger('click')
    await flushPromises()

    expect(api.updateAgentSettings).toHaveBeenCalledTimes(1)
    const payload = vi.mocked(api.updateAgentSettings).mock.calls[0]![1] as Record<string, unknown>
    expect(Object.keys(payload)).not.toContain('mcp_services')
    expect(Object.keys(payload)).not.toContain('allow_all_mcp')
  })
})

// ---------------------------------------------------------------------------
// Model overview (P2) + model tab service selector (P1)
// ---------------------------------------------------------------------------

describe('AgentsView team model overview (P2)', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    routeMock.params = {} as { id?: string } // no agent selected
  })
  afterEach(() => {
    routeMock.params = { id: 'a1' }
  })

  it('renders services grouped with member chips and the unassigned group', async () => {
    vi.mocked(api.listProviders).mockResolvedValue({
      available_types: ['langchain'],
      providers: [
        { id: 's1', name: 'deepseek', type: 'langchain', enabled: true, partner: 'openai', model: 'deepseek-v4-flash', is_default: true, has_api_key: true, created_at: '' },
        { id: 's2', name: 'local', type: 'langchain', enabled: true, partner: 'ollama', model: 'llama3', has_api_key: false, base_url: 'http://x:11434', created_at: '' },
      ] as never,
    })
    vi.mocked(api.listAgents).mockResolvedValue({
      items: [
        makeAgent({ id: 'a1', name: 'Alice', provider_profile: 'deepseek' }),
        makeAgent({ id: 'a2', name: 'Bob', provider_profile: 'local', model: 'qwen2.5:0.5b' }),
        makeAgent({ id: 'a3', name: 'Carol' }),
      ],
      next_cursor: null,
    } as never)
    const corpStore = useCorpStore()
    corpStore.agents = []
    vi.spyOn(corpStore, 'fetchAgents').mockImplementation(async () => {
      corpStore.agents = [
        makeAgent({ id: 'a1', name: 'Alice', provider_profile: 'deepseek' }),
        makeAgent({ id: 'a2', name: 'Bob', provider_profile: 'local', model: 'qwen2.5:0.5b' }),
        makeAgent({ id: 'a3', name: 'Carol' }),
      ]
    })

    const wrapper = await mountView()
    expect(wrapper.text()).toContain('团队模型总览')
    expect(wrapper.text()).toContain('全司默认')
    expect(wrapper.text()).toContain('未分配服务（1）')
    expect(wrapper.text()).toContain('⚡qwen2.5:0.5b')
  })

  it('shows the create-first-service empty state when no services exist', async () => {
    vi.mocked(api.listProviders).mockResolvedValue({ available_types: [], providers: [] })
    vi.mocked(api.listAgents).mockResolvedValue({ items: [], next_cursor: null } as never)
    const corpStore = useCorpStore()
    corpStore.agents = []
    vi.spyOn(corpStore, 'fetchAgents').mockResolvedValue()
    const wrapper = await mountView()
    expect(wrapper.text()).toContain('还没有模型服务')
  })
})

describe('AgentsView model tab service selector (P1)', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    routeMock.params = { id: 'a1' }
    vi.mocked(api.listProviders).mockResolvedValue({
      available_types: ['langchain'],
      providers: [
        { id: 's1', name: 'deepseek', type: 'langchain', enabled: true, partner: 'openai', model: 'deepseek-v4-flash', is_default: true, has_api_key: true, created_at: '' },
      ] as never,
    })
  })

  it('warns on retired alias input with the fix-up button', async () => {
    const wrapper = await mountAgentDetail({ model: 'sonnet', provider_profile: 'deepseek' })
    const modelTab = wrapper.findAll('button').find((b) => b.text() === '模型设置')
    expect(modelTab).toBeDefined()
    await modelTab!.trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('已退役的别名')
    // The effective chain shows the service default under an alias model.
    expect(wrapper.text()).toContain('服务默认模型')
  })

  it('dirty-check disables save until a model field changes', async () => {
    const wrapper = await mountAgentDetail({ provider_profile: 'deepseek', max_turns: 10 })
    const modelTab = wrapper.findAll('button').find((b) => b.text() === '模型设置')
    await modelTab!.trigger('click')
    await flushPromises()
    const saveBtn = wrapper.findAll('button').find((b) => b.text().includes('保存模型设置') || b.text() === '未更改')
    expect(saveBtn).toBeDefined()
    expect(saveBtn!.text()).toBe('未更改')
  })
})

describe('AgentsView header readiness badge', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
    routeMock.params = { id: 'a1' }
    routeMock.query = {}
  })

  async function mountWithAgent(overrides: Partial<Agent> = {}) {
    const corpStore = useCorpStore()
    // AgentsView refreshes the agent list on mount; keep the seeded agent so
    // the detail header stays rendered.
    vi.spyOn(corpStore, 'fetchAgents').mockResolvedValue()
    corpStore.agents = [makeAgent(overrides) as Agent]
    corpStore.departments = [{ id: 'd1', name: '工程部', created_at: '' }]
    const wrapper = mount(AgentsView, { global: { plugins: [i18n] } })
    await flushPromises()
    return wrapper
  }

  it('shows a warning badge when no model service is bound', async () => {
    const wrapper = await mountWithAgent()
    const badge = wrapper.find('.badge')
    expect(badge.exists()).toBe(true)
    expect(badge.classes()).toContain('badge-warning')
    expect(badge.classes()).not.toContain('badge-success')
    expect(badge.text()).toContain('未分配服务')
  })

  it('shows a success badge for a bound idle agent', async () => {
    const wrapper = await mountWithAgent({ provider_profile: 'deepseek' })
    const badge = wrapper.find('.badge')
    expect(badge.classes()).toContain('badge-success')
    expect(badge.text()).toContain('空闲')
  })
})
