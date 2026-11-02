/**
 * Relative-time formatting helpers shared across the dashboard and chat views.
 *
 * Originally extracted from the retired RoomCard.vue (DSN_29 §8.4); current
 * consumers are DashboardView / DashboardHero widgets and MessageBubble
 * (chat date separators).
 */

/**
 * timeAgo renders a coarse relative-time string for the given ISO timestamp.
 *
 * Buckets:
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

/**
 * calendarDayLabel (P2 requirement 3) renders the chat date-separator label:
 *   same day   → "今天"
 *   yesterday  → "昨天"
 *   same year  → "M月D日"
 *   other year → "YYYY年M月D日"
 *
 * Day boundaries use local calendar days (not 24h deltas) so "昨天" survives
 * DST shifts. Empty/invalid input returns '' so callers can skip the divider.
 */
export function calendarDayLabel(dateStr: string, now: Date = new Date()): string {
  if (!dateStr) return ''
  const d = new Date(dateStr)
  if (isNaN(d.getTime())) return ''
  const dayKey = (x: Date) => x.getFullYear() * 10000 + (x.getMonth() + 1) * 100 + x.getDate()
  const diffDays = dayKey(now) - dayKey(d)
  if (diffDays === 0) return '今天'
  if (diffDays === 1) return '昨天'
  const sameYear = d.getFullYear() === now.getFullYear()
  if (sameYear) return `${d.getMonth() + 1}月${d.getDate()}日`
  return `${d.getFullYear()}年${d.getMonth() + 1}月${d.getDate()}日`
}
