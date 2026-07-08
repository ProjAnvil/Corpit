/**
 * Relative-time formatting helpers shared across the dashboard and room cards.
 *
 * Extracted from RoomCard.vue (DSN_29 §8.4) so that ActivityFeed and other
 * dashboard widgets can reuse the exact same boundary semantics.
 */

/**
 * timeAgo renders a coarse relative-time string for the given ISO timestamp.
 *
 * Buckets (mirroring the original RoomCard implementation):
 *   - < 1 min  → "刚刚"
 *   - < 60 min → "N分钟前"
 *   - < 24 h   → "N小时前"
 *   - ≥ 24 h   → "N天前"
 *
 * Returns an empty string when the input is falsy so callers can render
 * `{{ timeAgo(x) || fallback }}` without extra guards.
 */
export function timeAgo(dateStr: string): string {
  if (!dateStr) return ''
  const diff = Date.now() - new Date(dateStr).getTime()
  const mins = Math.floor(diff / 60000)
  if (mins < 1) return '刚刚'
  if (mins < 60) return `${mins}分钟前`
  const hours = Math.floor(mins / 60)
  if (hours < 24) return `${hours}小时前`
  return `${Math.floor(hours / 24)}天前`
}
