/**
 * P2 requirement 1 — load earlier messages (loadEarlierMessages /
 * loadingEarlier / hasMoreMessages).
 *
 * Backend pagination contract (true before-cursor):
 *  GET /rooms/:id/messages?before=<msg_id>&limit=N → PaginatedResponse<Message>
 *   - items = the N messages **strictly earlier** than before, in
 *     **ascending** time order;
 *   - has_more = whether older messages exist;
 *   - next_cursor = items[0].id (the `before` value for the next page request);
 *   - before and cursor are mutually exclusive (guaranteed by the caller).
 *
 * Requests without before (first-screen selectRoom) still return "the most
 * recent limit messages, ascending". The contractListMessages mock mirrors
 * this contract item by item: loadEarlierMessages must request with the ID of
 * the currently oldest loaded message as `before`, then prepend the
 * deduplicated response.
 */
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
    cancelRoom: vi.fn(),
    retryAgent: vi.fn(),
    connectSSE: vi.fn(),
    resolveToolApproval: vi.fn(),
    listPendingApprovals: vi.fn(),

  }
})

import { getRoom, listMessages, listRoomMembers } from '@/api/client'

const mockGetRoom = vi.mocked(getRoom)
const mockListMessages = vi.mocked(listMessages)
const mockListRoomMembers = vi.mocked(listRoomMembers)

/** Page size for selectRoom (matches rooms.ts). */
const SELECT_LIMIT = 100
/** Page size for loadEarlierMessages (matches rooms.ts). */
const EARLIER_LIMIT = 50

function makeRoom(id = 'r1') {
  return {
    id,
    name: 'Room 1',
    purpose: undefined,
    room_type: 'group' as const,
    phase: 'active',
    status: 'active',
    created_by: 'user',
    created_at: '2024-01-01T00:00:00Z',
    orchestration_mode: 'freeform' as const,
  }
}

function makeMessage(id: string, idx: number, roomId = 'r1') {
  return {
    id,
    room_id: roomId,
    sender_id: 'user',
    type: 'text' as const,
    content: `msg-${id}`,
    created_at: new Date(Date.UTC(2026, 0, 1, 0, 0, 0) + idx * 60_000).toISOString(),
  }
}

/** m1..mN fixture in chronological order. */
function fixture(n: number): ReturnType<typeof makeMessage>[] {
  return Array.from({ length: n }, (_, i) => makeMessage(`m${i + 1}`, i))
}

/**
 * Mirrors the backend before-cursor contract:
 *  - without before: returns the most recent limit messages (ascending),
 *    has_more = total exceeds limit;
 *  - with before: returns the limit messages immediately preceding before
 *    (ascending), has_more = older messages exist before the window,
 *    next_cursor = items[0].id.
 */
function contractListMessages(all: ReturnType<typeof makeMessage>[]) {
  return vi.fn(async (_roomId: string, _cursor: string | undefined, limit: number, before?: string) => {
    let items: ReturnType<typeof makeMessage>[]
    let has_more: boolean
    if (before !== undefined) {
      const i = all.findIndex((m) => m.id === before)
      if (i < 0) throw new Error(`mock: unknown before id ${before}`)
      const start = Math.max(0, i - limit)
      items = all.slice(start, i)
      has_more = start > 0
    } else {
      items = all.slice(-limit)
      has_more = all.length > limit
    }
    return {
      items,
      has_more,
      next_cursor: items.length > 0 ? items[0]!.id : '',
    }
  })
}

async function selectRoomWith(all: ReturnType<typeof makeMessage>[], roomId = 'r1') {
  const store = useRoomsStore()
  mockGetRoom.mockResolvedValue(makeRoom(roomId) as never)
  const contractMock = contractListMessages(all)
  mockListMessages.mockImplementation(contractMock as never)
  mockListRoomMembers.mockResolvedValue({ members: [] } as never)
  await store.selectRoom(roomId)
  return { store, contractMock }
}

