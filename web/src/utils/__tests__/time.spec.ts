import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest'
import { timeAgo, calendarDayLabel } from '../time'

describe('timeAgo', () => {
  beforeEach(() => {
    // Fix "now" at 2026-01-01T12:00:00Z for deterministic boundary tests.
    vi.useFakeTimers()
    vi.setSystemTime(new Date('2026-01-01T12:00:00Z'))
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  it('returns empty string for empty input', () => {
    expect(timeAgo('')).toBe('')
  })

  it('returns empty string for null-ish input', () => {
    expect(timeAgo(null as unknown as string)).toBe('')
    expect(timeAgo(undefined as unknown as string)).toBe('')
  })

  it('returns "刚刚" for less than 1 minute ago', () => {
    expect(timeAgo(new Date(Date.now() - 30_000).toISOString())).toBe('刚刚')
  })

  it('returns "刚刚" at exactly 0 seconds ago', () => {
    expect(timeAgo(new Date(Date.now()).toISOString())).toBe('刚刚')
  })

  it('returns "N分钟前" for 1-59 minutes', () => {
    expect(timeAgo(new Date(Date.now() - 60_000).toISOString())).toBe('1分钟前')
    expect(timeAgo(new Date(Date.now() - 5 * 60_000).toISOString())).toBe('5分钟前')
    expect(timeAgo(new Date(Date.now() - 59 * 60_000).toISOString())).toBe('59分钟前')
  })

  it('returns "N小时前" for 1-23 hours', () => {
    expect(timeAgo(new Date(Date.now() - 60 * 60_000).toISOString())).toBe('1小时前')
    expect(timeAgo(new Date(Date.now() - 3 * 60 * 60_000).toISOString())).toBe('3小时前')
    expect(timeAgo(new Date(Date.now() - 23 * 60 * 60_000).toISOString())).toBe('23小时前')
  })

  it('returns "N天前" for 24+ hours', () => {
    expect(timeAgo(new Date(Date.now() - 24 * 60 * 60_000).toISOString())).toBe('1天前')
    expect(timeAgo(new Date(Date.now() - 7 * 24 * 60 * 60_000).toISOString())).toBe('7天前')
    expect(timeAgo(new Date(Date.now() - 365 * 24 * 60 * 60_000).toISOString())).toBe('365天前')
  })

  it('handles invalid date strings gracefully', () => {
    // Invalid date → NaN diff → falls through to "刚刚" branch (mins < 1).
    // We accept any non-crashing result; the key contract is no throw.
    const result = timeAgo('not-a-date')
    expect(typeof result).toBe('string')
  })
})

describe('calendarDayLabel (P2 requirement 3 — chat date separator)', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    vi.setSystemTime(new Date(2026, 2, 15, 10, 0, 0)) // 2026-03-15 10:00 local
  })
  afterEach(() => {
    vi.useRealTimers()
  })

  it('returns "今天" for a timestamp later today', () => {
    expect(calendarDayLabel(new Date(2026, 2, 15, 18, 30).toISOString())).toBe('今天')
  })

  it('returns "昨天" for the previous calendar day', () => {
    expect(calendarDayLabel(new Date(2026, 2, 14, 23, 59).toISOString())).toBe('昨天')
  })

  it('returns "M月D日" within the same year', () => {
    expect(calendarDayLabel(new Date(2026, 2, 1, 9, 0).toISOString())).toBe('3月1日')
    expect(calendarDayLabel(new Date(2026, 0, 5, 9, 0).toISOString())).toBe('1月5日')
  })

  it('returns "YYYY年M月D日" across years', () => {
    expect(calendarDayLabel(new Date(2025, 11, 31, 9, 0).toISOString())).toBe('2025年12月31日')
  })

  it('returns "" for empty or invalid input', () => {
    expect(calendarDayLabel('')).toBe('')
    expect(calendarDayLabel('not-a-date')).toBe('')
  })

  it('honors an injected "now" (deterministic without fake timers)', () => {
    const now = new Date(2026, 2, 15, 10, 0, 0)
    expect(calendarDayLabel(new Date(2026, 2, 15, 0, 5).toISOString(), now)).toBe('今天')
    // Two days ago (diff of 2 days) falls into the same-year branch
    expect(calendarDayLabel(new Date(2026, 2, 13, 23, 0).toISOString(), now)).toBe('3月13日')
  })
})
