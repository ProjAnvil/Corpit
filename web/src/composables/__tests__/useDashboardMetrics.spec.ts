import { describe, it, expect } from 'vitest'
import {
  computeStatusDistribution,
  computeLevelDistribution,
  computeDeptDistribution,
  computeRoomTypeDistribution,
  computeActiveAgentCount,
  computeRecentActivity,
  daysSince,
  type StatusSlice,
  type DistributionSlice,
} from '../useDashboardMetrics'
import type { Agent, Department, Room } from '@/types'

// --- Fixtures ----------------------------------------------------------------

function agent(partial: Partial<Agent>): Agent {
  return {
    id: 'a1',
    name: 'A',
    role: 'engineer',
    level: 'IC',
    dept_id: '',
    provider: '',
    model: '',
    status: 'idle',
    created_at: '',
    ...partial,
  }
}

function dept(partial: Partial<Department>): Department {
  return {
    id: 'd1',
    name: 'Engineering',
    created_at: '',
    ...partial,
  }
}

function room(partial: Partial<Room>): Room {
  return {
    id: 'r1',
    name: 'Room',
    room_type: 'group',
    phase: 'discussion',
    status: 'active',
    created_by: 'user',
    created_at: '',
    orchestration_mode: 'freeform',
    ...partial,
  }
}

// --- computeStatusDistribution -----------------------------------------------

describe('computeStatusDistribution', () => {
  it('returns empty slices and zero total for empty agent list', () => {
    const result = computeStatusDistribution([])
    expect(result.total).toBe(0)
    expect(result.slices).toEqual([])
  })

  it('groups agents by the three known statuses', () => {
    const agents = [
      agent({ id: '1', status: 'idle' }),
      agent({ id: '2', status: 'idle' }),
      agent({ id: '3', status: 'thinking' }),
      agent({ id: '4', status: 'speaking' }),
    ]
    const result = computeStatusDistribution(agents)
    expect(result.total).toBe(4)
    const byKey = Object.fromEntries(result.slices.map((s) => [s.key, s]))
    expect(byKey.idle?.count).toBe(2)
    expect(byKey.thinking?.count).toBe(1)
    expect(byKey.speaking?.count).toBe(1)
    expect(result.slices.find((s) => s.key === 'other')).toBeUndefined()
  })

  it('collapses unknown statuses into the "other" bucket', () => {
    const agents = [
      agent({ id: '1', status: 'idle' }),
      agent({ id: '2', status: 'working' }),
      agent({ id: '3', status: 'reporting' }),
      agent({ id: '4', status: '' }),
      agent({ id: '5', status: 'offline' }),
    ]
    const result = computeStatusDistribution(agents)
    const other = result.slices.find((s) => s.key === 'other')
    expect(other?.count).toBe(4)
    expect(result.total).toBe(5)
  })

  it('emits idle/thinking/speaking slices even when count is zero for stable legend', () => {
    const agents = [agent({ id: '1', status: 'thinking' })]
    const result = computeStatusDistribution(agents)
    const keys = result.slices.map((s) => s.key)
    expect(keys).toContain('idle')
    expect(keys).toContain('thinking')
    expect(keys).toContain('speaking')
  })

  it('omits the "other" slice when no unknown statuses exist', () => {
    const agents = [agent({ id: '1', status: 'idle' })]
    const result = computeStatusDistribution(agents)
    expect(result.slices.find((s) => s.key === 'other')).toBeUndefined()
  })

  it('computes fraction relative to total', () => {
    const agents = [
      agent({ id: '1', status: 'idle' }),
      agent({ id: '2', status: 'idle' }),
      agent({ id: '3', status: 'idle' }),
      agent({ id: '4', status: 'thinking' }),
    ]
    const result = computeStatusDistribution(agents)
    const idle = result.slices.find((s) => s.key === 'idle')!
    expect(idle.fraction).toBeCloseTo(0.75)
    const thinking = result.slices.find((s) => s.key === 'thinking')!
    expect(thinking.fraction).toBeCloseTo(0.25)
  })

  it('handles zero-total fraction gracefully (no NaN)', () => {
    const result = computeStatusDistribution([])
    for (const s of result.slices) {
      expect(Number.isNaN(s.fraction)).toBe(false)
    }
  })
})

