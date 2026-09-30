import { pinyin } from 'pinyin-pro'

/** Memoized pinyin forms per name (conversion is not cheap per keystroke). */
const fullCache = new Map<string, string>()
const initialsCache = new Map<string, string>()

function fullPinyin(name: string): string {
  let cached = fullCache.get(name)
  if (cached === undefined) {
    cached = pinyin(name, { toneType: 'none', type: 'array' })
      .join('')
      .toLowerCase()
    fullCache.set(name, cached)
  }
  return cached
}

function initialsPinyin(name: string): string {
  let cached = initialsCache.get(name)
  if (cached === undefined) {
    cached = pinyin(name, { pattern: 'first', toneType: 'none', type: 'array' })
      .join('')
      .toLowerCase()
    initialsCache.set(name, cached)
  }
  return cached
}

/**
 * Match a @-mention query against an agent name by:
 *  1. case-insensitive substring match on the name itself, or
 *  2. the toneless full pinyin transcription (设计师小王 → shejishixiaowang)
 *     containing the query, or
 *  3. the initials of each character (设计师小王 → sjsxw) containing it.
 *
 * An empty query matches (callers usually skip filtering entirely).
 */
export function matchPinyin(name: string, query: string): boolean {
  const q = query.trim().toLowerCase()
  if (!q) return true
  if (name.toLowerCase().includes(q)) return true
  return fullPinyin(name).includes(q) || initialsPinyin(name).includes(q)
}
