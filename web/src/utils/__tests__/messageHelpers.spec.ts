import { describe, it, expect } from 'vitest'
import type { Message } from '@/types'
import {
  parseMessageMeta,
  parseTaskMeta,
  parseDecisionMeta,
  parseArtifactMeta,
  taskActionLabel,
  decisionActionLabel,
} from '../messageHelpers'

function makeMessage(overrides: Partial<Message> = {}): Message {
  return {
    id: 'm1',
    room_id: 'r1',
    sender_id: 'agent-1',
    type: 'text',
    content: 'Hello',
    created_at: '2024-01-01T00:00:00Z',
    ...overrides,
  }
}

describe('parseMessageMeta', () => {
  it('returns parsed object for valid JSON', () => {
    const msg = makeMessage({ metadata: '{"key":"value"}' })
    expect(parseMessageMeta(msg)).toEqual({ key: 'value' })
  })

  it('returns null for empty metadata', () => {
    const msg = makeMessage({ metadata: undefined })
    expect(parseMessageMeta(msg)).toBeNull()
  })

  it('returns null for invalid JSON', () => {
    const msg = makeMessage({ metadata: 'not-json' })
    expect(parseMessageMeta(msg)).toBeNull()
  })
})

describe('parseTaskMeta', () => {
  it('parses task message metadata', () => {
    const msg = makeMessage({
      type: 'task',
      metadata: JSON.stringify({ task_id: 't1', action: 'progress', priority: 3 }),
    })
    const meta = parseTaskMeta(msg)
    expect(meta).not.toBeNull()
    expect(meta!.task_id).toBe('t1')
    expect(meta!.action).toBe('progress')
    expect(meta!.priority).toBe(3)
  })

  it('returns null for non-task message', () => {
    const msg = makeMessage({
      type: 'text',
      metadata: JSON.stringify({ task_id: 't1', action: 'progress' }),
    })
    expect(parseTaskMeta(msg)).toBeNull()
  })

  it('returns null if metadata missing task_id', () => {
    const msg = makeMessage({
      type: 'task',
      metadata: JSON.stringify({ action: 'progress' }),
    })
    expect(parseTaskMeta(msg)).toBeNull()
  })

  it('returns null for empty metadata', () => {
    const msg = makeMessage({ type: 'task' })
    expect(parseTaskMeta(msg)).toBeNull()
  })
})

describe('parseDecisionMeta', () => {
  it('parses decision message metadata', () => {
    const msg = makeMessage({
      type: 'decision',
      metadata: JSON.stringify({
        decision_id: 'd1',
        action: 'proposed',
        voters: ['alice', 'bob'],
        outcome: 'pending',
      }),
    })
    const meta = parseDecisionMeta(msg)
    expect(meta).not.toBeNull()
    expect(meta!.decision_id).toBe('d1')
    expect(meta!.action).toBe('proposed')
    expect(meta!.voters).toEqual(['alice', 'bob'])
  })

  it('returns null for non-decision message', () => {
    const msg = makeMessage({ type: 'text' })
    expect(parseDecisionMeta(msg)).toBeNull()
  })

  it('returns null if metadata missing decision_id', () => {
    const msg = makeMessage({
      type: 'decision',
      metadata: JSON.stringify({ action: 'proposed' }),
    })
    expect(parseDecisionMeta(msg)).toBeNull()
  })
})

describe('parseArtifactMeta', () => {
  it('parses artifact message metadata', () => {
    const msg = makeMessage({
      type: 'artifact',
      metadata: JSON.stringify({
        artifact_id: 'a1',
        task_id: 't1',
        type: 'code',
        name: 'main.go',
        version: 2,
      }),
    })
    const meta = parseArtifactMeta(msg)
    expect(meta).not.toBeNull()
    expect(meta!.artifact_id).toBe('a1')
    expect(meta!.type).toBe('code')
    expect(meta!.name).toBe('main.go')
    expect(meta!.version).toBe(2)
  })

  it('returns null for non-artifact message', () => {
    const msg = makeMessage({ type: 'task' })
    expect(parseArtifactMeta(msg)).toBeNull()
  })
})

describe('taskActionLabel', () => {
  it('maps known actions', () => {
    expect(taskActionLabel('created')).toBe('创建任务')
    expect(taskActionLabel('assigned')).toBe('分配任务')
    expect(taskActionLabel('progress')).toBe('进度更新')
    expect(taskActionLabel('completed')).toBe('完成任务')
    expect(taskActionLabel('status_changed')).toBe('状态变更')
  })

  it('returns raw action for unknown values', () => {
    expect(taskActionLabel('custom_action')).toBe('custom_action')
  })
})

describe('decisionActionLabel', () => {
  it('maps known actions', () => {
    expect(decisionActionLabel('proposed')).toBe('提议')
    expect(decisionActionLabel('approved')).toBe('通过')
    expect(decisionActionLabel('rejected')).toBe('否决')
  })

  it('returns raw action for unknown values', () => {
    expect(decisionActionLabel('deferred')).toBe('deferred')
  })
})