describe('rooms store — selectRoom infers hasMoreMessages', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
  })

  it('a full page (items.length === limit) means there may be earlier messages', async () => {
    // 105 messages → first screen takes the most recent 100 [m6..m105] (full page) → older may exist
    const { store } = await selectRoomWith(fixture(105))
    expect(store.messages).toHaveLength(100)
    expect(store.hasMoreMessages).toBe(true)
  })

  it('a short page means no earlier messages', async () => {
    // 37 messages all returned → short page → nothing earlier
    const { store } = await selectRoomWith(fixture(37))
    expect(store.messages).toHaveLength(37)
    expect(store.hasMoreMessages).toBe(false)
  })

  it('starts with loadingEarlier=false and hasMoreMessages=false', () => {
    const store = useRoomsStore()
    expect(store.loadingEarlier).toBe(false)
    expect(store.hasMoreMessages).toBe(false)
  })
})

describe('rooms store — loadEarlierMessages (before cursor contract)', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
  })

  it('>100 messages: prepends the strictly-earlier page in order and hides the button at the end', async () => {
    // 150 messages: first screen [m51..m150]; the earlier page = the 50
    // messages immediately preceding m51 [m1..m50], has_more=false → after
    // prepending the full history [m1..m150], the button disappears.
    const { store } = await selectRoomWith(fixture(150))
    expect(store.messages).toHaveLength(100)

    await store.loadEarlierMessages('r1')

    expect(store.messages.map((m) => m.id)).toEqual(
      Array.from({ length: 150 }, (_, i) => `m${i + 1}`),
    )
    expect(store.hasMoreMessages).toBe(false)
  })

  it('requests with before = the OLDEST loaded message id (cursor left empty)', async () => {
    const { store, contractMock } = await selectRoomWith(fixture(150))
    contractMock.mockClear()
    // Feed a page manually to avoid depending on the mock's before resolution
    mockListMessages.mockClear()
    mockListMessages.mockResolvedValueOnce({
      items: Array.from({ length: 50 }, (_, i) => makeMessage(`e${i + 1}`, i)),
      has_more: false,
      next_cursor: 'e1',
    } as never)

    await store.loadEarlierMessages('r1')

    expect(mockListMessages).toHaveBeenCalledWith('r1', undefined, EARLIER_LIMIT, 'm51')
  })

  it('chains: after a has_more=true page, the next request anchors on the new oldest id', async () => {
    // 160 messages: first screen [m61..m160]; first earlier page = [m11..m60]
    // (has_more=true) → the second request's before must anchor on the new
    // oldest message m11, returning [m1..m10].
    const { store } = await selectRoomWith(fixture(160))
    expect(store.messages).toHaveLength(100)

    await store.loadEarlierMessages('r1')
    expect(store.messages.map((m) => m.id)).toEqual(
      Array.from({ length: 150 }, (_, i) => `m${i + 11}`),
    )
    expect(store.hasMoreMessages).toBe(true)

    await store.loadEarlierMessages('r1')
    expect(store.messages.map((m) => m.id)).toEqual(
      Array.from({ length: 160 }, (_, i) => `m${i + 1}`),
    )
    expect(store.hasMoreMessages).toBe(false)
  })

  it('dedups overlapping ids on prepend (server version wins, chronological order kept)', async () => {
    const store = useRoomsStore()
    mockGetRoom.mockResolvedValue(makeRoom() as never)
    mockListRoomMembers.mockResolvedValue({ members: [] } as never)
    mockListMessages.mockResolvedValueOnce({
      // First page: m3..m5
      items: [makeMessage('m3', 3), makeMessage('m4', 4), makeMessage('m5', 5)],
      has_more: true,
      next_cursor: 'm3',
    } as never)
    await store.selectRoom('r1')

    // Earlier page: m1/m2 are new; m3 overlaps with the loaded set (defensive) → deduped
    mockListMessages.mockResolvedValueOnce({
      items: [makeMessage('m1', 1), makeMessage('m2', 2), makeMessage('m3', 3)],
      has_more: false,
      next_cursor: 'm1',
    } as never)
    await store.loadEarlierMessages('r1')

    expect(store.messages.map((m) => m.id)).toEqual(['m1', 'm2', 'm3', 'm4', 'm5'])
  })

  it('hasMoreMessages follows the response has_more (true keeps the button)', async () => {
    const store = useRoomsStore()
    mockGetRoom.mockResolvedValue(makeRoom() as never)
    mockListRoomMembers.mockResolvedValue({ members: [] } as never)
    mockListMessages.mockResolvedValueOnce({
      items: Array.from({ length: 100 }, (_, i) => makeMessage(`m${i + 1}`, i)),
      has_more: true,
    } as never)
    await store.selectRoom('r1')
    expect(store.hasMoreMessages).toBe(true)

    // Earlier page has_more=true → button stays
    mockListMessages.mockResolvedValueOnce({
      items: Array.from({ length: 50 }, (_, i) => makeMessage(`e${i + 1}`, i - 1000)),
      has_more: true,
      next_cursor: 'e1',
    } as never)
    await store.loadEarlierMessages('r1')
    expect(store.hasMoreMessages).toBe(true)

    // has_more=false → button disappears
    mockListMessages.mockResolvedValueOnce({
      items: Array.from({ length: 7 }, (_, i) => makeMessage(`d${i + 1}`, i - 2000)),
      has_more: false,
      next_cursor: '',
    } as never)
    await store.loadEarlierMessages('r1')
    expect(store.hasMoreMessages).toBe(false)
  })

  it('toggles loadingEarlier around the fetch and guards concurrent calls', async () => {
    const { store } = await selectRoomWith(fixture(150))
    let resolveFetch!: (v: { items: unknown[]; has_more: boolean }) => void
    mockListMessages.mockClear()
    mockListMessages.mockImplementation(
      () => new Promise((r) => (resolveFetch = r)) as never,
    )

    const first = store.loadEarlierMessages('r1')
    expect(store.loadingEarlier).toBe(true)

    await store.loadEarlierMessages('r1') // concurrency guard: no extra request should fire
    expect(mockListMessages).toHaveBeenCalledTimes(1)

    resolveFetch({ items: [], has_more: false })
    await first
    expect(store.loadingEarlier).toBe(false)
  })

  it('swallows fetch errors, resets loadingEarlier and keeps hasMoreMessages for retry', async () => {
    const { store } = await selectRoomWith(fixture(150)) // full page → hasMore=true
    expect(store.hasMoreMessages).toBe(true)

    mockListMessages.mockRejectedValueOnce(new Error('network down') as never)
    await expect(store.loadEarlierMessages('r1')).resolves.toBeUndefined()
    expect(store.loadingEarlier).toBe(false)
    // Transient errors don't clear hasMoreMessages — the button stays for retry
    expect(store.hasMoreMessages).toBe(true)
  })

  it('no-ops when there are no messages to anchor a before cursor', async () => {
    const store = useRoomsStore()
    mockGetRoom.mockResolvedValue(makeRoom() as never)
    mockListRoomMembers.mockResolvedValue({ members: [] } as never)
    mockListMessages.mockResolvedValue({ items: [], has_more: false } as never)
    await store.selectRoom('r1')
    await store.loadEarlierMessages('r1')
    expect(mockListMessages).toHaveBeenCalledTimes(1) // only the selectRoom call
  })

  it('no-ops when the requested room is not the current room', async () => {
    const { store } = await selectRoomWith(fixture(150), 'r1')
    mockListMessages.mockClear()
    await store.loadEarlierMessages('r-other')
    expect(mockListMessages).not.toHaveBeenCalled()
  })
})