// --- computeLevelDistribution ------------------------------------------------

describe('computeLevelDistribution', () => {
  it('returns empty for no agents', () => {
    expect(computeLevelDistribution([])).toEqual([])
  })

  it('groups agents by level in canonical hierarchy order', () => {
    const agents = [
      agent({ id: '1', level: 'IC' }),
      agent({ id: '2', level: 'CEO' }),
      agent({ id: '3', level: 'IC' }),
      agent({ id: '4', level: 'VP' }),
      agent({ id: '5', level: 'Manager' }),
    ]
    const result = computeLevelDistribution(agents)
    expect(result.map((s) => s.key)).toEqual(['CEO', 'VP', 'Manager', 'IC'])
    expect(result.map((s) => s.count)).toEqual([1, 1, 1, 2])
  })

  it('omits levels with zero count', () => {
    const agents = [
      agent({ id: '1', level: 'IC' }),
      agent({ id: '2', level: 'IC' }),
    ]
    const result = computeLevelDistribution(agents)
    expect(result.map((s) => s.key)).toEqual(['IC'])
  })

  it('places unknown levels after known ones', () => {
    const agents = [
      agent({ id: '1', level: 'IC' }),
      agent({ id: '2', level: 'Custom' }),
    ]
    const result = computeLevelDistribution(agents)
    expect(result.map((s) => s.key)).toEqual(['IC', 'Custom'])
  })

  it('computes fraction against total', () => {
    const agents = [
      agent({ id: '1', level: 'IC' }),
      agent({ id: '2', level: 'IC' }),
      agent({ id: '3', level: 'CEO' }),
    ]
    const result = computeLevelDistribution(agents)
    const ic = result.find((s) => s.key === 'IC')!
    expect(ic.fraction).toBeCloseTo(2 / 3)
  })
})

// --- computeDeptDistribution -------------------------------------------------

describe('computeDeptDistribution', () => {
  it('returns empty for no agents', () => {
    expect(computeDeptDistribution([], [])).toEqual([])
  })

  it('groups agents by department and resolves names', () => {
    const agents = [
      agent({ id: '1', dept_id: 'd1' }),
      agent({ id: '2', dept_id: 'd1' }),
      agent({ id: '3', dept_id: 'd2' }),
    ]
    const departments = [
      dept({ id: 'd1', name: 'Engineering' }),
      dept({ id: 'd2', name: 'Product' }),
    ]
    const result = computeDeptDistribution(agents, departments)
    expect(result.length).toBe(2)
    const eng = result.find((s) => s.key === 'd1')!
    expect(eng.label).toBe('Engineering')
    expect(eng.count).toBe(2)
  })

  it('puts agents with empty dept_id into an "unassigned" bucket', () => {
    const agents = [
      agent({ id: '1', dept_id: '' }),
      agent({ id: '2', dept_id: 'd1' }),
    ]
    const departments = [dept({ id: 'd1', name: 'Eng' })]
    const result = computeDeptDistribution(agents, departments)
    const unassigned = result.find((s) => s.key === '__unassigned__')!
    expect(unassigned.count).toBe(1)
  })

  it('falls back to dept id when department name is missing', () => {
    const agents = [agent({ id: '1', dept_id: 'orphan' })]
    const result = computeDeptDistribution(agents, [])
    const slice = result.find((s) => s.key === 'orphan')!
    expect(slice.label).toBe('orphan')
  })

  it('sorts departments by descending count', () => {
    const agents = [
      agent({ id: '1', dept_id: 'd1' }),
      agent({ id: '2', dept_id: 'd1' }),
      agent({ id: '3', dept_id: 'd1' }),
      agent({ id: '4', dept_id: 'd2' }),
      agent({ id: '5', dept_id: 'd2' }),
      agent({ id: '6', dept_id: 'd3' }),
    ]
    const departments = [
      dept({ id: 'd1', name: 'A' }),
      dept({ id: 'd2', name: 'B' }),
      dept({ id: 'd3', name: 'C' }),
    ]
    const result = computeDeptDistribution(agents, departments)
    expect(result.map((s) => s.count)).toEqual([3, 2, 1])
  })
})

