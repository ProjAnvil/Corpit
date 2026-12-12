import { ref, computed } from 'vue'
import { defineStore } from 'pinia'
import { getBootStatus } from '@/api/client'
import { useCorpStore } from '@/stores/corp'
import type { BootEvent, BootStatus, SSEEvent } from '@/types'

const MAX_EVENTS = 100

/**
 * Asynchronous agent boot state. The engine reports running before agent
 * runtimes exist, so the UI reads the REST history once and then follows
 * agent.boot_state events. Every ready/failed event refreshes the agent list
 * to turn the avatar dot from yellow to green (or keep it yellow on failure).
 */
export const useBootStore = defineStore('boot', () => {
  const events = ref<BootEvent[]>([])
  const total = ref(0)
  const pending = ref(0)
  const booted = ref(0)
  const failed = ref(0)
  const running = ref(false)
  const loaded = ref(false)

  const settled = computed(() => booted.value + failed.value)
  const progress = computed(() => `${settled.value}/${total.value}`)
  const hasFailures = computed(() => failed.value > 0)
  /** Newest first, bounded for the feed. */
  const feed = computed(() => [...events.value].reverse().slice(0, 20))

  function applyStatus(s: BootStatus) {
    total.value = s.total ?? 0
    pending.value = s.pending ?? 0
    booted.value = s.booted ?? 0
    failed.value = s.failed ?? 0
    running.value = Boolean(s.running)
    events.value = (s.events ?? []).slice(-MAX_EVENTS)
  }

  async function load() {
    try {
      const s = await getBootStatus()
      applyStatus(s)
      loaded.value = true
      // Boot may have finished before SSE connected. Reconcile the dots.
      if (!s.running) await useCorpStore().fetchAgents()
    } catch {
      // An older binary has no /boot/status endpoint; SSE still works.
    }
  }

  function ingest(evt: SSEEvent) {
    if (evt.type !== 'agent.boot_state') return
    const d = (evt.data ?? {}) as Record<string, unknown>
    const phase = String(d.phase ?? '')
    events.value.push({
      agent_id: String(d.agent_id ?? evt.agent_id ?? ''),
      agent_name: String(d.agent_name ?? ''),
      phase,
      error: d.error ? String(d.error) : undefined,
      timestamp: evt.timestamp,
    })
    if (events.value.length > MAX_EVENTS) {
      events.value.splice(0, events.value.length - MAX_EVENTS)
    }
    if (d.total !== undefined) total.value = Number(d.total) || 0
    if (d.pending !== undefined) pending.value = Number(d.pending) || 0
    if (d.booted !== undefined) booted.value = Number(d.booted) || 0
    if (d.failed !== undefined) failed.value = Number(d.failed) || 0
    if (d.running !== undefined) running.value = Boolean(d.running)
    if (phase === 'ready' || phase === 'failed' || phase === 'complete') {
      useCorpStore().fetchAgents().catch(() => {})
    }
  }

  return {
    events, total, pending, booted, failed, running, loaded,
    settled, progress, hasFailures, feed,
    applyStatus, load, ingest,
  }
})
