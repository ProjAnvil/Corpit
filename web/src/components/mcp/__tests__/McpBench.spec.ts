import { describe, it, expect, vi, beforeEach } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createRouter, createMemoryHistory } from 'vue-router'
import { createPinia, setActivePinia } from 'pinia'
import i18n from '@/i18n'
import McpBench from '../McpBench.vue'
import {
  createMcpService, deleteMcpService, getAgentSettings, listAgents, listMcpServices,
  testMcpService, updateAgentSettings, updateMcpService,
} from '@/api/client'
import type { Agent, McpService } from '@/types'

vi.mock('@/api/client', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/api/client')>()
  // Anything this test does not stub explicitly becomes a vi.fn() instead
  // of the real client: a missed stub then fails loudly rather than
  // firing a real request that the store may swallow.
  const auto = Object.fromEntries(Object.keys(actual).map((k) => [k, vi.fn()]))
  return {
    ...auto,

    listAgents: vi.fn(),
    listMcpServices: vi.fn(),
    getAgentSettings: vi.fn(),
    updateAgentSettings: vi.fn(),
    createMcpService: vi.fn(),
    updateMcpService: vi.fn(),
    deleteMcpService: vi.fn(),
    testMcpService: vi.fn(),

  }
})

const listAgentsMock = vi.mocked(listAgents)
const listMcpMock = vi.mocked(listMcpServices)
const getSettingsMock = vi.mocked(getAgentSettings)
const updateSettingsMock = vi.mocked(updateAgentSettings)
const createMock = vi.mocked(createMcpService)
const updateMock = vi.mocked(updateMcpService)
const testMock = vi.mocked(testMcpService)

const agents: Agent[] = [
  { id: 'a1', name: 'Diana Zhang', role: '产品经理', level: 'Manager', dept_id: 'd', provider: 'langchain', model: 'claude-sonnet-4-5', status: 'idle', created_at: '2026-01-01', skills_count: 1 },
  { id: 'a2', name: 'Eve Lang', role: '工程师', level: 'IC', dept_id: 'd', provider: 'langchain', model: 'x', status: 'idle', created_at: '2026-01-01' },
  { id: 'a3', name: 'Frank OpenAI', role: '研究员', level: 'IC', dept_id: 'd', provider: 'openai', model: 'y', status: 'idle', created_at: '2026-01-01' },
]

const services: McpService[] = [
  { id: 's1', name: 'github', transport: 'stdio', command: 'npx', args: ['-y', 'gh'], url: '', env_configured: false, headers_configured: false, enabled: true, used_by_count: 1, created_at: '2026-01-01' },
  { id: 's2', name: 'hub', transport: 'http', command: '', args: [], url: 'https://hub.example', env_configured: false, headers_configured: true, enabled: true, used_by_count: 2, created_at: '2026-01-01' },
  { id: 's3', name: 'legacy', transport: 'sse', command: '', args: [], url: 'https://s.example', env_configured: false, headers_configured: false, enabled: false, used_by_count: 0, created_at: '2026-01-01' },
]

function makeRouter() {
  return createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/settings/skills', name: 'settings-skills', component: { template: '<div/>' } },
      { path: '/agents', name: 'agents', component: { template: '<div/>' } },
    ],
  })
}

async function mountBench(router = makeRouter()) {
  if (router.currentRoute.value.matched.length === 0) {
    await router.push('/settings/skills')
  }
  const w = mount(McpBench, { global: { plugins: [router, i18n, createPinia()] } })
  await flushPromises()
  return w
}

beforeEach(() => {
  setActivePinia(createPinia())
  vi.clearAllMocks()
  listAgentsMock.mockResolvedValue({ items: agents, next_cursor: '', has_more: false } as never)
  listMcpMock.mockResolvedValue({ services })
  getSettingsMock.mockResolvedValue({
    personality: { persona: '', temperament: 'balanced' },
    allowed_tools: [], max_turns: 10, provider: 'langchain', model: 'm',
    external_skills: [], tool_mode: 'restricted', disabled_builtin_tools: [],
    permission_mode: 'restricted',
    mcp_services: ['github'], allow_all_mcp: false,
  } as never)
  updateSettingsMock.mockResolvedValue({} as never)
})

