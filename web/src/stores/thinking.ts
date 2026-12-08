import { computed, ref } from 'vue'
import { defineStore } from 'pinia'
import { getDecision, listDecisions } from '@/api/client'
import { useCorpStore } from '@/stores/corp'
import { useRoomsStore } from '@/stores/rooms'
import type { DecisionListResponse, DecisionRecord, DecisionRecordDetail, DecisionStats, DecisionType, SSEEvent } from '@/types'

interface ThinkingFilters {
  agent_id: string
  room_id: string
  decision: DecisionType | ''
  date_from: string
  date_to: string
}

interface LiveThinkingItem {
  key: string
  agent_id: string
  agent_name: string
  room_id: string
  room_name: string
  trigger_content: string
  started_at: string
  /** Live reasoning text accumulated from stream.delta (block_type=thinking). */
  thinking_text: string
}

export const useThinkingStore = defineStore('thinking', () => {
  const corpStore = useCorpStore()
  const roomsStore = useRoomsStore()

  const filters = ref<ThinkingFilters>({ agent_id: '', room_id: '', decision: '', date_from: '', date_to: '' })
  const records = ref<DecisionRecord[]>([])
  const liveThinking = ref<Map<string, LiveThinkingItem>>(new Map())
  const selectedRecord = ref<DecisionRecordDetail | null>(null)
  const nextCursor = ref('')
  const hasMore = ref(false)
  const loading = ref(false)
  const detailLoading = ref(false)
  const error = ref('')
  const stats = ref<DecisionStats | null>(null)

  let unsubscribe: (() => void) | null = null

  const liveItems = computed(() => [...liveThinking.value.values()].sort((a, b) => b.started_at.localeCompare(a.started_at)))

  async function fetchRecords(reset = true) {
    loading.value = true
    error.value = ''
    try {
      const params = requestParams(reset ? '' : nextCursor.value)
      const res: DecisionListResponse = await listDecisions(params)
      records.value = sortRecords(reset ? res.items : [...records.value, ...res.items])
      nextCursor.value = res.next_cursor ?? ''
      hasMore.value = res.has_more
      if (res.stats) stats.value = res.stats
      const firstRecord = records.value[0]
      if (!selectedRecord.value && firstRecord) {
        await selectRecord(firstRecord.id)
      }
    } catch (e) {
      error.value = (e as Error).message
    } finally {
      loading.value = false
    }
  }

  async function selectRecord(id: string) {
    detailLoading.value = true
    try {
      selectedRecord.value = await getDecision(id)
    } catch (e) {
      error.value = (e as Error).message
    } finally {
      detailLoading.value = false
    }
  }

  function setFilters(next: Partial<ThinkingFilters>) {
    filters.value = { ...filters.value, ...next }
    selectedRecord.value = null
    return fetchRecords(true)
  }

  function activate() {
    if (!unsubscribe) unsubscribe = roomsStore.subscribeEvents(handleSSEEvent)
    return fetchRecords(true)
  }

  function deactivate() {
    unsubscribe?.()
    unsubscribe = null
  }

  function handleSSEEvent(evt: SSEEvent) {
    const data = asRecord(evt.data)
    if (evt.type === 'agent.thinking') {
      const agentId = valueAsString(evt.agent_id ?? data?.agent_id ?? data?.AgentID)
      const roomId = valueAsString(evt.room_id ?? data?.room_id ?? data?.RoomID)
      if (!agentId) return
      const key = `${agentId}:${roomId || 'unknown'}`
      const next = new Map(liveThinking.value)
      next.set(key, {
        key,
        agent_id: agentId,
        agent_name: corpStore.agentName(agentId),
        room_id: roomId,
        room_name: roomName(roomId),
        trigger_content: valueAsString(data?.trigger_content ?? data?.content ?? ''),
        started_at: new Date().toISOString(),
        thinking_text: liveThinking.value.get(key)?.thinking_text ?? '',
      })
      liveThinking.value = next
      window.setTimeout(() => {
        const current = new Map(liveThinking.value)
        current.delete(key)
        liveThinking.value = current
      }, 120_000)
      return
    }

    // Live reasoning content: the model's thinking blocks stream through
    // stream.delta (block_type=thinking). Accumulate them into the live
    // item so the thinking page shows the actual process, not just a pulse.
    if (evt.type === 'stream.delta' && data?.block_type === 'thinking') {
      const agentId = valueAsString(evt.agent_id ?? data?.agent_id)
      if (!agentId) return
      const roomId = valueAsString(evt.room_id ?? data?.room_id)
      const key = `${agentId}:${roomId || 'unknown'}`
      const delta = valueAsString(data?.delta)
      if (!delta) return
      const next = new Map(liveThinking.value)
      const existing = next.get(key)
      if (existing) {
        // Cap at 16 KiB so a runaway reasoning stream cannot grow the
        // store unbounded; the head is what matters for a live preview.
        const merged = (existing.thinking_text + delta).slice(-16384)
        next.set(key, { ...existing, thinking_text: merged })
      } else {
        next.set(key, {
          key,
          agent_id: agentId,
          agent_name: corpStore.agentName(agentId),
          room_id: roomId,
          room_name: roomName(roomId),
          trigger_content: '',
          started_at: new Date().toISOString(),
          thinking_text: delta.slice(-16384),
        })
      }
      liveThinking.value = next
      return
    }

    if (evt.type === 'agent.participation' && data) {
      const record = normalizeDecisionRecord(data)
      if (!record.id) return
      const key = `${record.agent_id}:${record.room_id || 'unknown'}`
      const current = new Map(liveThinking.value)
      current.delete(key)
      liveThinking.value = current
      if (!matchesFilters(record)) return
      if (!records.value.some((item) => item.id === record.id)) {
        records.value = sortRecords([record, ...records.value])
      }
      if (selectedRecord.value?.id === record.id) {
        selectedRecord.value = { ...record }
      }
    }

    if (evt.type === 'agent.status_change') {
      const agentId = evt.agent_id ?? ''
      const status = typeof evt.data === 'string' ? evt.data : ''
      if (agentId && status === 'idle') {
        const current = new Map(liveThinking.value)
        for (const key of current.keys()) {
          if (key.startsWith(`${agentId}:`)) current.delete(key)
        }
        liveThinking.value = current
      }
    }
  }

  function requestParams(cursor: string) {
    return {
      agent_id: filters.value.agent_id || undefined,
      room_id: filters.value.room_id || undefined,
      decision: filters.value.decision || undefined,
      date_from: toRFC3339(filters.value.date_from),
      date_to: toRFC3339(filters.value.date_to),
      cursor: cursor || undefined,
      limit: 50,
    }
  }

  function matchesFilters(record: DecisionRecord): boolean {
    if (filters.value.agent_id && record.agent_id !== filters.value.agent_id) return false
    if (filters.value.room_id && record.room_id !== filters.value.room_id) return false
    if (filters.value.decision && record.decision !== filters.value.decision) return false
    if (filters.value.date_from && record.created_at < filters.value.date_from) return false
    if (filters.value.date_to && record.created_at > filters.value.date_to) return false
    return true
  }

  function roomName(roomId: string): string {
    return roomsStore.rooms.find((room) => room.id === roomId)?.name || roomId.slice(0, 8) || '未知房间'
  }

  return {
    filters,
    records,
    liveItems,
    selectedRecord,
    stats,
    nextCursor,
    hasMore,
    loading,
    detailLoading,
    error,
    fetchRecords,
    selectRecord,
    setFilters,
    activate,
    deactivate,
  }
})

