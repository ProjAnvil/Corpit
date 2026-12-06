// DSN_47 §5.2: single frontend source for per-partner default model hints.
// Must stay in sync with internal/provider DefaultModels (guarded by
// internal/storage/migrations_defaults_test.go on the Go side).
export const PARTNER_MODEL_HINTS: Record<string, string> = {
  anthropic: 'claude-sonnet-4-5',
  openai: 'gpt-4o',
  gemini: 'gemini-2.5-flash',
  ollama: 'llama3',
}

// Known model-id candidates per partner for the agent model combobox
// (suggestions only — free input stays allowed for OpenAI-compatible
// endpoints serving custom models like deepseek/glm/qwen).
export const PARTNER_MODEL_CANDIDATES: Record<string, string[]> = {
  anthropic: [
    'claude-sonnet-4-5',
    'claude-opus-4-1',
    'claude-haiku-4-5',
  ],
  openai: [
    'gpt-4o',
    'gpt-4o-mini',
    'o3-mini',
  ],
  gemini: [
    'gemini-2.5-flash',
    'gemini-2.5-pro',
  ],
  ollama: [
    'llama3',
    'qwen2.5:0.5b',
    'qwen3-embedding:0.6b',
  ],
}

// Retired Claude CLI aliases — unresolvable on every partner since DSN_45;
// the backend treats them as an empty model, the UI warns on input.
export const RETIRED_MODEL_ALIASES = new Set(['sonnet', 'opus', 'haiku'])
