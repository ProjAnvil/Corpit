/**
 * Dashboard metric computations for DSN_29.
 *
 * All functions here are pure (no Vue reactivity, no store access) so they
 * can be unit-tested in isolation and reused by both the dashboard widgets
 * and any future consumer. The dashboard components pass store data in.
 */

import type { Agent, Department, Room } from '@/types'
import { LEVEL_ORDER, levelRank } from '@/utils/agentLevel'
import type { MessagePreview } from '@/stores/rooms'

// --- Types -------------------------------------------------------------------

/** A single slice of the agent-status donut chart. */
export interface StatusSlice {
  /** Stable key: 'idle' | 'thinking' | 'speaking' | 'other'. */
  key: string
  /** Human label (i18n applied by caller). */
  label: string
  /** Number of agents in this slice. */
  count: number
  /** Share of total agents in [0, 1]; never NaN (0 when total is 0). */
  fraction: number
  /** daisyUI SVG utility class, e.g. "stroke-success" (DSN_29 §9.1 spike: Level 0). */
  colorClass: string
}

/** A single row of the distribution bar chart (level or department). */
export interface DistributionSlice {
  /** Stable key (level string or department id). */
  key: string
  /** Human label. */
  label: string
  /** Number of agents in this bucket. */
  count: number
  /** Share of total in [0, 1]. */
  fraction: number
}

export interface StatusDistribution {
  total: number
  slices: StatusSlice[]
}

export interface RoomTypeSplit {
  group: number
  direct: number
  total: number
}

// --- Constants ---------------------------------------------------------------

/**
 * Ordered known statuses with their display meta.
 *
 * DSN_29 §6.3: the API returns idle / thinking / speaking ~99% of the time;
 * working / reporting / offline / empty fall into the synthesized "other"
 * bucket so the chart never crashes on unexpected values.
 */
interface StatusMeta {
  key: string
  label: string
  colorClass: string
}

const STATUS_META: StatusMeta[] = [
  { key: 'idle', label: '空闲', colorClass: 'stroke-success' },
  { key: 'thinking', label: '思考中', colorClass: 'stroke-warning' },
  { key: 'speaking', label: '发言中', colorClass: 'stroke-info' },
]

const KNOWN_STATUSES = new Set(STATUS_META.map((s) => s.key))

// --- Status distribution -----------------------------------------------------

/**
 * Group agents into idle / thinking / speaking / other slices.
 *
 * Known statuses always emit a slice (even when count is 0) so the legend
 * stays stable; "other" is only emitted when there are agents with unknown
 * statuses.
 */
export function computeStatusDistribution(agents: Agent[]): StatusDistribution {
  const total = agents.length
  if (total === 0) return { total: 0, slices: [] }

  const counts = new Map<string, number>()
  let otherCount = 0

  for (const a of agents) {
    const status = a.status ?? ''
    if (KNOWN_STATUSES.has(status)) {
      counts.set(status, (counts.get(status) ?? 0) + 1)
    } else {
      otherCount++
    }
  }

  const slices: StatusSlice[] = STATUS_META.map((meta) => {
    const count = counts.get(meta.key) ?? 0
    return {
      key: meta.key,
      label: meta.label,
      count,
      fraction: count / total,
      colorClass: meta.colorClass,
    }
  })

  if (otherCount > 0) {
    slices.push({
      key: 'other',
      label: '其他',
      count: otherCount,
      fraction: otherCount / total,
      colorClass: 'stroke-base-content/30',
    })
  }

  return { total, slices }
}

// --- Level distribution ------------------------------------------------------

/**
 * Group agents by org level, sorted by corporate hierarchy (CEO → VP → Manager → IC),
 * unknown levels appended after known ones. Zero-count levels are omitted.
 */
