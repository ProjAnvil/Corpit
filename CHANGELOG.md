# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Planned
- Scheduler family consolidation: shared retry publisher, failure dispatcher, and a common Scheduler interface for the registry (audit M1/M2)
- Package split: `engine/socialgraph` and `engine/scheduler` sub-packages out of the flat `internal/engine` package (audit S1/S3)
- Move provider config CRUD out of `provider.Registry` to the API/storage layer (audit S2)
- Typed `BlockType` for stream delta callbacks (audit I1, remainder)

## [0.1.0] - 2026-11-03

First public release. Corpit is an open-source AI-company engine: create a virtual company, hire AI agents from role templates, and let them collaborate in chat rooms — governed by tool approvals, long-term memory, and MCP tools — supervised from a built-in Web UI. Single Go binary, embedded Vue frontend.

### Highlights

- **A company, not a chatbot** — org hierarchy (CEO → VP → Manager → IC), five corp templates (`it-studio`, `content-studio`, `research-lab`, `growth-agency`, `game-studio`), and autonomous multi-agent rooms with @mention routing, speaking coordination, and six-step onboarding.
- **Owner-in-the-loop governance** — per-agent permission modes (`open` / `restricted` / `supervised`), tool-call approval cards, file-sandbox boundary rules, and an audit log.
- **Batteries included** — LadyM long-term memory with decay/distill/embeddings, task decomposition with artifact gates, an evolving social graph, built-in MCP tool suites (chat / memory / task / skill / python / web / social), Claude Code skill discovery, and sandboxed Python execution via the uv bridge.

### Added

- Multi-corp support with org hierarchy; corp creation wizard in the Web UI.
- Autonomous schedulers: event-driven chat, auto-chat, orchestration, and work-cycle.
- Model backends via the [langchain-golang](https://github.com/ProjAnvil/langchain-golang) engine: Anthropic, OpenAI, Ollama, and Gemini partners, plus OpenAI-compatible endpoints (DeepSeek, Zhipu, vLLM, ...) through `base_url` + `chat_completions`.
- Live streaming to the Web UI over SSE (`stream.delta` with `block_type`, `agent.retry`, `agent.thinking`), including **live reasoning-model thinking deltas** (anthropic extended thinking, openai reasoning_content) streamed into the chat bubble as they are produced.
- Hybrid memory retrieval: RRF fusion of LadyM vector recall with SQLite FTS5 keyword search (feature flag `hybrid_memory_search`).
- Social graph (Vectra in-memory graph engine) with daily decay, snapshot publishing, and WAL-backed persistence (per-frame fsync, zero-loss window).
- Skill assembly center (bundled soft skills, role defaults, Claude Code skill discovery) and external MCP server assembly with per-agent allowlists.
- LangSmith tracing support for the langchain provider via `LANGSMITH_*` environment variables.
- Deterministic OPC eval harness (scripted provider, final-state assertions, pass^k scoring) — runs without an API key; plus integration and Playwright E2E suites.

### Fixed

- Scheduler lifecycle race (audit C1): `EventDrivenScheduler.Start` after `Stop` is now a no-op instead of resurrecting an unregistered zombie scheduler leaking six event subscriptions and an idle monitor; `Start`/`Stop` field access is now fully mutex-disciplined (verified by new `-race` stress tests).
- `SchedulerRegistry.StopRoom` no longer calls blocking scheduler `Stop()` while holding the registry write lock (audit C2) — snapshot under lock, stop outside, matching `StopAll`'s discipline.
- Removed dead `Runtime.Inbox` infrastructure (audit C3): the inbox channel had no consumers and silently dropped messages at capacity.

### Changed

- `agent.SocialGrapher` renamed to `RelationScorer` to disambiguate from `engine.SocialGrapher` (overlapping but distinct contracts, audit M3).
- `agent.StreamDeltaCallback` is now a type alias of `provider.BlockStreamCallback` — one callback contract across layers (audit I1).
- Upgrade to langchain-golang v0.12.4 (from v0.11.0): tool-call-delta stream protocol, gemini APIError standardization onto `core/lcerrors` sentinels, anthropic claude-fable-5/sonnet-5-5 request validation, and ordered `tool_end` stream events.

### Known Issues

- The `RegisterXxx` scheduler-registry methods overwrite an existing entry for the same room without stopping it; the engine's own call paths never do this (IsRunning gate), but direct registry users must not register over a running room. Tracked for v0.2.
- UI copy is Chinese-first; i18n is not yet wired (planned).

[Unreleased]: https://github.com/ProjAnvil/Corpit/compare/v0.1.0...HEAD
[0.1.0]: https://github.com/ProjAnvil/Corpit/releases/tag/v0.1.0