function asRecord(value: unknown): Record<string, unknown> | undefined {
  return value != null && typeof value === 'object' ? (value as Record<string, unknown>) : undefined
}

function valueAsString(value: unknown): string {
  return value == null ? '' : String(value)
}

function valueAsNumber(value: unknown): number {
  const parsed = Number(value)
  return Number.isFinite(parsed) ? parsed : 0
}

function normalizeDate(value: unknown): string {
  const raw = valueAsString(value)
  if (!raw || raw.startsWith('0001-')) return new Date().toISOString()
  return raw
}

function normalizeDecisionRecord(raw: Record<string, unknown>): DecisionRecord {
  return {
    id: valueAsString(raw.id ?? raw.ID),
    event_id: valueAsString(raw.event_id ?? raw.EventID),
    agent_id: valueAsString(raw.agent_id ?? raw.AgentID),
    room_id: valueAsString(raw.room_id ?? raw.RoomID),
    graph_score: valueAsNumber(raw.graph_score ?? raw.GraphScore),
    semantic_score: valueAsNumber(raw.semantic_score ?? raw.SemanticScore),
    topic_score: valueAsNumber(raw.topic_score ?? raw.TopicScore),
    composite_score: valueAsNumber(raw.composite_score ?? raw.CompositeScore),
    decision: valueAsString(raw.decision ?? raw.Decision) as DecisionType,
    monologue_action: valueAsString(raw.monologue_action ?? raw.MonologueAction) as DecisionRecord['monologue_action'],
    final_action: valueAsString(raw.final_action ?? raw.FinalAction) as DecisionRecord['final_action'],
    reasoning: valueAsString(raw.reasoning ?? raw.Reasoning),
    thinking_text: valueAsString(raw.thinking_text ?? raw.ThinkingText ?? raw.Thinking ?? raw.thinking),
    created_at: normalizeDate(raw.created_at ?? raw.CreatedAt),
    engine: valueAsString(raw.engine ?? raw.Engine),
    engine_probability: valueAsNumber(raw.engine_probability ?? raw.EngineProbability),
    engine_mode: valueAsString(raw.engine_mode ?? raw.EngineMode) as DecisionRecord['engine_mode'],
    engine_latency_ms: valueAsNumber(raw.engine_latency_ms ?? raw.EngineLatencyMs),
  }
}

// The thinking feed is reverse-chronological. The API already returns
// created_at DESC, but SSE records arrive out of band and cursor pages append
// older rows, so sort again after every mutation. id breaks timestamp ties.
function sortRecords(items: DecisionRecord[]): DecisionRecord[] {
  return [...items].sort((a, b) => {
    const byTime = b.created_at.localeCompare(a.created_at)
    if (byTime !== 0) return byTime
    return b.id.localeCompare(a.id)
  })
}

function toRFC3339(value: string): string | undefined {
  if (!value) return undefined
  if (value.endsWith('Z')) return value
  const parsed = new Date(value)
  if (Number.isNaN(parsed.getTime())) return value
  return parsed.toISOString()
}