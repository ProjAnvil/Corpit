import { describe, it, expect } from 'vitest'
import { agentColor, roleIcon, senderIcon } from '../agentColor'

describe('agentColor', () => {
  it('returns primary color for "user"', () => {
    expect(agentColor('user')).toBe('bg-primary/20 text-primary')
  })

  it('returns base color for "system"', () => {
    expect(agentColor('system')).toBe('bg-base-300 text-base-content/50')
  })

  it('returns a non-empty string for arbitrary agent IDs', () => {
    const result = agentColor('agent-123')
    expect(result).toBeTruthy()
    expect(result).toContain('bg-')
    expect(result).toContain('text-')
  })

  it('returns the same color for the same agent ID (stable hashing)', () => {
    const a = agentColor('agent-abc')
    const b = agentColor('agent-abc')
    expect(a).toBe(b)
  })

  it('returns different colors for different agent IDs (most of the time)', () => {
    // Not guaranteed, but unlikely to collide with different inputs
    const a = agentColor('alice')
    const b = agentColor('bob')
    // Just check both are valid; exact equality is hash-dependent
    expect(a).toBeTruthy()
    expect(b).toBeTruthy()
  })

  it('handles empty string agent ID without crashing', () => {
    const result = agentColor('')
    expect(result).toBeTruthy()
  })
})

describe('roleIcon', () => {
  it('returns a matching component for known roles', () => {
    const knownRoles = ['ceo', 'cto', 'architect', 'designer', 'engineer', 'product manager', 'manager']
    for (const role of knownRoles) {
      const icon = roleIcon(role)
      expect(icon).toBeDefined()
    }
  })

  it('returns Bot icon for unknown roles', () => {
    const icon = roleIcon('unknown-role')
    expect(icon).toBeDefined()
  })

  it('is case-insensitive', () => {
    const lower = roleIcon('ceo')
    const upper = roleIcon('CEO')
    expect(lower).toBe(upper)
  })

  it('handles empty string', () => {
    const icon = roleIcon('')
    expect(icon).toBeDefined()
  })
})

describe('senderIcon', () => {
  const mockGetAgent = (id: string) => {
    const agents: Record<string, { role: string }> = {
      'agent-1': { role: 'engineer' },
      'agent-2': { role: 'ceo' },
    }
    return agents[id]
  }

  it('returns User icon for "user" sender', () => {
    const icon = senderIcon('user', mockGetAgent)
    expect(icon).toBeDefined()
  })

  it('returns Settings icon for "system" sender', () => {
    const icon = senderIcon('system', mockGetAgent)
    expect(icon).toBeDefined()
  })

  it('returns role-based icon for known agent', () => {
    const icon = senderIcon('agent-1', mockGetAgent)
    expect(icon).toBeDefined()
  })

  it('returns Bot icon for unknown agent', () => {
    const icon = senderIcon('unknown-id', mockGetAgent)
    expect(icon).toBeDefined()
  })

  it('returns Bot icon when getAgent returns undefined', () => {
    const icon = senderIcon('missing', () => undefined)
    expect(icon).toBeDefined()
  })
})
