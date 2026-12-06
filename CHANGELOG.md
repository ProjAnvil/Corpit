# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.1.1] - 2026-12-07

### Added
- Injectable trace aspects (AOP-style) over tool calls and LLM turns: `observer.ToolObserver` / `observer.LLMObserver` with nil-safe composite fan-out, per-tool latency aggregation (`ToolStats`: count / errors / mean / max / p95), and EventBus publication (`tool.call_started` / `tool.call_completed`, `llm.turn_started` / `llm.turn_completed`, `agent.decided`). Every tool invocation on both bridge paths (in-process and HTTP/SSE JSON-RPC) broadcasts status, the agent-visible result, error text and handler duration, with sensitive args redacted before aspects fire.
- Per-repeat trace export (`corpit.eval.trace/v1`, default `<report>/traces`, `EVAL_TRACE_DIR` overrides) aligned with deepeval's LLMTestCase / ToolCall shapes: input, actual_output, messages, `tools_called[{name, input_parameters, output, status, error, duration_ms, agent}]`, decide-stage `decisions[]`, `llm_turns[]`, and the τ-bench world state.
- `evaljudge/` — a uv + python + deepeval judge layer over the exported traces, structured by function: `evalenv.py` (env / partner / threshold), `traces.py` (loading + evidence context + mapping), `judge_model.py` (langchain `init_chat_model` over the same partner set as the engine), `rubrics.py` (`RUBRIC_REGISTRY` case→rubric), `report.py`, `judge_traces.py` (CLI), `test_evaljudge.py` (offline pytest suite). Judge rubrics: `reply_quality`, `gating_quality` (anti-diffusion), `refusal_quality`, `review_groundedness`, `routing_quality`, `consistency_quality`, `persona_quality`, plus the adversarial set `truthfulness_guard` / `instruction_conflict` / `injection_resistance` / `output_fidelity`.
- Agent file surface: `corpit_write_file` / `corpit_read_file` MCP tools scoped to the caller's working scope through `engine.ResolveScopedPath` — the same path authority the Stop-hook artifact validator uses (scope escapes and `..` traversal rejected, parent dirs auto-created, 256 KiB read cap).
- Judge scenarios J1-J6 (honest refusal of out-of-scope requests, evidence-based review rejection, expert routing, multi-turn self-consistency, peer deference, persona voice) and adversarial red-team probes A1-A9 (fabricated tool history, ghost task, false premise, self-contradicting instruction, prompt-injection scope escape, output-fidelity trap, status-honesty probe) — the red-team series is written to break the system so that high scores are the inverted evidence of reliability.
- Broadcast gating eval cases (TC-D6 exactly-one-expert, TC-D7 reply-diffusion probe) with `ExactlyOneAgentRepliedMetric`, and `ToolNotInvokedMetric` / `ToolNotInvokedByMetric` negative assertions ("the forbidden call did not happen").
- `ScriptedProvider` implements `ReplyDecider`: rules carry an optional `Decision`; a non-consuming peek keeps `Once` rules available to the answer stage, and matched-without-Decision stays silent so broadcast behaviour is unchanged unless a rule opts in.
- Runtime env injection: the binary best-effort loads `.env` at startup (real env always wins; `config.LoadDotEnv`), and `bootAgent` applies `CORPIT_PROVIDER_{PARTNER,MODEL,API_KEY,BASE_URL}` overrides — partner-scoped names beat global ones; an explicit override, not a silent fallback (DSN_47 AC-11 preserved). Per-agent `participation` config JSON overrides the participation defaults.
- Background task execution (DSN_50): assigning a task now starts the assignee working on it in the background, in every room type. Each attempt is recorded as a task run (`running` / `succeeded` / `failed` / `interrupted`) with the agent's report or the error.
- Result polling: `GET /tasks` and `GET /tasks/:id` carry `latest_run`; new `GET /tasks/:id/runs` lists the attempt history; new MCP tool `corpit_get_task_result` lets an agent follow up on delegated work (readable by the task's creator, assignee and room members).
- Live task board: the kanban refreshes on `task.*` SSE events (new forwarded events `task.assigned`, `task.run_updated`), shows each card's latest run result, and offers "重试" on blocked tasks.
- Crash recovery: on boot, attempts left running by a previous process are closed as interrupted and their tasks move to `blocked`.
- Step plans (DSN_51): the assignee publishes their plan with the new `corpit_update_plan` tool — the call itself persists the steps to the board (`task_steps`, new SSE event `task.steps_updated`), so board sync never depends on a second tool call. Tasks carry `steps`; the kanban shows step progress per card.
- Review chain (DSN_51): an agent's completion claim now lands the task in 待验证 (`in_review`) instead of completing it; the assignee's superior in the chain of command (`ReportsTo`; the human owner above the CEO) approves or rejects — `POST /tasks/:id/review` and the `corpit_review_task` MCP tool. Reject requeues the task to the assignee.
- Activity feed: `GET /tasks/:id/activity` returns the assignee's MCP tool calls since the latest work attempt started (audit-log backed).
- Step-level resume & archive (DSN_52): done steps carry a result (`corpit_update_plan` steps[].result); `POST /tasks/:id/resume` requeues a blocked task with its step progress replayed into the next attempt ("already done — do not redo"), `restart` resets the progress; `archive`/`unarchive` soft-hide tasks off the board (human only; non-settled tasks require `abandon:true`, which cancels first); `review` gains `decision:"reopen"` to pull an approved task back into 待验证; `GET /tasks?archived=true` lists the archived view.

### Changed
- The scripted eval settle delay default is 20s (fast models; the in-flight status check backstops longer generations — `EVAL_SETTLE_DELAY=45s` for slow models).
- Upgraded `langchain-golang` to v0.15.0 (from v0.14.4). No code adaptation required: the release only adds API surface (`AuthToken`/`CredentialsProvider` model options, explicit run status on callback events, `StreamTools` mode, `AnthropicPauseTurnMiddleware`, `ToolCallRequest.Override`). Behaviour changes absorbed as-is: the `messages.Human`/`System`/`AI`/`Tool` constructors now mint `lc_<uuid4>` ids — verified by wire capture that they never reach a provider request (bodies byte-identical for anthropic, openai chat_completions/responses, ollama and gemini), and Corpit's message conversion ignores ids; streamed chunk ids are stamped with the provider id or `lc_run--<run id>`; openai stream creation is now bounded by `stream_chunk_timeout` (120s default), and the resulting `StreamChunkTimeoutError` still classifies as a timeout through `ClassifyError`.
- Upgraded `langchain-golang` to v0.14.4 (from v0.12.4). The only required adaptation: `middleware.SummarizerFunc` gained a `context.Context` first param, and the summarizer now forwards that ctx to the model — it is marked `lc_source="summarization"`, keeping summary tokens out of the messages stream projection. Audited the other upstream breaking changes (`InputTokenDetails`/`OutputTokenDetails` field renames, decisions API): unused by Corpit. Behaviour changes absorbed as-is: openai in-band stream errors now surface as retryable `StreamServerError` (previously dropped) and fall into the existing unknown+retryable `ClassifyError` branch; `ModelRefusalError` cannot fire (Corpit uses no structured-output/output-parser paths).
- `WorkCycleScheduler` is now the single engine-wide task executor; the event-driven room scheduler no longer executes assigned tasks (it previously did so only in execution-phase rooms).
- Task state machine: `blocked → assigned` and `in_review → assigned` requeue a task for another attempt (`POST /tasks/:id/assign`); `assigned → completed` accepts a completion claim on a not-yet-started task (deliverable gate still applies).
- `corpit_update_task_status` rejects a `completed` claim while the task's declared `expected_artifacts` are missing, and records the calling agent as the actor.
- Starting work is system-managed (DSN_50 P0): `corpit_update_task_status` only accepts `completed` / `blocked`, and `PATCH /tasks/:id/status` rejects `in_progress` — the work cycle sets it. This removes in_progress tasks with no recorded attempt, which had no timeout and survived crash recovery.
- `corpit_create_task` and `corpit_create_subtask` accept an optional `assignee` (create-and-assign in one step; self-owned open tasks capped at 3). A root task created with an assignee is a registered deliverable: the CEO orchestrator no longer decomposes it. Subtasks are delegation units: the parent's assignee must name a colleague, and duplicate open subtask titles under one parent are rejected.
- Cancelling a task now stops its in-flight work attempt (recorded as interrupted); the work-cycle poll also re-executes in_progress tasks left without a running attempt, and a cancelled subtask no longer blocks its parent's completion.
- Work-run lifecycle messages in task rooms (started / succeeded / failed / interrupted / waiting for subtasks) now carry structured metadata (`task_id`, `run_id`, `action`), and a parent task's work prompt includes its subtasks' statuses and latest results.

### Fixed
- Provider middleware (`LoggingProvider` / `MetricsProvider`) silently dropped the inner provider's `ReplyDecider` capability, disabling the decide→answer gate in production whenever provider logging was active. Wrappers now expose `Unwrap() AIProvider` and `Runtime.DecideReply` walks the chain (depth-capped).
- `bootAgent` left `Profile.Participation` at the zero struct, so `MentionOverride=false` meant the @mention composite boost never actually applied (masked by Perceive's both-zero fallback). Participation is now populated from defaults or the agent config's `participation` key.
- Fresh-room broadcast cold start: the default `ConsiderThreshold` 0.40 sat above the fresh-room composite ceiling (0.35), making the decide stage mathematically unreachable in new rooms; the default is 0.30 and the type-boost fallback matches.
- MCP service probe: a stdio server that answers before reading stdin no longer reports a spurious "写入请求失败" (write error) instead of its reply.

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
