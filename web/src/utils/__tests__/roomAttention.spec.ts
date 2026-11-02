import { describe, it, expect } from 'vitest'
import type { ToolApproval, StreamingEntry } from '@/types'
import { attributedRooms, roomAttention, type RoomAttentionContext } from '@/utils/roomAttention'

function makeApproval(overrides: Partial<ToolApproval> = {}): ToolApproval {
  return {
    id: 'appr-1',
    agent_id: 'a1',
    agent_name: 'Alice',
    tool_name: 'Bash',
    input: {},
    created_at: '2026-09-29T00:00:00Z',
    ...overrides,
  }
}

function makeEntry(overrides: Partial<StreamingEntry> = {}): StreamingEntry {
  return {
    agentId: 'a1',
    roomId: 'r1',
    content: '',
    thinking: '',
    status: 'streaming',
    ...overrides,
  }
}

function makeCtx(overrides: Partial<RoomAttentionContext> = {}): RoomAttentionContext {
  return {
    pendingApprovals: new Map(),
    thinkingByRoom: new Map(),
    streamingByRoom: new Map(),
    membersByRoom: new Map(),
    streamingMessages: new Map(),
    ...overrides,
  }
}

describe('attributedRooms — approval room attribution', () => {
  it('returns [room_id] when the approval carries a room_id (top priority)', () => {
    const ctx = makeCtx({
      thinkingByRoom: new Map([['other-room', new Set(['a1'])]]),
      membersByRoom: new Map([['member-room', ['a1']]]),
    })
    const approval = makeApproval({ room_id: 'stated-room' })
    expect(attributedRooms(approval, ctx)).toEqual(['stated-room'])
  })

  it('treats empty-string room_id as missing and falls through', () => {
    const ctx = makeCtx({
      thinkingByRoom: new Map([['think-room', new Set(['a1'])]]),
    })
    const approval = makeApproval({ room_id: '' })
    expect(attributedRooms(approval, ctx)).toEqual(['think-room'])
  })

  it('returns rooms where the agent is thinking when room_id is absent', () => {
    const ctx = makeCtx({
      thinkingByRoom: new Map([
        ['room-a', new Set(['a2'])],
        ['room-b', new Set(['a1'])],
        ['room-c', new Set(['a1', 'a3'])],
      ]),
    })
    const approval = makeApproval({ agent_id: 'a1' })
    expect(attributedRooms(approval, ctx).sort()).toEqual(['room-b', 'room-c'])
  })

  it('returns rooms where the agent is streaming (streamingByRoom) when room_id is absent', () => {
    const ctx = makeCtx({
      streamingByRoom: new Map([
        ['room-s1', new Set(['a1'])],
        ['room-s2', new Set(['a9'])],
      ]),
    })
    const approval = makeApproval({ agent_id: 'a1' })
    expect(attributedRooms(approval, ctx)).toEqual(['room-s1'])
  })

  it('merges thinking and streaming rooms without duplicates', () => {
    const ctx = makeCtx({
      thinkingByRoom: new Map([['room-t', new Set(['a1'])]]),
      streamingByRoom: new Map([
        ['room-t', new Set(['a1'])],
        ['room-s', new Set(['a1'])],
      ]),
    })
    const approval = makeApproval({ agent_id: 'a1' })
    expect(attributedRooms(approval, ctx).sort()).toEqual(['room-s', 'room-t'])
  })

  it('falls back to all member rooms when the agent is neither thinking nor streaming', () => {
    const ctx = makeCtx({
      membersByRoom: new Map<string, string[]>([
        ['room-m1', ['a1', 'a2']],
        ['room-m2', ['a2']],
        ['room-m3', ['a3', 'a1']],
      ]),
    })
    const approval = makeApproval({ agent_id: 'a1' })
    expect(attributedRooms(approval, ctx).sort()).toEqual(['room-m1', 'room-m3'])
  })

  it('thinking/streaming wins over plain membership', () => {
    const ctx = makeCtx({
      thinkingByRoom: new Map([['room-active', new Set(['a1'])]]),
      membersByRoom: new Map<string, string[]>([
        ['room-active', ['a1']],
        ['room-member-only', ['a1']],
      ]),
    })
    const approval = makeApproval({ agent_id: 'a1' })
    expect(attributedRooms(approval, ctx)).toEqual(['room-active'])
  })

  it('returns [] when nothing attributes the approval', () => {
    const ctx = makeCtx({
      membersByRoom: new Map<string, string[]>([['room-x', ['a2']]]),
    })
    expect(attributedRooms(makeApproval({ agent_id: 'a1' }), ctx)).toEqual([])
  })
})