export function computeLevelDistribution(agents: Agent[]): DistributionSlice[] {
  const total = agents.length
  if (total === 0) return []

  const counts = new Map<string, number>()
  for (const a of agents) {
    const level = a.level ?? ''
    if (level) {
      counts.set(level, (counts.get(level) ?? 0) + 1)
    }
  }

  // Build the ordered key list: known levels first, then any unknown keys.
  const knownPresent = LEVEL_ORDER.filter((l) => counts.has(l))
  const unknownKeys = [...counts.keys()]
    .filter((k) => !LEVEL_ORDER.includes(k))
    .sort((a, b) => levelRank(a) - levelRank(b) || a.localeCompare(b))
  const orderedKeys = [...knownPresent, ...unknownKeys]

  return orderedKeys.map((key) => {
    const count = counts.get(key) ?? 0
    return { key, label: key, count, fraction: count / total }
  })
}

// --- Department distribution -------------------------------------------------

/** Sentinel key for agents whose dept_id is empty / missing. */
export const UNASSIGNED_DEPT_KEY = '__unassigned__'

/**
 * Group agents by department, joining department names. Agents with empty
 * dept_id land in the "__unassigned__" bucket. Sorted by descending count.
 */
export function computeDeptDistribution(
  agents: Agent[],
  departments: Department[],
): DistributionSlice[] {
  const total = agents.length
  if (total === 0) return []

  const nameById = new Map<string, string>()
  for (const d of departments) {
    nameById.set(d.id, d.name)
  }

  const counts = new Map<string, number>()
  for (const a of agents) {
    const deptId = a.dept_id ?? ''
    const key = deptId === '' ? UNASSIGNED_DEPT_KEY : deptId
    counts.set(key, (counts.get(key) ?? 0) + 1)
  }

  return [...counts.entries()]
    .map(([key, count]) => {
      const label = key === UNASSIGNED_DEPT_KEY
        ? '未分配'
        : (nameById.get(key) ?? key)
      return { key, label, count, fraction: count / total }
    })
    .sort((a, b) => b.count - a.count || a.label.localeCompare(b.label))
}

// --- Room type split ---------------------------------------------------------

/** Split rooms into group vs direct counts. */
export function computeRoomTypeDistribution(rooms: Room[]): RoomTypeSplit {
  let group = 0
  let direct = 0
  for (const r of rooms) {
    if (r.room_type === 'direct') direct++
    else group++
  }
  return { group, direct, total: rooms.length }
}

// --- Active agent count ------------------------------------------------------

/**
 * Count agents whose status is anything other than "idle".
 *
 * Per DSN_29 §3.2: active = agents.filter(a => a.status !== 'idle'). Unknown
 * statuses (working / reporting / offline / empty) count as active because
 * they are, by definition, not idle.
 */
export function computeActiveAgentCount(agents: Agent[]): number {
  return agents.filter((a) => (a.status ?? '') !== 'idle').length
}

// --- Recent activity ---------------------------------------------------------

/**
 * Find the most recent message timestamp across all room last-message previews.
 *
 * Used by the Hero pulse (DSN_29 §6.1 fallback): instead of "today's message count"
 * we display "last active N minutes ago", derived from this timestamp.
 *
 * Returns null when the map is empty or all timestamps are invalid.
 */
export function computeRecentActivity(
  lastMessages: Map<string, MessagePreview>,
): Date | null {
  let best: Date | null = null
  for (const preview of lastMessages.values()) {
    const ts = new Date(preview.created_at).getTime()
    if (Number.isNaN(ts)) continue
    if (best === null || ts > best.getTime()) {
      best = new Date(ts)
    }
  }
  return best
}

// --- Days since --------------------------------------------------------------

/**
 * Whole-day floor of the elapsed time since the given ISO timestamp.
 * Never negative; 0 for empty input or future dates.
 */
export function daysSince(isoDate: string): number {
  if (!isoDate) return 0
  const diff = Date.now() - new Date(isoDate).getTime()
  if (Number.isNaN(diff) || diff < 0) return 0
  return Math.floor(diff / 86_400_000)
}