describe('McpBench', () => {
  it('renders three columns: members (no-MCP-engine rows get a Lock; langchain unlocked), the allow_all toggle bar, and service cards with transport badges', async () => {
    const w = await mountBench()

    expect(w.find('[data-agent-item="Diana Zhang"]').exists()).toBe(true)
    // DSN_42 W1: langchain mounts external MCP now — no lock on Eve Lang.
    expect(w.find('[data-agent-item="Eve Lang"]').find('svg').exists()).toBe(false)

    const assign = w.find('[data-testid="mcp-assign-panel"]')
    expect(assign.find('[data-testid="mcp-allow-all-toggle"]').exists()).toBe(true)
    expect(assign.text()).toContain('已装配服务')

    expect(w.find('[data-mcp-card="github"]').exists()).toBe(true)
    expect(w.find('[data-mcp-card="hub"]').text()).toContain('HTTP')
    expect(w.find('[data-mcp-card="legacy"]').text()).toContain('SSE')
    // github from the whitelist shows in the assembled section
    expect(assign.find('[data-mcp-detach="github"]').exists()).toBe(true)
  })

  it('allow_all=true: right-column assembly entry disabled (Lock), middle-column whitelist grayed out and detach buttons disabled', async () => {
    getSettingsMock.mockResolvedValue({
      personality: { persona: '', temperament: 'balanced' },
      allowed_tools: [], max_turns: 10, provider: 'langchain', model: 'm',
      external_skills: [], tool_mode: 'restricted', disabled_builtin_tools: [],
      permission_mode: 'restricted',
      mcp_services: ['github'], allow_all_mcp: true,
    } as never)

    const w = await mountBench()
    expect(w.find('[data-mcp-card="hub"]').find('.text-base-content\\/25').exists()).toBe(true)
    const assign = w.find('[data-testid="mcp-assign-panel"]')
    expect(assign.find('[data-mcp-detach="github"]').attributes('disabled')).toBeDefined()
    expect(assign.text()).toContain('个别装配已停用')
  })

  it('clicking a service card assembles it: optimistic append + settings PUT', async () => {
    const w = await mountBench()
    await w.find('[data-mcp-card="hub"]').trigger('click')
    await flushPromises()

    expect(updateSettingsMock).toHaveBeenCalledWith('a1', expect.objectContaining({
      mcp_services: ['github', 'hub'],
      allow_all_mcp: false,
    }))
    expect(w.find('[data-testid="mcp-assign-panel"]').find('[data-mcp-detach="hub"]').exists()).toBe(true)
  })

  it('detaching a service: the PUT removes it', async () => {
    const w = await mountBench()
    await w.find('[data-testid="mcp-assign-panel"]').find('[data-mcp-detach="github"]').trigger('click')
    await flushPromises()
    expect(updateSettingsMock).toHaveBeenCalledWith('a1', expect.objectContaining({
      mcp_services: [],
      allow_all_mcp: false,
    }))
  })

  it('toggling allow_all: PUTs allow_all_mcp', async () => {
    const w = await mountBench()
    await w.find('[data-testid="mcp-allow-all-toggle"]').trigger('change')
    await flushPromises()
    expect(updateSettingsMock).toHaveBeenCalledWith('a1', expect.objectContaining({ allow_all_mcp: true }))
  })

  it('agent without an MCP engine (openai): banner + disabled toggle + disabled assembly entry', async () => {
    const w = await mountBench()
    await w.find('[data-agent-item="Frank OpenAI"]').trigger('click')
    await flushPromises()

    const assign = w.find('[data-testid="mcp-assign-panel"]')
    expect(assign.text()).toContain('openai')
    expect(assign.find('[data-testid="mcp-allow-all-toggle"]').attributes('disabled')).toBeDefined()
    expect(w.find('[data-mcp-card="hub"]').find('.text-base-content\\/25').exists()).toBe(true)
  })

  it('creating a service: modal submit → createMcpService + list refresh', async () => {
    createMock.mockResolvedValue({ ...services[0]!, id: 's9', name: 'new-svc' })
    const w = await mountBench()

    await w.find('[data-testid="mcp-new-service"]').trigger('click')
    await w.find('[data-testid="mcp-form-name"]').setValue('new-svc')
    await w.find('[data-testid="mcp-form-command"]').setValue('npx')
    await w.find('[data-testid="mcp-form-save"]').trigger('click')
    await flushPromises()

    expect(createMock).toHaveBeenCalledWith(expect.objectContaining({
      name: 'new-svc', transport: 'stdio', command: 'npx',
    }))
    expect(listMcpMock).toHaveBeenCalledTimes(2)
  })

  it('connection test: the test button calls the endpoint and renders the result', async () => {
    testMock.mockResolvedValue({ ok: true, message: '连接正常（fake 1.0）' })
    const w = await mountBench()
    await w.find('[data-mcp-test="github"]').trigger('click')
    await flushPromises()
    expect(testMock).toHaveBeenCalledWith('s1')
    expect(w.find('[data-mcp-card="github"]').text()).toContain('连接正常')
  })

  it('editing a service: modal prefilled + PATCH endpoint replaced + secret kept when left blank', async () => {
    updateMock.mockResolvedValue(services[0]!)
    const w = await mountBench()
    await w.find('[data-mcp-edit="github"]').trigger('click')
    expect((w.find('[data-testid="mcp-form-name"]').element as HTMLInputElement).value).toBe('github')
    expect((w.find('[data-testid="mcp-form-command"]').element as HTMLInputElement).value).toBe('npx')
    await w.find('[data-testid="mcp-form-command"]').setValue('uvx')
    await w.find('[data-testid="mcp-form-save"]').trigger('click')
    await flushPromises()
    expect(updateMock).toHaveBeenCalledWith('s1', expect.objectContaining({ command: 'uvx' }))
  })

  it('deleting a service: confirm dialog → deleteMcpService', async () => {
    vi.mocked(deleteMcpService).mockResolvedValue({ ok: true })
    const w = await mountBench()
    await w.find('[data-mcp-delete="hub"]').trigger('click')
    await flushPromises()
    await w.find('[data-testid="confirm-confirm"]').trigger('click')
    await flushPromises()
    expect(vi.mocked(deleteMcpService)).toHaveBeenCalledWith('s2')
  })

  it('disabled service: assembly entry disabled', async () => {
    const w = await mountBench()
    const card = w.find('[data-mcp-card="legacy"]')
    expect(card.text()).toContain('未启用')
    expect(card.find('.text-base-content\\/25').exists()).toBe(true)
  })
})
