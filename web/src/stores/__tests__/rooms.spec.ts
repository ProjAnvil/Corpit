import { describe, it, expect, vi, beforeEach } from 'vitest'
import { setActivePinia, createPinia } from 'pinia'
import { useRoomsStore } from '../rooms'

vi.mock('@/api/client', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/api/client')>()
  // Anything this test does not stub explicitly becomes a vi.fn() instead
  // of the real client: a missed stub then fails loudly rather than
  // firing a real request that the store may swallow.
  const auto = Object.fromEntries(Object.keys(actual).map((k) => [k, vi.fn()]))
  return {
    ...auto,

    listRooms: vi.fn(),
    getRoom: vi.fn(),
    listMessages: vi.fn(),
    listRoomMembers: vi.fn(),
    sendMessage: vi.fn(),
    createRoom: vi.fn(),
    addRoomMember: vi.fn(),
    archiveRoom: vi.fn(),
    markRoomRead: vi.fn(),
    searchMessages: vi.fn(),
    connectSSE: vi.fn(),

  }
})

import {
  listRooms,
  getRoom,
  listMessages,
  listRoomMembers,
  sendMessage,
  createRoom as apiCreateRoom,
  addRoomMember as apiAddRoomMember,
  archiveRoom as apiArchiveRoom,
  markRoomRead,
  searchMessages,
  connectSSE,
} from '@/api/client'

const mockListRooms = vi.mocked(listRooms)
const mockGetRoom = vi.mocked(getRoom)
const mockListMessages = vi.mocked(listMessages)
const mockListRoomMembers = vi.mocked(listRoomMembers)
const mockSendMessage = vi.mocked(sendMessage)
const mockCreateRoom = vi.mocked(apiCreateRoom)
const mockAddRoomMember = vi.mocked(apiAddRoomMember)
const mockArchiveRoom = vi.mocked(apiArchiveRoom)
const mockMarkRoomRead = vi.mocked(markRoomRead)
const mockSearchMessages = vi.mocked(searchMessages)

function makeRoom(overrides: Partial<{ id: string; name: string; purpose: string; room_type: 'group' | 'direct'; created_at: string }> = {}) {
  const purpose = overrides.purpose
  const room_type = overrides.room_type ?? (purpose?.startsWith('direct:') ? 'direct' : 'group')
  return {
    id: overrides.id ?? 'r1',
    name: overrides.name ?? 'Room 1',
    purpose,
    room_type,
    phase: 'active',
    status: 'active',
    created_by: 'user',
    created_at: overrides.created_at ?? '2024-01-01T00:00:00Z',
    orchestration_mode: 'freeform' as const,
  }
}

function makeMessage(overrides: Partial<{ id: string; room_id: string; sender_id: string; content: string }> = {}) {
  return {
    id: overrides.id ?? 'm1',
    room_id: overrides.room_id ?? 'r1',
    sender_id: overrides.sender_id ?? 'user',
    type: 'text' as const,
    content: overrides.content ?? 'hello',
    created_at: '2024-01-01T00:00:00Z',
  }
}