// --- computeRoomTypeDistribution ---------------------------------------------

describe('computeRoomTypeDistribution', () => {
  it('counts group vs direct rooms', () => {
    const rooms = [
      room({ id: '1', room_type: 'group' }),
      room({ id: '2', room_type: 'group' }),
      room({ id: '3', room_type: 'direct' }),
    ]
    const result = computeRoomTypeDistribution(rooms)
    expect(result.group).toBe(2)
    expect(result.direct).toBe(1)
    expect(result.total).toBe(3)
  })

  it('returns zeros for empty room list', () => {
    const result = computeRoomTypeDistribution([])
    expect(result.group).toBe(0)
    expect(result.direct).toBe(0)
    expect(result.total).toBe(0)
  })
})

// --- computeActiveAgentCount -------------------------------------------------

describe('computeActiveAgentCount', () => {
  it('counts agents whose status is not idle', () => {
    const agents = [
      agent({ id: '1', status: 'idle' }),
      agent({ id: '2', status: 'thinking' }),
      agent({ id: '3', status: 'speaking' }),
      agent({ id: '4', status: 'working' }),
    ]
    expect(computeActiveAgentCount(agents)).toBe(3)
  })

  it('returns zero when all idle', () => {
    const agents = [agent({ id: '1', status: 'idle' })]
    expect(computeActiveAgentCount(agents)).toBe(0)
  })

  it('returns zero for empty list', () => {
    expect(computeActiveAgentCount([])).toBe(0)
  })

  it('treats unknown status as active (not idle)', () => {
    const agents = [agent({ id: '1', status: '' })]
    expect(computeActiveAgentCount(agents)).toBe(1)
  })
})

// --- computeRecentActivity ---------------------------------------------------

describe('computeRecentActivity', () => {
  it('returns null when lastMessages map is empty', () => {
    expect(computeRecentActivity(new Map())).toBeNull()
  })

  it('returns the most recent created_at across rooms', () => {
    const map = new Map([
      ['r1', { content: 'a', sender_id: 's1', created_at: '2026-01-01T10:00:00Z' }],
      ['r2', { content: 'b', sender_id: 's2', created_at: '2026-01-01T12:00:00Z' }],
      ['r3', { content: 'c', sender_id: 's3', created_at: '2026-01-01T08:00:00Z' }],
    ])
    const result = computeRecentActivity(map)!
    expect(result.toISOString()).toBe('2026-01-01T12:00:00.000Z')
  })

  it('skips entries with invalid timestamps', () => {
    const map = new Map([
      ['r1', { content: 'a', sender_id: 's1', created_at: 'not-a-date' }],
      ['r2', { content: 'b', sender_id: 's2', created_at: '2026-01-01T12:00:00Z' }],
    ])
    const result = computeRecentActivity(map)!
    expect(result.toISOString()).toBe('2026-01-01T12:00:00.000Z')
  })
})

// --- daysSince ---------------------------------------------------------------

describe('daysSince', () => {
  it('returns 0 for today', () => {
    const now = new Date().toISOString()
    expect(daysSince(now)).toBe(0)
  })

  it('returns whole days, floored', () => {
    // 47.5 days ago
    const past = new Date(Date.now() - 47.5 * 86_400_000).toISOString()
    expect(daysSince(past)).toBe(47)
  })

  it('returns 0 for future dates (no negative)', () => {
    const future = new Date(Date.now() + 7 * 86_400_000).toISOString()
    expect(daysSince(future)).toBe(0)
  })

  it('returns 0 for empty input', () => {
    expect(daysSince('')).toBe(0)
  })
})

// --- Type sanity checks ------------------------------------------------------

describe('types', () => {
  it('StatusSlice has the expected shape', () => {
    const s: StatusSlice = { key: 'idle', label: 'Idle', count: 1, fraction: 0.5, colorClass: 'stroke-success' }
    expect(s.count).toBe(1)
  })

  it('DistributionSlice has the expected shape', () => {
    const s: DistributionSlice = { key: 'IC', label: 'IC', count: 1, fraction: 0.5 }
    expect(s.count).toBe(1)
  })
})
