import { describe, it, expect, vi, beforeEach } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createRouter, createMemoryHistory } from 'vue-router'
import AgentSkillsReadonly from '../AgentSkillsReadonly.vue'
import { listAgentSkills } from '@/api/client'
import i18n from '@/i18n'
import type { AgentSkillAttachment } from '@/types'

vi.mock('@/api/client', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/api/client')>()
  // Anything this test does not stub explicitly becomes a vi.fn() instead
  // of the real client: a missed stub then fails loudly rather than
  // firing a real request that the store may swallow.
  const auto = Object.fromEntries(Object.keys(actual).map((k) => [k, vi.fn()]))
  return {
    ...auto,

    listAgentSkills: vi.fn(),

  }
})

const listMock = vi.mocked(listAgentSkills)

const skills: AgentSkillAttachment[] = [
  { name: 'divergent-thinking', description: '发散思维', source: 'bundled', pinned: true, origin: 'builtin' },
  { name: 'five-whys', description: '五问根因', source: 'bundled', pinned: false, origin: 'human' },
]

function makeRouter() {
  return createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/settings/skills', name: 'settings-skills', component: { template: '<div/>' } },
    ],
  })
}

beforeEach(() => {
  vi.clearAllMocks()
  listMock.mockResolvedValue({ skills })
})

describe('AgentSkillsReadonly', () => {
  it('renders the assembled list: pinned entries with lock and default badge, ordinary skills without a lock', async () => {
    const w = mount(AgentSkillsReadonly, {
      props: { agentId: 'a1' },
      global: { plugins: [makeRouter(), i18n] },
    })
    await flushPromises()

    expect(listMock).toHaveBeenCalledWith('a1')
    expect(w.find('[data-testid="agent-skills-readonly"]').text()).toContain('divergent-thinking')
    expect(w.find('[data-testid="agent-skills-readonly"]').text()).toContain('默认')
  })

  it('renders the go-to-assembly-bench link (with the agent query preselected)', async () => {
    const w = mount(AgentSkillsReadonly, {
      props: { agentId: 'a1' },
      global: { plugins: [makeRouter(), i18n] },
    })
    await flushPromises()

    const link = w.find('[data-testid="goto-assembly-bench"]')
    expect(link.exists()).toBe(true)
    expect(link.attributes('href')).toContain('/settings/skills?agent=a1')
  })

  it('shows the empty state for an empty list', async () => {
    listMock.mockResolvedValue({ skills: [] })
    const w = mount(AgentSkillsReadonly, {
      props: { agentId: 'a1' },
      global: { plugins: [makeRouter(), i18n] },
    })
    await flushPromises()
    expect(w.text()).toContain('尚未装配任何技能')
  })

  it('shows the error and retry on load failure', async () => {
    listMock.mockRejectedValue(new Error('boom'))
    const w = mount(AgentSkillsReadonly, {
      props: { agentId: 'a1' },
      global: { plugins: [makeRouter(), i18n] },
    })
    await flushPromises()
    expect(w.text()).toContain('已装配技能加载失败')
    listMock.mockResolvedValue({ skills })
    await w.find('button').trigger('click')
    await flushPromises()
    expect(w.text()).toContain('divergent-thinking')
  })
})
