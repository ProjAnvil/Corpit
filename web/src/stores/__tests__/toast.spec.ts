import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { setActivePinia, createPinia } from 'pinia'
import { useToastStore } from '../toast'

describe('useToastStore', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.useFakeTimers()
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  it('push adds a toast with default type info', () => {
    const store = useToastStore()
    store.push('hello')
    expect(store.toasts).toHaveLength(1)
    expect(store.toasts[0]!.message).toBe('hello')
    expect(store.toasts[0]!.type).toBe('info')
    expect(typeof store.toasts[0]!.id).toBe('number')
  })

  it('push accepts explicit type', () => {
    const store = useToastStore()
    store.push('boom', 'error')
    expect(store.toasts[0]!.type).toBe('error')
  })

  it('auto-expires a toast after its duration', () => {
    const store = useToastStore()
    store.push('bye', 'info', 4000)
    expect(store.toasts).toHaveLength(1)

    vi.advanceTimersByTime(3999)
    expect(store.toasts).toHaveLength(1)

    vi.advanceTimersByTime(1)
    expect(store.toasts).toHaveLength(0)
  })

  it('each toast expires on its own schedule', () => {
    const store = useToastStore()
    store.push('first', 'info', 1000)
    store.push('second', 'info', 5000)

    vi.advanceTimersByTime(1000)
    expect(store.toasts).toHaveLength(1)
    expect(store.toasts[0]!.message).toBe('second')

    vi.advanceTimersByTime(4000)
    expect(store.toasts).toHaveLength(0)
  })

  it('keeps at most 3 toasts, dropping the oldest', () => {
    const store = useToastStore()
    store.push('a')
    store.push('b')
    store.push('c')
    store.push('d')
    expect(store.toasts.map((t) => t.message)).toEqual(['b', 'c', 'd'])
  })

  it('dropping an evicted toast also clears its timer (no late splice of successors)', () => {
    const store = useToastStore()
    // 'a' would expire at t=4000 but is evicted at push-time of 'd'
    store.push('a', 'info', 4000)
    store.push('b', 'info', 9000)
    store.push('c', 'info', 9000)
    store.push('d', 'info', 9000)
    expect(store.toasts.map((t) => t.message)).toEqual(['b', 'c', 'd'])

    // At t=4000 the evicted 'a' timer fires; it must NOT remove 'b'
    vi.advanceTimersByTime(4000)
    expect(store.toasts.map((t) => t.message)).toEqual(['b', 'c', 'd'])

    vi.advanceTimersByTime(5000)
    expect(store.toasts).toHaveLength(0)
  })

  it('remove deletes a specific toast by id', () => {
    const store = useToastStore()
    store.push('keep')
    const id = store.toasts[0]!.id
    store.push('drop')
    const dropId = store.toasts[1]!.id

    store.remove(dropId)
    expect(store.toasts.map((t) => t.id)).toEqual([id])
  })
})
