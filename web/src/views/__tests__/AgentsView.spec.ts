/**
 * DSN_47 T20 — AgentsView profile-tab basic info editing:
 *   - the form prefills from the selected agent (role / level / dept)
 *   - save calls PATCH updateAgentBasic with the whole triple and refreshes
 *     the agent list
 */
import { describe, it, expect, vi, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { setActivePinia, createPinia } from 'pinia'
import { createI18n } from 'vue-i18n'
import AgentsView from '../AgentsView.vue'
import { useCorpStore } from '@/stores/corp'
import zhCN from '@/i18n/zh-CN'
import * as api from '@/api/client'

vi.mock('vue-router', () => ({
  useRoute: () => ({ params: { id: 'a1' }, query: {} }),
  useRouter: () => ({ push: vi.fn() }),
}))

vi.mock('@/api/client', () => ({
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
}))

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
    await selects[1]!.setValue('') // 「无部门」— explicit unbind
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