describe('roomAttention — per-room attention summary', () => {
  it('returns all-zero attention for an unknown room', () => {
    expect(roomAttention('nowhere', makeCtx())).toEqual({
      pendingApprovals: 0,
      failures: 0,
      active: false,
    })
  })

  it('counts approvals attributed to the room (via room_id and via thinking)', () => {
    const ctx = makeCtx({
      pendingApprovals: new Map([
        ['appr-1', makeApproval({ id: 'appr-1', room_id: 'r1' })],
        ['appr-2', makeApproval({ id: 'appr-2', agent_id: 'a2' })],
        ['appr-3', makeApproval({ id: 'appr-3', agent_id: 'a9' })],
      ]),
      thinkingByRoom: new Map([['r1', new Set(['a2'])]]),
      membersByRoom: new Map<string, string[]>([['r2', ['a9']]]),
    })
    // appr-1 → r1 (room_id), appr-2 → r1 (a2 thinking in r1), appr-3 → r2
    expect(roomAttention('r1', ctx).pendingApprovals).toBe(2)
    expect(roomAttention('r2', ctx).pendingApprovals).toBe(1)
    expect(roomAttention('r3', ctx).pendingApprovals).toBe(0)
  })

  it('counts only failed streaming entries of that room as failures', () => {
    const ctx = makeCtx({
      streamingMessages: new Map([
        ['m1', makeEntry({ roomId: 'r1', status: 'failed' })],
        ['m2', makeEntry({ roomId: 'r1', status: 'failed' })],
        ['m3', makeEntry({ roomId: 'r1', status: 'streaming' })],
        ['m4', makeEntry({ roomId: 'r2', status: 'failed' })],
      ]),
    })
    expect(roomAttention('r1', ctx).failures).toBe(2)
    expect(roomAttention('r2', ctx).failures).toBe(1)
    expect(roomAttention('r3', ctx).failures).toBe(0)
  })

  it('active is true when the room has thinking agents', () => {
    const ctx = makeCtx({
      thinkingByRoom: new Map([['r1', new Set(['a1'])]]),
    })
    expect(roomAttention('r1', ctx).active).toBe(true)
    expect(roomAttention('r2', ctx).active).toBe(false)
  })

  it('active is true when the room has streaming or retrying entries', () => {
    const ctx = makeCtx({
      streamingMessages: new Map([
        ['m1', makeEntry({ roomId: 'r1', status: 'streaming' })],
        ['m2', makeEntry({ roomId: 'r2', status: 'retrying' })],
        ['m3', makeEntry({ roomId: 'r3', status: 'failed' })],
      ]),
    })
    expect(roomAttention('r1', ctx).active).toBe(true)
    expect(roomAttention('r2', ctx).active).toBe(true)
    expect(roomAttention('r3', ctx).active).toBe(false)
  })

  it('a room with only failed entries is not active', () => {
    const ctx = makeCtx({
      streamingMessages: new Map([
        ['m1', makeEntry({ roomId: 'r1', status: 'failed' })],
      ]),
    })
    expect(roomAttention('r1', ctx)).toEqual({
      pendingApprovals: 0,
      failures: 1,
      active: false,
    })
  })

  it('combines all three signals for one room', () => {
    const ctx = makeCtx({
      pendingApprovals: new Map([
        ['appr-1', makeApproval({ id: 'appr-1', room_id: 'r1' })],
      ]),
      thinkingByRoom: new Map([['r1', new Set(['a1'])]]),
      streamingMessages: new Map([
        ['m1', makeEntry({ roomId: 'r1', status: 'failed' })],
        ['m2', makeEntry({ roomId: 'r1', status: 'streaming' })],
      ]),
    })
    expect(roomAttention('r1', ctx)).toEqual({
      pendingApprovals: 1,
      failures: 1,
      active: true,
    })
  })
})
