import { describe, it, expect, beforeEach, vi } from 'vitest'
import { setActivePinia, createPinia } from 'pinia'
import { useThinkingStore } from '../thinking'
import { useRoomsStore } from '../rooms'
import { useCorpStore } from '../corp'

// SSE event shape mirroring api/handlers/ws.go's WSEvent envelope.
function sse(type: string, data: unknown, agentId = '', roomId = '') {
  return { type, data, agent_id: agentId, room_id: roomId, timestamp: new Date().toISOString() }
}

describe('thinking store — live reasoning from stream deltas', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.restoreAllMocks()
  })

  it('accumulates thinking-block deltas into a live item with content', () => {
    
    const store = useThinkingStore()
    const handler = captureHandler()

    handler(sse('agent.thinking', { agent_id: 'a1', room_id: 'r1' }, 'a1', 'r1'))
    handler(sse('stream.delta', { block_type: 'thinking', delta: '用户要求继续，' }, 'a1', 'r1'))
    handler(sse('stream.delta', { block_type: 'thinking', delta: '我应该检查任务状态…' }, 'a1', 'r1'))
    handler(sse('stream.delta', { block_type: 'text', delta: '回复正文' }, 'a1', 'r1'))

    expect(store.liveItems).toHaveLength(1)
    expect(store.liveItems[0]!.agent_id).toBe('a1')
    expect(store.liveItems[0]!.thinking_text).toBe('用户要求继续，我应该检查任务状态…')
  })

  it('creates a live item from a thinking delta even without agent.thinking', () => {
    
    const store = useThinkingStore()
    const handler = captureHandler()

    handler(sse('stream.delta', { block_type: 'thinking', delta: '冷启动的推理' }, 'a2', 'r9'))
    expect(store.liveItems).toHaveLength(1)
    expect(store.liveItems[0]!.thinking_text).toBe('冷启动的推理')
  })

  it('caps the accumulated reasoning at 16 KiB (keeps the tail)', () => {
    
    const store = useThinkingStore()
    const handler = captureHandler()

    handler(sse('stream.delta', { block_type: 'thinking', delta: 'x'.repeat(20000) }, 'a3', 'r1'))
    expect(store.liveItems[0]!.thinking_text.length).toBeLessThanOrEqual(16384)
    expect(store.liveItems[0]!.thinking_text.endsWith('x')).toBe(true)
  })

  it('drops the live item on the idle status change', () => {
    
    const store = useThinkingStore()
    const handler = captureHandler()

    handler(sse('stream.delta', { block_type: 'thinking', delta: '推理' }, 'a4', 'r1'))
    handler(sse('agent.status_change', 'idle', 'a4', 'r1'))
    expect(store.liveItems).toHaveLength(0)
  })

  // captureHandler spies on the rooms-store INSTANCE (setup stores have no
  // prototype methods) to grab the handler the thinking store registers on
  // activate(), so tests can feed SSE events directly.
  function captureHandler() {
    let captured: ((evt: { type: string; data: unknown; agent_id?: string; room_id?: string; timestamp: string }) => void) | null = null
    vi.spyOn(useRoomsStore(), 'subscribeEvents').mockImplementation((cb: typeof captured) => {
      captured = cb
      return () => {}
    })
    const corp = useCorpStore()
    corp.agents = [{ id: 'a1', name: 'Alice', role: '', level: '', dept_id: '', provider: '', model: '', status: '', created_at: '' }]
    const store = useThinkingStore()
    store.activate()
    return (evt: { type: string; data: unknown; agent_id?: string; room_id?: string; timestamp: string }) => captured!(evt)
  }
})
