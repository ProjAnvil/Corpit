/** Context tools available in the chat box. */
export type ChatContextCommand = 'clear' | 'compact'

/**
 * Recognize the /clear and /compact context commands.
 *
 * Only a leading slash command counts: normal messages that merely mention
 * the word "clear" are sent as-is. Extra arguments are ignored so a trailing
 * space never turns the command into a chat message.
 */
export function parseContextCommand(text: string): ChatContextCommand | null {
  const trimmed = text.trim()
  if (!trimmed.startsWith('/')) return null
  const head = trimmed.split(/\s+/)[0]
  if (head === '/clear') return 'clear'
  if (head === '/compact') return 'compact'
  return null
}
