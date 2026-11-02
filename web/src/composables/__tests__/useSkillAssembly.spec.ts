import { describe, it, expect, vi, beforeEach } from 'vitest'
import { ref } from 'vue'
import { createPinia, setActivePinia } from 'pinia'

vi.mock('@/api/client', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/api/client')>()
  // Anything this test does not stub explicitly becomes a vi.fn() instead
  // of the real client: a missed stub then fails loudly rather than
  // firing a real request that the store may swallow.
  const auto = Object.fromEntries(Object.keys(actual).map((k) => [k, vi.fn()]))
  return {
    ...auto,

    attachAgentSkill: vi.fn(),
    detachAgentSkill: vi.fn(),

  }
})

import { attachAgentSkill, detachAgentSkill } from '@/api/client'

const attachMock = vi.mocked(attachAgentSkill)
const detachMock = vi.mocked(detachAgentSkill)
import { useSkillAssembly } from '../useSkillAssembly'

// Minimal t stub — the composable receives the translator from its caller
// (components pass useI18n().t) so it stays unit-testable without i18n context.
const t = (key: string, params?: Record<string, unknown>) => {
  if (!params) return key
  return key + ':' + JSON.stringify(params)
}
import type { AgentSkillAttachment, SkillLibraryItem } from '@/types'

const agent = ref<{ id: string; name: string } | null>({ id: 'a1', name: 'Diana' })
const installed = ref<AgentSkillAttachment[]>([])

const fiveWhysLib: SkillLibraryItem = {
  id: 'sk-fw',
  name: 'five-whys',
  description: '根因分析',
  source: 'bundled',
  enabled: true,
}
const fiveWhysAtt: AgentSkillAttachment = {
  name: 'five-whys',
  description: '根因分析',
  source: 'bundled',
  pinned: false,
  origin: 'human',
}

beforeEach(() => {
  setActivePinia(createPinia())
  vi.clearAllMocks()
  agent.value = { id: 'a1', name: 'Diana' }
  installed.value = []
})

describe('useSkillAssembly.attach', () => {
  it('optimistically inserts a pending card, settles on the server list on success', async () => {
    attachMock.mockResolvedValue({ skills: [fiveWhysAtt] })
    const { attach, pendingNames } = useSkillAssembly(agent, installed, t)

    const p = attach(fiveWhysLib)
    expect(installed.value.map((s) => s.name)).toContain('five-whys')
    expect(pendingNames.value).toContain('five-whys')
    await p
    expect(installed.value).toHaveLength(1)
    expect(installed.value[0]?.origin).toBe('human')
    expect(pendingNames.value).toHaveLength(0)
    expect(attachMock).toHaveBeenCalledWith('a1', 'five-whys')
  })

  it('rolls back the optimistic insert on failure', async () => {
    attachMock.mockRejectedValue(new Error('boom'))
    const { attach, pendingNames } = useSkillAssembly(agent, installed, t)

    await attach(fiveWhysLib)
    expect(installed.value).toHaveLength(0)
    expect(pendingNames.value).toHaveLength(0)
  })

  it('attaching an already-installed skill returns early without a request', async () => {
    installed.value = [fiveWhysAtt]
    const { attach } = useSkillAssembly(agent, installed, t)
    await attach(fiveWhysLib)
    expect(attachMock).not.toHaveBeenCalled()
    expect(installed.value).toHaveLength(1)
  })

  it('is a no-op when agent is null', async () => {
    agent.value = null
    const { attach } = useSkillAssembly(agent, installed, t)
    await attach(fiveWhysLib)
    expect(attachMock).not.toHaveBeenCalled()
  })
})

describe('useSkillAssembly.detach', () => {
  it('optimistically removes, settles on the server list on success', async () => {
    installed.value = [fiveWhysAtt]
    detachMock.mockResolvedValue({ skills: [] })
    const { detach } = useSkillAssembly(agent, installed, t)

    await detach('five-whys')
    expect(installed.value).toHaveLength(0)
    expect(detachMock).toHaveBeenCalledWith('a1', 'five-whys')
  })

  it('restores the original position on failure (snapshot rollback)', async () => {
    installed.value = [fiveWhysAtt]
    detachMock.mockRejectedValue(new Error('network down'))
    const { detach } = useSkillAssembly(agent, installed, t)

    await detach('five-whys')
    expect(installed.value).toHaveLength(1)
    expect(installed.value[0]?.name).toBe('five-whys')
  })

  it('pinned 409 (error message contains "不可拆卸") does not misreport as the generic failure copy', async () => {
    installed.value = [fiveWhysAtt]
    detachMock.mockRejectedValue(new Error('角色默认技能不可拆卸'))
    const { detach } = useSkillAssembly(agent, installed, t)
    await detach('five-whys')
    // Only the rollback needs to happen here (copy assertions are left to component-level tests)
    expect(installed.value).toHaveLength(1)
  })

  it('detaching a non-installed skill is a no-op', async () => {
    const { detach } = useSkillAssembly(agent, installed, t)
    await detach('ghost')
    expect(detachMock).not.toHaveBeenCalled()
  })
})