describe('useRoomsStore', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
  })

  describe('initial state', () => {
    it('has empty initial state', () => {
      const store = useRoomsStore()
      expect(store.rooms).toEqual([])
      expect(store.currentRoom).toBeNull()
      expect(store.messages).toEqual([])
      expect(store.members).toEqual([])
      expect(store.loading).toBe(false)
      expect(store.waitingForReply).toBe(false)
      expect(store.sseConnected).toBe(true)
    })
  })

  describe('computed: sortedRooms', () => {
    it('sorts rooms by created_at descending', () => {
      const store = useRoomsStore()
      store.rooms = [
        makeRoom({ id: 'r1', created_at: '2024-01-01T00:00:00Z' }),
        makeRoom({ id: 'r2', created_at: '2024-06-01T00:00:00Z' }),
        makeRoom({ id: 'r3', created_at: '2024-03-01T00:00:00Z' }),
      ]
      const ids = store.sortedRooms.map((r) => r.id)
      expect(ids).toEqual(['r2', 'r3', 'r1'])
    })
  })

  describe('computed: directRooms / groupRooms', () => {
    it('separates direct and group rooms', () => {
      const store = useRoomsStore()
      store.rooms = [
        makeRoom({ id: 'r1', purpose: 'direct:agent-1' }),
        makeRoom({ id: 'r2', purpose: 'Sprint planning' }),
        makeRoom({ id: 'r3', purpose: 'direct:agent-2' }),
        makeRoom({ id: 'r4' }), // no purpose
      ]
      expect(store.directRooms.map((r) => r.id)).toEqual(['r1', 'r3'])
      expect(store.groupRooms.map((r) => r.id)).toEqual(['r2', 'r4'])
    })
  })

  describe('computed: isGroupChat', () => {
    it('returns false for direct chats', () => {
      const store = useRoomsStore()
      store.currentRoom = makeRoom({ purpose: 'direct:agent-1' })
      expect(store.isGroupChat).toBe(false)
    })

    it('returns true for group rooms', () => {
      const store = useRoomsStore()
      store.currentRoom = makeRoom({ purpose: 'Sprint planning' })
      expect(store.isGroupChat).toBe(true)
    })

    it('returns true when purpose is undefined', () => {
      const store = useRoomsStore()
      store.currentRoom = makeRoom()
      expect(store.isGroupChat).toBe(true)
    })

    it('returns false when no current room', () => {
      const store = useRoomsStore()
      expect(store.isGroupChat).toBe(false)
    })
  })

  describe('findDirectRoom', () => {
    it('finds a direct room by agent ID', () => {
      const store = useRoomsStore()
      store.rooms = [
        makeRoom({ id: 'r1', purpose: 'direct:agent-1' }),
        makeRoom({ id: 'r2', purpose: 'general' }),
      ]
      expect(store.findDirectRoom('agent-1')?.id).toBe('r1')
    })

    it('returns undefined when not found', () => {
      const store = useRoomsStore()
      store.rooms = [makeRoom({ id: 'r1', purpose: 'general' })]
      expect(store.findDirectRoom('agent-999')).toBeUndefined()
    })
  })

  describe('openDirectChat', () => {
    it('returns existing room if found', async () => {
      const store = useRoomsStore()
      const room = makeRoom({ id: 'r1', purpose: 'direct:agent-1' })
      store.rooms = [room]
      const result = await store.openDirectChat('agent-1')
      expect(result.id).toBe('r1')
      expect(mockCreateRoom).not.toHaveBeenCalled()
    })

    it('creates a new room when not found', async () => {
      const newRoom = makeRoom({ id: 'r-new', purpose: 'direct:agent-2' })
      mockCreateRoom.mockResolvedValue(newRoom)
      const store = useRoomsStore()
      store.rooms = []

      const result = await store.openDirectChat('agent-2')
      expect(result.id).toBe('r-new')
      expect(mockCreateRoom).toHaveBeenCalledWith('', 'direct:agent-2', ['agent-2'], 'auto')
      expect(store.rooms).toContainEqual(newRoom)
    })
  })

  describe('fetchRooms', () => {
    it('fetches and sets rooms', async () => {
      const rooms = [makeRoom({ id: 'r1' }), makeRoom({ id: 'r2' })]
      mockListRooms.mockResolvedValue({ rooms })
      mockListMessages.mockResolvedValue({ items: [], has_more: false })
      const store = useRoomsStore()
      await store.fetchRooms()
      expect(store.rooms).toEqual(rooms)
    })

    // N+1 removal: the lastMessages preview is now seeded in one pass from
    // the last_message embedded in the listRooms response, instead of firing
    // one listMessages per room (RED: the old implementation called per room).
    it('seeds lastMessages from the embedded last_message payload', async () => {
      const rooms = [
        {
          ...makeRoom({ id: 'r1' }),
          last_message: {
            content: '最新一条',
            sender_id: 'agent-7',
            created_at: '2024-06-01T00:00:00Z',
          },
        },
        // Empty room: last_message absent, no key in the preview Map
        makeRoom({ id: 'r2' }),
      ]
      mockListRooms.mockResolvedValue({ rooms })
      mockListMessages.mockResolvedValue({ items: [], has_more: false })
      const store = useRoomsStore()
      await store.fetchRooms()

      expect(store.lastMessages.get('r1')).toEqual({
        content: '最新一条',
        sender_id: 'agent-7',
        created_at: '2024-06-01T00:00:00Z',
      })
      expect(store.lastMessages.has('r2')).toBe(false)
      // N+1 removed: no room triggers a per-room listMessages anymore
      expect(mockListMessages).not.toHaveBeenCalled()
    })

    it('handles API error silently', async () => {
      mockListRooms.mockRejectedValue(new Error('network'))
      const store = useRoomsStore()
      await store.fetchRooms()
      expect(store.rooms).toEqual([])
    })
  })

  describe('selectRoom', () => {
    it('loads room, messages, and members', async () => {
      const room = makeRoom({ id: 'r1' })
      const msgs = [makeMessage({ id: 'm1' })]
      const members = [{ agent_id: 'a1', joined_at: '' }]

      mockGetRoom.mockResolvedValue(room)
      mockListMessages.mockResolvedValue({ items: msgs, has_more: false })
      mockListRoomMembers.mockResolvedValue({ members })
      mockMarkRoomRead.mockResolvedValue({ ok: true })

      const store = useRoomsStore()
      store.rooms = [{ ...room, unread_count: 5 }]

      await store.selectRoom('r1')

      expect(store.currentRoom).toEqual(room)
      expect(store.messages).toEqual(msgs)
      expect(store.members).toEqual(members)
      expect(store.loading).toBe(false)
      expect(store.rooms[0]!.unread_count).toBe(0)
    })

    it('preserves per-room thinking/waiting state across room switches', async () => {
      mockGetRoom.mockResolvedValue(makeRoom({ id: 'r1' }))
      mockListMessages.mockResolvedValue({ items: [], has_more: false })
      mockListRoomMembers.mockResolvedValue({ members: [] })
      mockMarkRoomRead.mockResolvedValue({ ok: true })

      const store = useRoomsStore()
      // The old implementation cleared global thinking/passed/waiting here;
      // after per-room refactor, switching rooms only switches the shim view
      // and no room loses its state.
      store.thinkingByRoom.set('r1', new Set(['a1']))
      store.passedByRoom.set('r1', new Map([['a2', Date.now()]]))
      store.waitingRooms.add('r1')

      await store.selectRoom('r1')

      expect(store.thinkingInRoom('r1').has('a1')).toBe(true)
      expect(store.passedInRoom('r1').has('a2')).toBe(true)
      expect(store.waitingIn('r1')).toBe(true)
      // the shim is the current-room (r1) view
      expect(store.thinkingAgents.has('a1')).toBe(true)
      expect(store.waitingForReply).toBe(true)
    })

    it('handles null items from listMessages', async () => {
      mockGetRoom.mockResolvedValue(makeRoom())
      mockListMessages.mockResolvedValue({ items: undefined as any, has_more: false })
      mockListRoomMembers.mockResolvedValue({ members: [] })
      mockMarkRoomRead.mockResolvedValue({ ok: true })

      const store = useRoomsStore()
      await store.selectRoom('r1')
      expect(store.messages).toEqual([])
    })

    // Refactor (per-room state): the former "delete other rooms' streaming
    // entries on room switch" fix is no longer needed — entries carry their
    // own roomId and the render layer (ChatPanel) filters by roomId. Keeping
    // every room's entries is precisely what keeps background rooms'
    // streaming/failed state from being lost.
    it('keeps streaming entries from all rooms when switching rooms', async () => {
      mockGetRoom.mockResolvedValue(makeRoom({ id: 'r1' }))
      mockListMessages.mockResolvedValue({ items: [], has_more: false })
      mockListRoomMembers.mockResolvedValue({ members: [] })
      mockMarkRoomRead.mockResolvedValue({ ok: true })

      const store = useRoomsStore()
      // Seed a failed entry for room A and an active stream for room B.
      store.streamingMessages.set('m-failed', {
        agentId: 'a1',
        roomId: 'r1',
        content: 'partial',
        thinking: '',
        status: 'failed',
        retryable: false,
      })
      store.streamingMessages.set('m-streaming', {
        agentId: 'a2',
        roomId: 'r2',
        content: 'live',
        thinking: '',
        status: 'streaming',
      })

      await store.selectRoom('r1')

      // Entries from both rooms are kept: switching is a view switch, not a data cleanup.
      expect(store.streamingMessages.has('m-failed')).toBe(true)
      expect(store.streamingMessages.has('m-streaming')).toBe(true)
    })
  })

  describe('send', () => {
    it('sends a message and updates state', async () => {
      const msg = makeMessage({ id: 'm1', content: 'test' })
      mockSendMessage.mockResolvedValue(msg)

      const store = useRoomsStore()
      await store.send('r1', 'test')

      expect(mockSendMessage).toHaveBeenCalledWith('r1', 'user', 'test')
      expect(store.messages).toContainEqual(msg)
      // waiting state is per-room: this test selects no room (the shim is a
      // current-room view), so assert via the per-room accessor
      expect(store.waitingIn('r1')).toBe(true)
    })

    it('avoids duplicate messages from SSE', async () => {
      const msg = makeMessage({ id: 'm1' })
      mockSendMessage.mockResolvedValue(msg)

      const store = useRoomsStore()
      store.messages = [msg] // Simulate SSE already pushed it
      await store.send('r1', 'test')

      // Should not have duplicates
      expect(store.messages.filter((m) => m.id === 'm1')).toHaveLength(1)
    })

    it('updates lastMessages after send', async () => {
      const msg = makeMessage({ id: 'm1', room_id: 'r1', content: 'hello' })
      mockSendMessage.mockResolvedValue(msg)

      const store = useRoomsStore()
      await store.send('r1', 'hello')

      const preview = store.lastMessages.get('r1')
      expect(preview?.content).toBe('hello')
    })
  })

  describe('createRoom', () => {
    it('creates room and prepends to list', async () => {
      const room = makeRoom({ id: 'r-new', name: 'New Room' })
      mockCreateRoom.mockResolvedValue(room)

      const store = useRoomsStore()
      store.rooms = [makeRoom({ id: 'r-old' })]

      const result = await store.createRoom('New Room', 'purpose', ['a1'])
      expect(result.id).toBe('r-new')
      expect(store.rooms[0]!.id).toBe('r-new')
    })

    it('passes scheduler type via legacy string argument (backward compat)', async () => {
      mockCreateRoom.mockResolvedValue(makeRoom())
      const store = useRoomsStore()
      await store.createRoom('R', 'p', ['a1'], 'round_robin')
      expect(mockCreateRoom).toHaveBeenCalledWith('R', 'p', ['a1'], 'round_robin', {
        mode: undefined,
        config: undefined,
      })
    })

    it('forwards orchestrationMode + orchestrationConfig to API', async () => {
      mockCreateRoom.mockResolvedValue(makeRoom())
      const store = useRoomsStore()
      await store.createRoom('R', 'p', ['a1', 'a2'], {
        schedulerType: 'auto',
        orchestrationMode: 'sequential',
        orchestrationConfig: { agent_order: ['a1', 'a2'], rounds: 2 },
      })
      expect(mockCreateRoom).toHaveBeenCalledWith('R', 'p', ['a1', 'a2'], 'auto', {
        mode: 'sequential',
        config: { agent_order: ['a1', 'a2'], rounds: 2 },
      })
    })

    it('defaults schedulerType to event_driven when omitted', async () => {
      mockCreateRoom.mockResolvedValue(makeRoom())
      const store = useRoomsStore()
      await store.createRoom('R', 'p', ['a1'], { orchestrationMode: 'concurrent' })
      expect(mockCreateRoom).toHaveBeenCalledWith('R', 'p', ['a1'], 'event_driven', {
        mode: 'concurrent',
        config: undefined,
      })
    })
  })

  describe('addMember', () => {
    it('adds member and refreshes member list', async () => {
      const newMembers = [
        { agent_id: 'a1', joined_at: '' },
        { agent_id: 'a2', joined_at: '' },
      ]
      mockAddRoomMember.mockResolvedValue({ ok: true })
      mockListRoomMembers.mockResolvedValue({ members: newMembers })

      const store = useRoomsStore()
      store.members = [{ agent_id: 'a1', joined_at: '' }]

      await store.addMember('r1', 'a2')
      expect(store.members).toEqual(newMembers)
    })
  })

  describe('deleteRoom', () => {
    it('removes room from list', async () => {
      mockArchiveRoom.mockResolvedValue({ ok: true })
      const store = useRoomsStore()
      store.rooms = [makeRoom({ id: 'r1' }), makeRoom({ id: 'r2' })]

      await store.deleteRoom('r1')
      expect(store.rooms.map((r) => r.id)).toEqual(['r2'])
    })

    it('clears currentRoom when deleting currently active room', async () => {
      mockArchiveRoom.mockResolvedValue({ ok: true })
      const store = useRoomsStore()
      const room = makeRoom({ id: 'r1' })
      store.rooms = [room]
      store.currentRoom = room
      store.messages = [makeMessage()]
      store.members = [{ agent_id: 'a1', joined_at: '' }]

      await store.deleteRoom('r1')
      expect(store.currentRoom).toBeNull()
      expect(store.messages).toEqual([])
      expect(store.members).toEqual([])
    })

    it('does not clear currentRoom when deleting a different room', async () => {
      mockArchiveRoom.mockResolvedValue({ ok: true })
      const store = useRoomsStore()
      store.rooms = [makeRoom({ id: 'r1' }), makeRoom({ id: 'r2' })]
      store.currentRoom = makeRoom({ id: 'r1' })

      await store.deleteRoom('r2')
      expect(store.currentRoom?.id).toBe('r1')
    })
  })

  describe('searchInRoom', () => {
    it('returns search results', async () => {
      const results = [makeMessage({ content: 'found it' })]
      mockSearchMessages.mockResolvedValue({ messages: results })

      const store = useRoomsStore()
      const msgs = await store.searchInRoom('r1', 'found')
      expect(msgs).toEqual(results)
    })
  })

  describe('SSE lifecycle', () => {
    it('startSSE creates EventSource', () => {
      const mockES = { close: vi.fn() }
      vi.mocked(connectSSE).mockReturnValue(mockES as any)

      const store = useRoomsStore()
      store.startSSE()

      expect(connectSSE).toHaveBeenCalled()
    })

    it('startSSE is idempotent', () => {
      const mockES = { close: vi.fn() }
      vi.mocked(connectSSE).mockReturnValue(mockES as any)

      const store = useRoomsStore()
      store.startSSE()
      store.startSSE() // second call should be no-op

      expect(connectSSE).toHaveBeenCalledOnce()
    })

    it('stopSSE closes EventSource', () => {
      const mockES = { close: vi.fn() }
      vi.mocked(connectSSE).mockReturnValue(mockES as any)

      const store = useRoomsStore()
      store.startSSE()
      store.stopSSE()

      expect(mockES.close).toHaveBeenCalled()
    })
  })
})
