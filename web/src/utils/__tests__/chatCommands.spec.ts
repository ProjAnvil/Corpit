import { describe, it, expect } from 'vitest'
import { parseContextCommand } from '../chatCommands'

describe('parseContextCommand', () => {
  it.each([
    ['/clear', 'clear'],
    ['  /clear  ', 'clear'],
    ['/compact', 'compact'],
    ['/compact   ', 'compact'],
  ])('recognizes %j as %s', (input, expected) => {
    expect(parseContextCommand(input)).toBe(expected)
  })

  it('ignores trailing arguments so the command never becomes a chat message', () => {
    expect(parseContextCommand('/clear now')).toBe('clear')
  })

  it.each(['', 'hello', 'please clear this', '/', '/clearx', '/compacted', 'clear /compact'])(
    'returns null for %j',
    (input) => {
      expect(parseContextCommand(input)).toBeNull()
    },
  )
})
