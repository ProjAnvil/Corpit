import { describe, it, expect, vi, beforeEach } from 'vitest'
import { setActivePinia, createPinia } from 'pinia'
import { useCorpStore } from '../corp'

// Mock the API client
vi.mock('@/api/client', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/api/client')>()
  // Anything this test does not stub explicitly becomes a vi.fn() instead
  // of the real client: a missed stub then fails loudly rather than
  // firing a real request that the store may swallow.
  const auto = Object.fromEntries(Object.keys(actual).map((k) => [k, vi.fn()]))
  return {
    ...auto,

    getCorp: vi.fn(),
    listAgents: vi.fn(),
    listDepartments: vi.fn(),
    pauseCorp: vi.fn(),
    resumeCorp: vi.fn(),

  }
})

import { getCorp, listAgents, listDepartments, pauseCorp, resumeCorp } from '@/api/client'

const mockGetCorp = vi.mocked(getCorp)
const mockListAgents = vi.mocked(listAgents)
const mockListDepartments = vi.mocked(listDepartments)
const mockPauseCorp = vi.mocked(pauseCorp)
const mockResumeCorp = vi.mocked(resumeCorp)

describe('useCorpStore', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
  })

  describe('initial state', () => {
    it('starts with null corp, empty agents, no loading', () => {
      const store = useCorpStore()
      expect(store.corp).toBeNull()
      expect(store.agents).toEqual([])
      expect(store.departments).toEqual([])
      expect(store.loading).toBe(false)
      expect(store.error).toBeNull()
    })
  })

  describe('fetchCorp', () => {
    it('sets corp on success', async () => {
      const corp = { id: 'c1', name: 'Test Corp', mission: 'm', status: 'running', created_at: '' }
      mockGetCorp.mockResolvedValue(corp)
      const store = useCorpStore()
      await store.fetchCorp()
      expect(store.corp).toEqual(corp)
      expect(store.error).toBeNull()
    })

    it('sets error on failure', async () => {
      mockGetCorp.mockRejectedValue(new Error('network error'))
      const store = useCorpStore()
      await store.fetchCorp()
      expect(store.corp).toBeNull()
      expect(store.error).toBe('network error')
    })
  })

  describe('fetchAgents', () => {
    it('sets agents on success', async () => {
      const agents = [
        { id: 'a1', name: 'Alice', role: 'engineer', level: '', dept_id: '', provider: '', model: '', status: 'idle', created_at: '' },
      ]
      mockListAgents.mockResolvedValue({ items: agents, has_more: false })
      const store = useCorpStore()
      await store.fetchAgents()
      expect(store.agents).toEqual(agents)
    })

    it('handles null items gracefully', async () => {
      mockListAgents.mockResolvedValue({ items: [], has_more: false })
      const store = useCorpStore()
      await store.fetchAgents()
      expect(store.agents).toEqual([])
    })

    it('sets error on failure', async () => {
      mockListAgents.mockRejectedValue(new Error('api down'))
      const store = useCorpStore()
      await store.fetchAgents()
      expect(store.error).toBe('api down')
    })
  })

  describe('fetchDepartments', () => {
    it('sets departments on success', async () => {
      const depts = [{ id: 'd1', name: 'Engineering', created_at: '' }]
      mockListDepartments.mockResolvedValue({ departments: depts })
      const store = useCorpStore()
      await store.fetchDepartments()
      expect(store.departments).toEqual(depts)
    })

    it('sets error on failure', async () => {
      mockListDepartments.mockRejectedValue(new Error('fail'))
      const store = useCorpStore()
      await store.fetchDepartments()
      expect(store.error).toBe('fail')
    })
  })

  describe('loadAll', () => {
    it('calls all three fetch functions in parallel', async () => {
      mockGetCorp.mockResolvedValue({ id: 'c1', name: 'C', mission: '', status: 'running', created_at: '' })
      mockListAgents.mockResolvedValue({ items: [], has_more: false })
      mockListDepartments.mockResolvedValue({ departments: [] })

      const store = useCorpStore()
      await store.loadAll()

      expect(mockGetCorp).toHaveBeenCalledOnce()
      expect(mockListAgents).toHaveBeenCalledOnce()
      expect(mockListDepartments).toHaveBeenCalledOnce()
      expect(store.loading).toBe(false)
    })

    it('sets loading during fetch', async () => {
      let resolve!: () => void
      mockGetCorp.mockReturnValue(new Promise((r) => { resolve = () => r({ id: 'c1', name: '', mission: '', status: '', created_at: '' }) }))
      mockListAgents.mockResolvedValue({ items: [], has_more: false })
      mockListDepartments.mockResolvedValue({ departments: [] })

      const store = useCorpStore()
      const p = store.loadAll()
      expect(store.loading).toBe(true)
      resolve()
      await p
      expect(store.loading).toBe(false)
    })
  })

  describe('pause / resume', () => {
    it('pauses the corp', async () => {
      mockPauseCorp.mockResolvedValue(undefined)
      const store = useCorpStore()
      store.corp = { id: 'c1', name: 'C', mission: '', status: 'running', created_at: '' }

      await store.pause()
      expect(mockPauseCorp).toHaveBeenCalled()
      expect(store.corp!.status).toBe('paused')
    })

    it('resumes the corp', async () => {
      mockResumeCorp.mockResolvedValue(undefined)
      const store = useCorpStore()
      store.corp = { id: 'c1', name: 'C', mission: '', status: 'paused', created_at: '' }

      await store.resume()
      expect(mockResumeCorp).toHaveBeenCalled()
      expect(store.corp!.status).toBe('running')
    })

    it('does nothing to corp when corp is null', async () => {
      mockPauseCorp.mockResolvedValue(undefined)
      const store = useCorpStore()
      await store.pause()
      expect(store.corp).toBeNull()
    })
  })

  describe('getAgent', () => {
    it('returns the agent by id', () => {
      const store = useCorpStore()
      store.agents = [
        { id: 'a1', name: 'Alice', role: 'engineer', level: '', dept_id: '', provider: '', model: '', status: 'idle', created_at: '' },
        { id: 'a2', name: 'Bob', role: 'ceo', level: '', dept_id: '', provider: '', model: '', status: 'idle', created_at: '' },
      ]
      expect(store.getAgent('a1')?.name).toBe('Alice')
      expect(store.getAgent('a2')?.role).toBe('ceo')
    })

    it('returns undefined for unknown id', () => {
      const store = useCorpStore()
      store.agents = []
      expect(store.getAgent('nonexistent')).toBeUndefined()
    })
  })

  describe('agentName', () => {
    it('returns "user" for user sender', () => {
      const store = useCorpStore()
      expect(store.agentName('user')).toBe('user')
    })

    it('returns "system" for system sender', () => {
      const store = useCorpStore()
      expect(store.agentName('system')).toBe('system')
    })

    it('returns agent name when found', () => {
      const store = useCorpStore()
      store.agents = [
        { id: 'a1', name: 'Alice', role: 'engineer', level: '', dept_id: '', provider: '', model: '', status: 'idle', created_at: '' },
      ]
      expect(store.agentName('a1')).toBe('Alice')
    })

    it('returns truncated id when agent not found', () => {
      const store = useCorpStore()
      store.agents = []
      expect(store.agentName('abcdef1234567890')).toBe('abcdef12')
    })

    it('returns truncated id for short unknown id', () => {
      const store = useCorpStore()
      store.agents = []
      expect(store.agentName('abc')).toBe('abc')
    })
  })
})
