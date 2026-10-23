/**
 * P2 需求1 — 加载更早消息(loadEarlierMessages / loadingEarlier / hasMoreMessages)。
 *
 * 后端分页契约(真 before 游标):
 *  GET /rooms/:id/messages?before=<msg_id>&limit=N → PaginatedResponse<Message>
 *   - items = **严格早于** before 的紧邻 N 条,时间**升序**;
 *   - has_more = 是否还有更早的消息;
 *   - next_cursor = items[0].id(下一页请求的 before 值);
 *   - before 与 cursor 互斥(由调用方保证)。
 *
 * 不带 before 的请求(首屏 selectRoom)仍取"最近 limit 条,升序"。
 * contractListMessages mock 逐条镜像该契约:loadEarlierMessages 必须以
 * 当前已加载最旧一条的 ID 作 before 请求,响应去重后前插。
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

/** selectRoom 的取页大小(与 rooms.ts 中一致)。 */
const SELECT_LIMIT = 100
/** loadEarlierMessages 的取页大小(与 rooms.ts 中一致)。 */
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

/** m1..mN 时间正序 fixture。 */
function fixture(n: number): ReturnType<typeof makeMessage>[] {
  return Array.from({ length: n }, (_, i) => makeMessage(`m${i + 1}`, i))
}

/**
 * 镜像后端 before 游标契约:
 *  - 无 before:返回最近 limit 条(升序),has_more = 全量超过 limit;
 *  - 有 before:返回严格早于 before 的紧邻 limit 条(升序),
 *    has_more = 窗口前还有更早,next_cursor = items[0].id。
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
    // 105 条 → 首屏取最近 100 条 [m6..m105](全页)→ 可能有更早
    const { store } = await selectRoomWith(fixture(105))
    expect(store.messages).toHaveLength(100)
    expect(store.hasMoreMessages).toBe(true)
  })

  it('a short page means no earlier messages', async () => {
    // 37 条全量返回 → 不满页 → 没有更早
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
    // 150 条:首屏 [m51..m150];更早一页 = 严格早于 m51 的紧邻 50 条 [m1..m50],
    // has_more=false → 前插后全量 [m1..m150],按钮消失。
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
    // 手动喂一页,避免依赖 mock 的 before 解析结果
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
    // 160 条:首屏 [m61..m160];第一次更早页 = [m11..m60](has_more=true)
    // → 第二次 before 必须锚定新的最旧一条 m11,返回 [m1..m10]。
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
      // 首页:m3..m5
      items: [makeMessage('m3', 3), makeMessage('m4', 4), makeMessage('m5', 5)],
      has_more: true,
      next_cursor: 'm3',
    } as never)
    await store.selectRoom('r1')

    // 更早一页:m1/m2 是新消息,m3 与已加载重叠(防御性)→ 去重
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

    // 更早页 has_more=true → 按钮保留
    mockListMessages.mockResolvedValueOnce({
      items: Array.from({ length: 50 }, (_, i) => makeMessage(`e${i + 1}`, i - 1000)),
      has_more: true,
      next_cursor: 'e1',
    } as never)
    await store.loadEarlierMessages('r1')
    expect(store.hasMoreMessages).toBe(true)

    // has_more=false → 按钮消失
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

    await store.loadEarlierMessages('r1') // 并发守卫:不应再发请求
    expect(mockListMessages).toHaveBeenCalledTimes(1)

    resolveFetch({ items: [], has_more: false })
    await first
    expect(store.loadingEarlier).toBe(false)
  })

  it('swallows fetch errors, resets loadingEarlier and keeps hasMoreMessages for retry', async () => {
    const { store } = await selectRoomWith(fixture(150)) // 满页 → hasMore=true
    expect(store.hasMoreMessages).toBe(true)

    mockListMessages.mockRejectedValueOnce(new Error('network down') as never)
    await expect(store.loadEarlierMessages('r1')).resolves.toBeUndefined()
    expect(store.loadingEarlier).toBe(false)
    // 瞬时错误不清 hasMoreMessages —— 按钮保留可重试
    expect(store.hasMoreMessages).toBe(true)
  })

  it('no-ops when there are no messages to anchor a before cursor', async () => {
    const store = useRoomsStore()
    mockGetRoom.mockResolvedValue(makeRoom() as never)
    mockListRoomMembers.mockResolvedValue({ members: [] } as never)
    mockListMessages.mockResolvedValue({ items: [], has_more: false } as never)
    await store.selectRoom('r1')
    await store.loadEarlierMessages('r1')
    expect(mockListMessages).toHaveBeenCalledTimes(1) // 只有 selectRoom 那一次
  })

  it('no-ops when the requested room is not the current room', async () => {
    const { store } = await selectRoomWith(fixture(150), 'r1')
    mockListMessages.mockClear()
    await store.loadEarlierMessages('r-other')
    expect(mockListMessages).not.toHaveBeenCalled()
  })
})
