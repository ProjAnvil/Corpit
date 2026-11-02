import { describe, it, expect, vi, beforeEach } from 'vitest'
import { DOMWrapper, flushPromises, mount } from '@vue/test-utils'
import { createRouter, createMemoryHistory } from 'vue-router'
import { createPinia, setActivePinia } from 'pinia'
import i18n from '@/i18n'
import AssemblyBench from '../AssemblyBench.vue'
import { attachAgentSkill, deleteSkill, listAgentSkills, listAgents, listSkillLibrary } from '@/api/client'
import type { Agent, AgentSkillAttachment, SkillLibraryItem } from '@/types'

vi.mock('@/api/client', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/api/client')>()
  // Anything this test does not stub explicitly becomes a vi.fn() instead
  // of the real client: a missed stub then fails loudly rather than
  // firing a real request that the store may swallow.
  const auto = Object.fromEntries(Object.keys(actual).map((k) => [k, vi.fn()]))
  return {
    ...auto,

    listAgents: vi.fn(),
    listAgentSkills: vi.fn(),
    listSkillLibrary: vi.fn(),
    attachAgentSkill: vi.fn(),
    detachAgentSkill: vi.fn(),
    deleteSkill: vi.fn(),

  }
})

const listAgentsMock = vi.mocked(listAgents)
const listAgentSkillsMock = vi.mocked(listAgentSkills)
const listSkillLibraryMock = vi.mocked(listSkillLibrary)
const attachMock = vi.mocked(attachAgentSkill)
const deleteSkillMock = vi.mocked(deleteSkill)

const agents: Agent[] = [
  { id: 'a1', name: 'Diana Zhang', role: '产品经理', level: 'Manager', dept_id: 'd1', provider: 'langchain', model: 'claude-sonnet-4-5', status: 'idle', created_at: '2026-01-01', skills_count: 1 },
  { id: 'a2', name: 'Charlie Li', role: '后端工程师', level: 'IC', dept_id: 'd2', provider: 'langchain', model: 'claude-sonnet-4-5', status: 'idle', created_at: '2026-01-01', skills_count: 1 },
]

const library: SkillLibraryItem[] = [
  { id: 'sk-1', name: 'divergent-thinking', description: '发散思维', source: 'bundled', enabled: true },
  { id: 'sk-2', name: 'five-whys', description: '五问根因', source: 'bundled', enabled: true },
  { id: 'sk-3', name: 'code-review', description: '评审', source: 'claude', enabled: true },
  { id: 'sk-4', name: 'legacy-doc', description: '停用', source: 'workspace', enabled: false },
]

const dianaInstalled: AgentSkillAttachment[] = [
  { name: 'divergent-thinking', description: '发散思维', source: 'bundled', pinned: true, origin: 'builtin' },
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
  const wrapper = mount(AssemblyBench, {
    global: { plugins: [router, i18n, createPinia()] },
  })
  await flushPromises()
  return wrapper
}

beforeEach(() => {
  setActivePinia(createPinia())
  vi.clearAllMocks()
  listAgentsMock.mockResolvedValue({ items: agents, next_cursor: '', has_more: false } as never)
  listSkillLibraryMock.mockResolvedValue({ skills: library })
  listAgentSkillsMock.mockResolvedValue({ skills: dianaInstalled })
})

