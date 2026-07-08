import { describe, it, expect } from 'vitest'
import { LEVEL_RANK, LEVEL_ORDER, DEFAULT_LEVEL_RANK, levelRank, sortLevels } from '../agentLevel'

describe('agentLevel', () => {
  describe('LEVEL_RANK', () => {
    it('maps the four Corpit org levels to stable rank values', () => {
      expect(LEVEL_RANK).toEqual({
        CEO: 0,
        VP: 1,
        Manager: 2,
        IC: 3,
      })
    })
  })

  describe('LEVEL_ORDER', () => {
    it('lists levels in display order (C-level first)', () => {
      expect(LEVEL_ORDER).toEqual(['CEO', 'VP', 'Manager', 'IC'])
    })
  })

  describe('DEFAULT_LEVEL_RANK', () => {
    it('is a high number so unknown levels sort last', () => {
      expect(DEFAULT_LEVEL_RANK).toBeGreaterThan(LEVEL_RANK.IC!)
    })
  })

  describe('levelRank', () => {
    it('returns the rank for known levels', () => {
      expect(levelRank('CEO')).toBe(0)
      expect(levelRank('VP')).toBe(1)
      expect(levelRank('Manager')).toBe(2)
      expect(levelRank('IC')).toBe(3)
    })

    it('returns DEFAULT_LEVEL_RANK for unknown levels', () => {
      expect(levelRank('unknown')).toBe(DEFAULT_LEVEL_RANK)
      expect(levelRank('')).toBe(DEFAULT_LEVEL_RANK)
    })
  })

  describe('sortLevels', () => {
    it('sorts known levels by corporate hierarchy', () => {
      const input = ['IC', 'Manager', 'CEO', 'VP']
      expect(sortLevels(input)).toEqual(['CEO', 'VP', 'Manager', 'IC'])
    })

    it('places unknown levels after known ones, preserving stable order', () => {
      const input = ['IC', 'Custom', 'CEO', 'Other']
      const sorted = sortLevels(input)
      expect(sorted.slice(0, 2)).toEqual(['CEO', 'IC'])
      // Unknown levels keep their relative input order at the tail.
      expect(sorted.slice(2)).toEqual(['Custom', 'Other'])
    })

    it('deduplicates identical entries', () => {
      const input = ['IC', 'IC', 'CEO', 'CEO']
      expect(sortLevels(input)).toEqual(['CEO', 'IC'])
    })
  })
})
