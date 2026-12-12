import { describe, it, expect } from 'vitest'
import {
  isServiceBound,
  statusDotClass,
  statusBadgeClass,
  statusBadgeLabel,
  agentDotClass,
  agentDotTitle,
  dotTitle,
} from '../agentReadiness'
import type { GraphNode } from '@/types'

describe('isServiceBound', () => {
  it('treats a missing profile as unassigned', () => {
    expect(isServiceBound({ status: 'idle' })).toBe(false)
  })

  it('treats an empty profile as unassigned', () => {
    expect(isServiceBound({ status: 'idle', provider_profile: '' })).toBe(false)
  })

  it('treats a whitespace-only profile as unassigned', () => {
    expect(isServiceBound({ status: 'idle', provider_profile: '   ' })).toBe(false)
  })

  it('treats a non-empty profile as bound', () => {
    expect(isServiceBound({ status: 'idle', provider_profile: 'deepseek' })).toBe(true)
  })

  it('accepts a GraphNode that carries a profile', () => {
    const node: GraphNode = {
      id: 'a1', name: 'Alice', role: 'Dev', level: 'IC',
      department: 'engineering', dept_id: 'd1', status: 'idle',
      provider_profile: 'deepseek',
    }
    expect(isServiceBound(node)).toBe(true)
  })
})

describe('statusDotClass', () => {
  it('returns yellow for an unassigned agent regardless of runtime status', () => {
    for (const status of ['idle', 'thinking', 'speaking', 'offline']) {
      const classes = statusDotClass(status, false)
      expect(classes).toContain('bg-warning')
      expect(classes).not.toContain('bg-success')
    }
  })

  it('returns green for a bound idle agent', () => {
    expect(statusDotClass('idle', true)).toContain('bg-success')
  })

  it('keeps the runtime pulse for bound active agents', () => {
    expect(statusDotClass('thinking', true)).toContain('animate-pulse')
    expect(statusDotClass('speaking', true)).toContain('animate-pulse')
  })

  it('returns yellow for a booting agent even when a service is bound', () => {
    const classes = statusDotClass('booting', true)
    expect(classes).toContain('bg-warning')
    expect(classes).toContain('animate-pulse')
    expect(classes).not.toContain('bg-success')
  })

  it('returns green once the same bound agent reaches idle', () => {
    expect(statusDotClass('idle', true)).toContain('bg-success')
  })
})

describe('statusBadgeClass / statusBadgeLabel', () => {
  it('shows a warning badge for an unassigned agent', () => {
    expect(statusBadgeClass('idle', false)).toBe('badge-warning')
    expect(statusBadgeLabel('idle', false)).toBe('未分配服务')
  })

  it('keeps the runtime mapping for a bound agent', () => {
    expect(statusBadgeClass('idle', true)).toBe('badge-success')
    expect(statusBadgeLabel('thinking', true)).toBe('思考中')
  })

  it('shows a warning badge and booting label while the runtime assembles', () => {
    expect(statusBadgeClass('booting', true)).toBe('badge-warning')
    expect(statusBadgeLabel('booting', true)).toBe('启动中')
  })
})

describe('agent helpers', () => {
  it('derives dot class and title from the agent object', () => {
    const unbound = { name: 'Bob', status: 'idle', provider_profile: '' }
    expect(agentDotClass(unbound)).toBe('bg-warning')
    expect(agentDotTitle(unbound)).toContain('未分配模型服务')
  })

  it('shows the bound service name in the tooltip', () => {
    expect(dotTitle('Alice', 'deepseek')).toContain('deepseek')
  })

  it('shows booting in the tooltip while the runtime assembles', () => {
    expect(dotTitle('Alice', 'deepseek', 'booting')).toContain('启动中')
    expect(agentDotTitle({ name: 'Alice', status: 'booting', provider_profile: 'deepseek' }))
      .toContain('启动中')
  })
})
