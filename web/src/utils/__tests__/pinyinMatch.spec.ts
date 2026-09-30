import { describe, it, expect } from 'vitest'
import { matchPinyin } from '../pinyinMatch'

describe('matchPinyin', () => {
  describe('name itself (case-insensitive substring)', () => {
    it('matches an ASCII substring of the name', () => {
      expect(matchPinyin('Alice', 'ali')).toBe(true)
    })

    it('is case-insensitive on the query', () => {
      expect(matchPinyin('Alice', 'ALI')).toBe(true)
    })

    it('does not match unrelated names', () => {
      expect(matchPinyin('Alice', 'bob')).toBe(false)
    })
  })

  describe('full pinyin (no tones)', () => {
    it('matches a pinyin prefix', () => {
      // 设计师小王 → shejishixiaowang
      expect(matchPinyin('设计师小王', 'sheji')).toBe(true)
    })

    it('matches a pinyin substring in the middle', () => {
      expect(matchPinyin('设计师小王', 'xiaowang')).toBe(true)
    })

    it('matches the complete pinyin', () => {
      expect(matchPinyin('设计师小王', 'shejishixiaowang')).toBe(true)
    })

    it('does not match a typo', () => {
      expect(matchPinyin('设计师小王', 'wnag')).toBe(false)
    })
  })

  describe('initials', () => {
    it('matches the initials of all characters', () => {
      // 设计师小王 → sjsxw
      expect(matchPinyin('设计师小王', 'sjsxw')).toBe(true)
    })

    it('matches an initials substring', () => {
      // jsxw ⊂ sjsxw
      expect(matchPinyin('设计师小王', 'jsxw')).toBe(true)
    })

    it('does not match initials out of order', () => {
      expect(matchPinyin('设计师小王', 'xwjs')).toBe(false)
    })
  })

  describe('edge cases', () => {
    it('empty query matches everything', () => {
      expect(matchPinyin('任何人', '')).toBe(true)
    })

    it('mixed Chinese and ASCII names still work', () => {
      // 王小明 → wangxiaoming / wxm
      expect(matchPinyin('王小明', 'wxm')).toBe(true)
      expect(matchPinyin('王小明', 'wangxiao')).toBe(true)
      expect(matchPinyin('王小明', 'ming')).toBe(true)
    })

    it('query with uppercase still matches pinyin', () => {
      expect(matchPinyin('王小明', 'WXM')).toBe(true)
    })
  })
})
