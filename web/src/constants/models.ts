// DSN_47 §5.2: single frontend source for per-partner default model hints.
// Must stay in sync with internal/provider DefaultModels (guarded by
// internal/storage/migrations_defaults_test.go on the Go side).
export const PARTNER_MODEL_HINTS: Record<string, string> = {
  anthropic: 'claude-sonnet-4-5',
  openai: 'gpt-4o',
  gemini: 'gemini-2.5-flash',
  ollama: 'llama3',
}
