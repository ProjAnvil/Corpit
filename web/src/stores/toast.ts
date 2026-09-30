import { ref } from 'vue'
import { defineStore } from 'pinia'

export type ToastType = 'info' | 'success' | 'error'

export interface ToastItem {
  id: number
  type: ToastType
  message: string
}

/** Max simultaneous toasts; oldest is dropped beyond this. */
const MAX_TOASTS = 3

export const useToastStore = defineStore('toast', () => {
  const toasts = ref<ToastItem[]>([])

  let nextId = 1
  /** id → timer handle, so an evicted toast's timer can be cleared. */
  const timers = new Map<number, ReturnType<typeof setTimeout>>()

  function remove(id: number) {
    const timer = timers.get(id)
    if (timer !== undefined) {
      clearTimeout(timer)
      timers.delete(id)
    }
    toasts.value = toasts.value.filter((t) => t.id !== id)
  }

  /**
   * Push a toast. Auto-removed after `duration` ms; when more than
   * MAX_TOASTS are visible the oldest is dropped (and its timer cleared).
   */
  function push(message: string, type: ToastType = 'info', duration = 4000) {
    const id = nextId++
    toasts.value.push({ id, type, message })
    while (toasts.value.length > MAX_TOASTS) {
      const oldest = toasts.value.shift()
      if (!oldest) break
      const timer = timers.get(oldest.id)
      if (timer !== undefined) {
        clearTimeout(timer)
        timers.delete(oldest.id)
      }
    }
    timers.set(
      id,
      setTimeout(() => {
        timers.delete(id)
        toasts.value = toasts.value.filter((t) => t.id !== id)
      }, duration),
    )
    return id
  }

  return { toasts, push, remove }
})
