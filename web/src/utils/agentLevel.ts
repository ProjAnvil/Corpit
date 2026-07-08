/**
 * Org-level helpers shared between CreateRoomDialog, DistributionBar and the
 * dashboard metrics layer.
 *
 * Extracted from CreateRoomDialog.vue (DSN_29 §6.4 / §8.4) so that the
 * dashboard distribution chart can render levels in the canonical corporate
 * hierarchy order without duplicating the mapping.
 */

/** Rank used for any level not in LEVEL_RANK (sorts after all known levels). */
export const DEFAULT_LEVEL_RANK = 99

/**
 * LEVEL_RANK maps each Corpit org level to a sortable weight.
 *
 * Mirrors internal/agent/profile.go OrgLevel constants and the agents.level
 * CHECK constraint (DSN_10): CEO → VP → Manager → IC.
 */
export const LEVEL_RANK: Record<string, number> = {
  CEO: 0,
  VP: 1,
  Manager: 2,
  IC: 3,
}

/** Canonical display order of the four known levels. */
export const LEVEL_ORDER: string[] = ['CEO', 'VP', 'Manager', 'IC']

/** Return the rank for a level string; unknown values get DEFAULT_LEVEL_RANK. */
export function levelRank(level: string): number {
  return LEVEL_RANK[level] ?? DEFAULT_LEVEL_RANK
}

/**
 * sortLevels returns the deduplicated input sorted by corporate hierarchy.
 * Unknown levels are appended after known ones, preserving input order.
 */
export function sortLevels(levels: string[]): string[] {
  const seen = new Set<string>()
  for (const l of levels) {
    if (!seen.has(l)) seen.add(l)
  }
  return [...seen].sort((a, b) => {
    const ra = levelRank(a)
    const rb = levelRank(b)
    if (ra !== rb) return ra - rb
    return a.localeCompare(b)
  })
}
