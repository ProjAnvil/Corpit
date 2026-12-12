import { describe, it, expect, vi, beforeEach } from 'vitest'
import { setActivePinia, createPinia } from 'pinia'

vi.mock('@/api/client', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/api/client')>()
  const auto = Object.fromEntries(Object.keys(actual).map((k) => [k, vi.fn()]))
  return { ...auto, getBootStatus: vi.fn() }
})

import { getBootStatus } from '@/api/client'
import { useBootStore } from '../boot'
import { useCorpStore } from '@/stores/corp'
import type { SSEEvent } from '@/types'

const mockGetBootStatus = vi.mocked(getBootStatus)

function bootEvent(phase: string, extra: Record<string, unknown> = {}): SSEEvent {
  return {
    type: 'agent.boot_state',
    timestamp: '2026-12-12T09:00:00Z',
    agent_id: String(extra.agent_id ?? 'a1'),
    data: {
      agent_id: String(extra.agent_id ?? 'a1'),
      agent_name: String(extra.agent_name ?? 'Alice'),
      phase,
      total: 2,
      pending: extra.pending ?? 1,
      booted: extra.booted ?? 0,
      failed: extra.failed ?? 0,
      running: extra.running ?? true,
      error: extra.error ?? '',
    },
  }
}

describe('boot store', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
  })

  it('loads REST history and reconciles agents when boot already finished', async () => {
    mockGetBootStatus.mockResolvedValue({
      running: false, total: 2, pending: 0, booted: 2, failed: 0,
      events: [
        { agent_id: 'a1', agent_name: 'Alice', phase: 'ready', timestamp: 't1' },
        { agent_id: '', agent_name: '', phase: 'complete', timestamp: 't2' },
      ],
    })
    const spy = vi.spyOn(useCorpStore(), 'fetchAgents').mockResolvedValue(undefined)
    const store = useBootStore()

    await store.load()

    expect(store.loaded).toBe(true)
    expect(store.progress).toBe('2/2')
    expect(store.running).toBe(false)
    expect(store.feed[0]!.phase).toBe('complete')
    expect(spy).toHaveBeenCalledOnce()
  })

  it('tolerates a missing boot status endpoint', async () => {
    mockGetBootStatus.mockRejectedValue(new Error('HTTP 404'))
    const store = useBootStore()
    await store.load()
    expect(store.loaded).toBe(false)
    expect(store.events).toHaveLength(0)
  })

  it('tracks booting then ready and refreshes the agent list', () => {
    const spy = vi.spyOn(useCorpStore(), 'fetchAgents').mockResolvedValue(undefined)
    const store = useBootStore()

    store.ingest(bootEvent('booting'))
    expect(store.running).toBe(true)
    expect(store.pending).toBe(1)
    expect(store.booted).toBe(0)
    expect(spy).not.toHaveBeenCalled()

    store.ingest(bootEvent('ready', { booted: 1, pending: 0 }))
    expect(store.booted).toBe(1)
    expect(store.progress).toBe('1/2')
    expect(store.events.map((e) => e.phase)).toEqual(['booting', 'ready'])
    expect(spy).toHaveBeenCalledOnce()
  })

  it('records a failure with its error message', () => {
    vi.spyOn(useCorpStore(), 'fetchAgents').mockResolvedValue(undefined)
    const store = useBootStore()
    store.ingest(bootEvent('failed', { failed: 1, pending: 0, error: 'mcp dial timeout' }))
    expect(store.failed).toBe(1)
    expect(store.hasFailures).toBe(true)
    expect(store.events[0]!.error).toBe('mcp dial timeout')
  })

  it('refreshes agents on the complete event', () => {
    const spy = vi.spyOn(useCorpStore(), 'fetchAgents').mockResolvedValue(undefined)
    const store = useBootStore()
    store.ingest(bootEvent('complete', { booted: 2, pending: 0, running: false, agent_id: '', agent_name: '' }))
    expect(store.running).toBe(false)
    expect(store.progress).toBe('2/2')
    expect(spy).toHaveBeenCalledOnce()
  })

  it('ignores unrelated SSE events', () => {
    const store = useBootStore()
    store.ingest({ type: 'room.message', timestamp: 't', data: {} })
    expect(store.events).toHaveLength(0)
  })

  it('bounds the history and the visible feed', () => {
    vi.spyOn(useCorpStore(), 'fetchAgents').mockResolvedValue(undefined)
    const store = useBootStore()
    for (let i = 0; i < 105; i++) store.ingest(bootEvent('booting'))
    expect(store.events).toHaveLength(100)
    expect(store.feed).toHaveLength(20)
  })
})
