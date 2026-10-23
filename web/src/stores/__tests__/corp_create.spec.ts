import { describe, it, expect, vi, beforeEach } from 'vitest'
import { setActivePinia, createPinia } from 'pinia'
import { useCorpStore } from '../corp'

// Mock the API client — includes the corp-template additions the store now uses.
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
    createCorp: vi.fn(),
    switchCorp: vi.fn(),

  }
})

import { listAgents, listDepartments, createCorp, switchCorp } from '@/api/client'

const mockCreateCorp = vi.mocked(createCorp)
const mockSwitchCorp = vi.mocked(switchCorp)
const mockListAgents = vi.mocked(listAgents)
const mockListDepartments = vi.mocked(listDepartments)

const CURRENT_CORP = { id: 'c1', name: '旧公司', mission: '', status: 'running', created_at: '' }
const NEW_CORP = { id: 'c2', name: '新公司', mission: 'm', status: 'running', created_at: '' }

describe('useCorpStore — createCorp / switchCorp', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
  })

  describe('createCorp', () => {
    it('returns the new corp and leaves error empty', async () => {
      mockCreateCorp.mockResolvedValue(NEW_CORP)
      const store = useCorpStore()

      const corp = await store.createCorp('新公司', 'm', 'game-studio')

      expect(corp).toEqual(NEW_CORP)
      expect(store.error).toBeNull()
      expect(mockCreateCorp).toHaveBeenCalledWith({
        name: '新公司',
        mission: 'm',
        template_id: 'game-studio',
      })
    })

    it('does not touch corp.value — switching is the caller\'s decision', async () => {
      mockCreateCorp.mockResolvedValue(NEW_CORP)
      const store = useCorpStore()
      store.corp = { ...CURRENT_CORP }

      await store.createCorp('新公司', 'm')

      expect(store.corp!.id).toBe('c1')
    })

    it('sets error and rethrows on failure', async () => {
      mockCreateCorp.mockRejectedValue(new Error('公司名称已被占用'))
      const store = useCorpStore()

      await expect(store.createCorp('新公司', 'm')).rejects.toThrow('公司名称已被占用')
      expect(store.error).toBe('公司名称已被占用')
    })
  })

  describe('switchCorp', () => {
    it('sets the returned corp as active and refetches agents + departments', async () => {
      mockSwitchCorp.mockResolvedValue(NEW_CORP)
      mockListAgents.mockResolvedValue({
        items: [
          { id: 'a1', name: 'Alice', role: 'ceo', level: '', dept_id: '', provider: '', model: '', status: 'idle', created_at: '' },
        ],
        has_more: false,
      })
      mockListDepartments.mockResolvedValue({ departments: [{ id: 'd1', name: 'Engineering', created_at: '' }] })

      const store = useCorpStore()
      store.corp = { ...CURRENT_CORP }

      const corp = await store.switchCorp('c2')

      expect(corp).toEqual(NEW_CORP)
      expect(store.corp).toEqual(NEW_CORP)
      expect(store.error).toBeNull()

      expect(mockSwitchCorp).toHaveBeenCalledWith('c2')
      expect(mockListAgents).toHaveBeenCalledOnce()
      expect(mockListDepartments).toHaveBeenCalledOnce()
      expect(store.agents.map((a) => a.id)).toEqual(['a1'])
      expect(store.departments).toEqual([{ id: 'd1', name: 'Engineering', created_at: '' }])
    })

    it('sets error and rethrows on failure, keeping the old corp active', async () => {
      mockSwitchCorp.mockRejectedValue(new Error('corp not found'))
      const store = useCorpStore()
      store.corp = { ...CURRENT_CORP }

      await expect(store.switchCorp('missing')).rejects.toThrow('corp not found')
      expect(store.error).toBe('corp not found')
      expect(store.corp!.id).toBe('c1')
    })

    it('is not a success when the switch lands but the org tree cannot be loaded', async () => {
      mockSwitchCorp.mockResolvedValue(NEW_CORP)
      mockListAgents.mockRejectedValue(new Error('agents unavailable'))
      mockListDepartments.mockResolvedValue({
        departments: [{ id: 'd-new', name: 'Engineering', created_at: '' }],
      })

      const store = useCorpStore()
      store.corp = { ...CURRENT_CORP }
      store.agents = [
        { id: 'a-old', name: '旧公司的人', role: 'ceo', level: '', dept_id: '', provider: '', model: '', status: 'idle', created_at: '' },
      ]
      store.departments = [{ id: 'd-old', name: '旧部门', created_at: '' }]

      await expect(store.switchCorp('c2')).rejects.toThrow('agents unavailable')

      // The switch itself did happen — but the UI must not pretend it worked:
      // the previous corp's org tree is dropped so it cannot be shown as the
      // new corp's, and the failure is reported through error + a rejection.
      expect(store.corp!.id).toBe('c2')
      expect(store.agents).toEqual([])
      expect(store.departments).toEqual([])
      expect(store.error).toBe('agents unavailable')
    })
  })
})