describe('AssemblyBench', () => {
  it('renders three columns: member roster (with count badges), installed section with pinned cards showing lock and default badge, and the library grouped by source', async () => {
    const w = await mountBench()

    // Roster entries + count badges.
    expect(w.find('[data-agent-item="Diana Zhang"]').exists()).toBe(true)
    expect(w.find('[data-agent-item="Charlie Li"]').exists()).toBe(true)
    expect(w.find('[data-agent-item="Diana Zhang"]').text()).toContain('1')

    // Pinned default: lock title + default badge, no detach button.
    const pinned = w.find('[data-installed-card="divergent-thinking"]')
    expect(pinned.exists()).toBe(true)
    expect(pinned.text()).toContain('默认')
    expect(pinned.find('[data-detach="divergent-thinking"]').exists()).toBe(false)

    // Library grouped by source headings.
    expect(w.text()).toContain('内置')
    expect(w.text()).toContain('Claude Code')
    expect(w.text()).toContain('工作区')
  })

  it('clicking a library card assembles it: optimistic pending → settled by the server list', async () => {
    const afterAttach: AgentSkillAttachment[] = [
      ...dianaInstalled,
      { name: 'five-whys', description: '五问根因', source: 'bundled', pinned: false, origin: 'human' },
    ]
    attachMock.mockResolvedValue({ skills: afterAttach })

    const w = await mountBench()
    await w.find('[data-skill-card="five-whys"]').trigger('click')
    await flushPromises()

    expect(attachMock).toHaveBeenCalledWith('a1', 'five-whys')
    expect(w.find('[data-installed-card="five-whys"]').exists()).toBe(true)
    // Library card flips to assembled state.
    expect(w.find('[data-skill-card="five-whys"]').attributes('aria-disabled')).toBe('true')
  })

  it('clicking an already-assembled library card fires no request', async () => {
    const w = await mountBench()
    await w.find('[data-skill-card="divergent-thinking"]').trigger('click')
    await flushPromises()
    expect(attachMock).not.toHaveBeenCalled()
  })

  it('disabled library cards are disabled and fire no request', async () => {
    const w = await mountBench()
    const card = w.find('[data-skill-card="legacy-doc"]')
    expect(card.attributes('aria-disabled')).toBe('true')
    await card.trigger('click')
    await flushPromises()
    expect(attachMock).not.toHaveBeenCalled()
  })

  it('switching members loads that member\'s installed list', async () => {
    const charlieSkills: AgentSkillAttachment[] = [
      { name: 'five-whys', description: '五问根因', source: 'bundled', pinned: true, origin: 'builtin' },
    ]
    listAgentSkillsMock.mockResolvedValue({ skills: charlieSkills })

    const w = await mountBench()
    await w.find('[data-agent-item="Charlie Li"]').trigger('click')
    await flushPromises()

    expect(listAgentSkillsMock).toHaveBeenCalledWith('a2')
    expect(w.find('[data-installed-card="five-whys"]').exists()).toBe(true)
    expect(w.find('[data-installed-card="divergent-thinking"]').exists()).toBe(false)
  })

  it('empty library shows the empty state and emits scan-request', async () => {
    listSkillLibraryMock.mockResolvedValue({ skills: [] })
    const w = await mountBench()
    const empty = w.find('[data-testid="skill-library-panel"]')
    expect(empty.text()).toContain('技能库为空')
    await w.find('[data-testid="skill-library-panel"] button').trigger('click')
    expect(w.emitted('scan-request')).toHaveLength(1)
  })

  it('?agent= query preselects the member', async () => {
    const router = makeRouter()
    await router.push('/settings/skills?agent=a2')
    const w = await mountBench(router)
    expect(listAgentSkillsMock).toHaveBeenCalledWith('a2')
    expect(w.find('[data-agent-item="Charlie Li"]').classes().some((c) => c.includes('bg-primary/10'))).toBe(true)
  })

  it('bundled skill cards render no delete button; non-bundled ones do', async () => {
    const w = await mountBench()
    expect(w.find('[data-delete-skill="five-whys"]').exists()).toBe(false)
    expect(w.find('[data-delete-skill="divergent-thinking"]').exists()).toBe(false)
    expect(w.find('[data-delete-skill="code-review"]').exists()).toBe(true)
  })

  it('clicking delete does not trigger attach and opens the confirm modal; cancel does not call deleteSkill', async () => {
    const w = await mountBench()
    await w.find('[data-delete-skill="code-review"]').trigger('click')
    await flushPromises()

    expect(attachMock).not.toHaveBeenCalled()
    // Modal is teleported to document.body (Teleport target). Check there —
    // repo precedent from AgentSettingsPanel.spec.
    expect(document.body.textContent).toContain('删除技能「code-review」？')
    // The confirm copy must include the "re-import" revival hint
    expect(document.body.textContent).toContain('重新导入')

    const cancel = new DOMWrapper(document.querySelector('[data-testid="skill-delete-modal"] button.btn-ghost')!)
    await cancel.trigger('click')
    await flushPromises()
    expect(deleteSkillMock).not.toHaveBeenCalled()
    expect(document.querySelector('[data-testid="skill-delete-modal"]')).toBeNull()
  })

  it('after confirming deletion, calls deleteSkill and refreshes library and installed', async () => {
    deleteSkillMock.mockResolvedValue({ ok: true })
    const w = await mountBench()
    const listCallsBefore = listSkillLibraryMock.mock.calls.length
    const installedCallsBefore = listAgentSkillsMock.mock.calls.length

    await w.find('[data-delete-skill="code-review"]').trigger('click')
    const confirm = new DOMWrapper(document.querySelector('[data-testid="skill-delete-confirm"]')!)
    await confirm.trigger('click')
    await flushPromises()

    expect(deleteSkillMock).toHaveBeenCalledWith('sk-3')
    expect(listSkillLibraryMock.mock.calls.length).toBeGreaterThan(listCallsBefore)
    expect(listAgentSkillsMock.mock.calls.length).toBeGreaterThan(installedCallsBefore)
    expect(document.querySelector('[data-testid="skill-delete-modal"]')).toBeNull()
  })
})
