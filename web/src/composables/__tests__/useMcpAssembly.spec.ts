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

    updateAgentSettings: vi.fn(),

  }
})

import { updateAgentSettings } from '@/api/client'
import { useMcpAssembly } from '../useMcpAssembly'

const updateMock = vi.mocked(updateAgentSettings)

const agent = ref<{ id: string; name: string } | null>({ id: 'a1', name: 'Diana' })
const mcpServices = ref<string[]>(['github'])
const allowAll = ref(false)
const t = (key: string, params?: Record<string, unknown>) =>
  params ? key + ':' + JSON.stringify(params) : key

beforeEach(() => {
  setActivePinia(createPinia())
  vi.clearAllMocks()
  agent.value = { id: 'a1', name: 'Diana' }
  mcpServices.value = ['github']
  allowAll.value = false
})

describe('useMcpAssembly', () => {
  it('attachService：乐观追加 + settings PUT 携带全量 mcp_services + allow_all', async () => {
    updateMock.mockResolvedValue({} as never)
    const { attachService } = useMcpAssembly(agent, mcpServices, allowAll, t)

    await attachService('hub')
    expect(mcpServices.value).toEqual(['github', 'hub'])
    expect(updateMock).toHaveBeenCalledWith('a1', expect.objectContaining({
      mcp_services: ['github', 'hub'],
      allow_all_mcp: false,
    }))
  })

  it('attachService 失败：整组快照回滚', async () => {
    updateMock.mockRejectedValue(new Error('boom'))
    const { attachService } = useMcpAssembly(agent, mcpServices, allowAll, t)
    await attachService('hub')
    expect(mcpServices.value).toEqual(['github'])
  })

  it('attachService 重复：info toast 不发请求', async () => {
    const { attachService } = useMcpAssembly(agent, mcpServices, allowAll, t)
    await attachService('github')
    expect(updateMock).not.toHaveBeenCalled()
    expect(mcpServices.value).toEqual(['github'])
  })

  it('detachService：移除并 PUT；失败回滚', async () => {
    updateMock.mockResolvedValue({} as never)
    const { detachService } = useMcpAssembly(agent, mcpServices, allowAll, t)
    await detachService('github')
    expect(mcpServices.value).toEqual([])
    expect(updateMock).toHaveBeenCalledWith('a1', expect.objectContaining({ mcp_services: [] }))

    updateMock.mockRejectedValue(new Error('x'))
    await detachService('github')
    expect(mcpServices.value).toEqual([])
  })

  it('setAllowAll：乐观切换 + PUT allow_all_mcp；失败回滚', async () => {
    updateMock.mockResolvedValue({} as never)
    const { setAllowAll } = useMcpAssembly(agent, mcpServices, allowAll, t)

    await setAllowAll(true)
    expect(allowAll.value).toBe(true)
    expect(updateMock).toHaveBeenCalledWith('a1', expect.objectContaining({ allow_all_mcp: true }))

    updateMock.mockRejectedValue(new Error('y'))
    await setAllowAll(false)
    expect(allowAll.value).toBe(true) // failed toggle must roll back
  })

  it('agent 为 null 时全部 no-op', async () => {
    agent.value = null
    const { attachService, detachService, setAllowAll } = useMcpAssembly(agent, mcpServices, allowAll, t)
    await attachService('hub')
    await detachService('github')
    await setAllowAll(true)
    expect(updateMock).not.toHaveBeenCalled()
  })

  // DSN_47 T34 (AC-1): the persist payload's key set is EXACTLY
  // ['mcp_services', 'allow_all_mcp'] — one assertion locking both "only
  // contains" and "contains nothing else" (slice invariant of
  // useMcpAssembly.ts persist).
  it('persist payload 的键集合恰等于 [mcp_services, allow_all_mcp]', async () => {
    updateMock.mockResolvedValue({} as never)
    const { attachService } = useMcpAssembly(agent, mcpServices, allowAll, t)
    await attachService('hub')
    expect(updateMock).toHaveBeenCalledTimes(1)
    const payload = updateMock.mock.calls[0]![1] as Record<string, unknown>
    expect(Object.keys(payload).sort()).toEqual(['allow_all_mcp', 'mcp_services'])
  })
})
