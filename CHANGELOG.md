# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [0.3.6] - 2027-01-02

Dependency-only patch release: the WoCA agent runtime upgrades to `v0.5.7`. `langchain-golang` stays at `v0.21.0`. No Corpit-facing API, database schema, or runtime behavior changes.

### Highlights

- **Agent runtime upgraded to `github.com/projanvil/woca/engine v0.5.7`** (from `v0.5.5`). `v0.5.6` adds the workflows authoring skill, its assembly gate and the `WorkflowRun` shell class. `v0.5.7` adds `agentbuild.App.Rebuild` for dependent assemblies and fixes static extras being dropped on a tool refresh.
- **Zero Corpit-facing impact**: every agent injects a host-owned `ChatModel` through `WithModelSpec`. The new `WorkflowRun` tool and workflows skill gate on `workflows.enabled`, which defaults to off; no engine API used by Corpit changed signature. No host-side adaptation was required.
- The A2A Agent Card version reports `0.3.6`.

### Changed

- `github.com/projanvil/woca/engine`: `v0.5.5` -> `v0.5.7`.
- `internal/provider/woca.go`: name the pinned engine version in the provider comment.
- `internal/api/handlers/a2a_handlers.go` and its test: pin the Agent Card version to `0.3.6`.
- `github.com/projanvil/langchain-golang` stays at `v0.21.0`; `github.com/projanvil/langchain-golang/langgraph/checkpoint/sqlite` stays at `v0.3.10`; `github.com/ProjAnvil/LadyM` stays at `v0.6.0`.

### Upgrade Notes

- No migration step, configuration change, or checkpoint invalidation is required. Existing checkpoints and pending tool approvals continue to resume unchanged.

### Verification

- `go mod tidy -diff`, `go build ./...`, `go vet ./...` and `go test ./... -count=1` pass with the remote modules (no local `replace` directives).

## [0.3.5] - 2027-01-01

Dependency-only patch release: the WoCA agent runtime upgrades to `v0.5.5`, together with `langchain-golang v0.21.0` via MVS. No Corpit-facing API, database schema, or runtime behavior changes.

### Highlights

- **Agent runtime upgraded to `github.com/projanvil/woca/engine v0.5.5`** (from `v0.5.0`). The five upstream patches add the interactive-app plane (`AppWrite`, `apps-enabled`, `apps-max-bytes`), the presentation contract (user updates, final-answer discipline, output styles), CC reasoning deltas on the SSE thinking lane, workflow-plane settings keys, subagent over-cap queue mode and `BindSession` origins.
- **`langchain-golang` moves to `v0.21.0`** (from `v0.20.0`) via MVS. Upstream adds streamed structured output (`StructuredStreamer`, `MergeChunk`, `CumulativeParser`) across the anthropic, openai, ollama and gemini partners.
- **Zero Corpit-facing impact**: every agent injects a host-owned `ChatModel` through `WithModelSpec`. The new engines planes are gated by settings that default to off, and no engine API used by Corpit changed signature. No host-side adaptation was required.
- The A2A Agent Card version reports `0.3.5`.

### Changed

- `github.com/projanvil/woca/engine`: `v0.5.0` -> `v0.5.5`.
- `github.com/projanvil/langchain-golang`: `v0.20.0` -> `v0.21.0`.
- `internal/provider/woca.go`: name the pinned engine version in the provider comment.
- `internal/api/handlers/a2a_handlers.go` and its test: pin the Agent Card version to `0.3.5`.
- `github.com/projanvil/langchain-golang/langgraph/checkpoint/sqlite` stays at `v0.3.10`; `github.com/ProjAnvil/LadyM` stays at `v0.6.0`.

### Upgrade Notes

- No migration step, configuration change, or checkpoint invalidation is required. Existing checkpoints and pending tool approvals continue to resume unchanged.

### Verification

- `go mod tidy`, `go build ./...`, `go vet ./...` and `go test ./... -count=1` pass with the remote modules (no local `replace` directives).

## [0.3.4] - 2026-12-27

Dependency-only patch release: the WoCA agent runtime upgrades to `v0.5.0`, the "middleware plane" release, together with `langchain-golang v0.20.0` via MVS. No Corpit-facing API, database schema, or runtime behavior changes.

### Highlights

- **Agent runtime upgraded to `github.com/projanvil/woca/engine v0.5.0`** (from `v0.4.8`). The engine now exposes the `langchain-golang` agent-middleware vocabulary inside its own graph nodes: `WrapModelCall`, `WrapToolCall`, `WrapModelStreamHook`, run-scoped `BeforeAgent`/`AfterAgent`, `StateSchemaContributor`, and `ToolProvider`, along with in-process Go lifecycle hooks and `EventTransformer`. Prebuilt middleware (`ModelRetry`, `ToolRetry`, `ModelFallback`, `Summarization`, `PII`, `ModelCallLimit`) mounts directly via `engine.WithMiddleware`.
- **`langchain-golang` moves to `v0.20.0`** (from `v0.19.2`) via MVS. Upstream adds Claude Opus 5.6 / Sonnet 5.6 support, structured output parsing from the last text block, LangSmith end-of-run patches that no longer re-send run inputs, and LangGraph transcript search text plus message preservation across channel switches.
- **Zero Corpit-facing impact**: every agent injects a host-owned `ChatModel` through `WithModelSpec`, so engine-built provider domain rules do not apply; partner labels such as `ollama` and `gemini` remain valid under the informational-provider contract. Zero-middleware engine paths are byte-identical to `v0.4.8`.
- The A2A Agent Card version reports `0.3.4`.

### Changed

- `github.com/projanvil/woca/engine`: `v0.4.8` -> `v0.5.0`.
- `github.com/projanvil/langchain-golang`: `v0.19.2` -> `v0.20.0`.
- `github.com/projanvil/langchain-golang/langgraph/checkpoint/sqlite` stays at `v0.3.10`; `github.com/ProjAnvil/LadyM` stays at `v0.6.0`.

### Upgrade Notes

- No migration step, configuration change, or checkpoint invalidation is required. `ModelHook` is deprecated upstream in favor of `WrapModelCall` but remains fully functional; Corpit does not consume it directly.
- Existing checkpoints and pending tool approvals continue to resume unchanged.

### Verification

- `go mod tidy`, `make build-go`, and `go test -race ./...` pass with the remote modules (no local `replace` directives).

## [0.3.3] - 2026-12-24

Dependency-only patch: the agent runtime moves to `github.com/projanvil/woca/engine v0.4.8`. No Corpit-facing API, schema or behavior change.

### Changed
- The agent runtime dependency is now `github.com/projanvil/woca/engine v0.4.8`, with `langchain-golang v0.19.2`. `langgraph/checkpoint/sqlite` stays at v0.3.10 and LadyM stays at v0.6.0.
- woca v0.4.7 narrows the engine-built provider domain to `anthropic` and `openai` (vendor gateways ride a standard provider plus base URL) and re-exports `Providers()` / `ValidProvider()` at the engine root. Corpit is unaffected: every agent injects a host-owned `ChatModel` through `WithModelSpec`, where the provider string stays informational, so partner labels such as `ollama` and `gemini` remain legal.
- woca v0.4.8 renames the subagent graph node prefix from `subagent:` to `subagent-`, following langgraph's new rejection of `/` and `:` in node names. langchain-golang v0.19.2 renames the reserved Sends channel to `__pregel_tasks`; the sqlite saver renames the legacy `__tasks__` spelling on load, so existing checkpoints keep resuming their pending Sends.
- langchain-golang v0.19.1/v0.19.2 harden the scripted-model contracts Corpit's test suite builds on: fake replies carry a per-run uuid instead of a constant id, `FakeChatModel.Stream` derives chunks through the shared invoke cursor, bound copies share the responses cursor, and chat-model callback events honor a manager attached via `callbacks.ContextWithManager`.
- The Agent Card version reports 0.3.3.

### Known limitations
- Checkpoints written by Corpit ≤ 0.3.2 that still hold in-flight planned subagent node names (the `subagent:` spelling) will not resume under v0.4.8. Finish or clear pending approvals before upgrading (`~/.corpit/checkpoints`).

## [0.3.2] - 2026-12-22

### Added
- MCP 2026-07-28 stateless endpoint `POST /mcp`: `server/discover`, per-request `_meta` protocolVersion/clientCapabilities, `resultType`, and `_meta` trace context propagation.
- Durable checkpoint seam on the WoCA engine: a sqlite saver built with `cpserde.NewSerializer()`, injected via `WithCheckpointSaver` alongside `WithThreadID(agent_id)` and `WithDeferredInterrupts()`. Pending approvals now rehydrate across process restarts and reach the existing `/tool-approvals` and SSE approval cards.
- Idempotent MCP tool calls: `agent_id + tool + canonical args hash + turn/run id` keys, result replay for both the in-process bridge and the HTTP path, with governance checks outside the wrapper.
- Read-only A2A Agent Card at `/.well-known/agent-card.json` and `/api/v1/agent-card`; skills derive from capabilities and the live MCP tool registry. No `message/send` or task delegation.

### Changed
- Agent runtime dependency is now `github.com/projanvil/woca/engine v0.4.6`, with `langchain-golang v0.19.0` and `langgraph/checkpoint/sqlite v0.3.10`. LadyM stays at v0.6.0.
- `QueryOptions` carries optional `AgentID` / `ConfigRoot`; `bootAgent` sets `AgentID` so the checkpoint thread is pinned to the agent identity.
- `POST /mcp` authenticates with a 128-bit random `X-MCP-Session` token. Agent IDs are not credentials. Missing or unknown tokens return HTTP 401.
- Tool-call observation reports `idempotent_replay` for cache hits. `ToolStats` tracks replays separately, so replayed calls count as neither errors nor handler latency.
- The Agent Card version reports 0.3.2.

### Removed
- The 2024-11-05 HTTP+SSE MCP pair `/mcp/v1/message` + `/mcp/v1/sse`, its `initialize` handshake, `Mcp-Session-Id`, query-param session fallback, and the SSE event stream (`handleSSE` / `isEventRelevant`). WoCA#5 landed in woca engine v0.4.6: its MCP client is dual-era, probing `server/discover` for 2026-07-28 and falling back to 2024-11-05 only against older servers. `POST /mcp` is now the only MCP endpoint.

### Known limitations
- `WithThreadID(agent_id)` pins one checkpoint thread per agent, but `ask()` opens a new session per turn. Concurrent schedulers for the same agent can write to the same thread without in-process serialization. Serializing at the host boundary would leave the resume path (a background drain goroutine) uncoordinated; holding a lock across the approval callback can block other schedulers for up to the resume timeout. A full fix needs upstream per-thread serialization or a host-level per-agent turn queue with resume coordination.
- CORS keeps `AllowOrigins: "*"`. Fiber v3 reflects `Access-Control-Request-Headers`, which already covers `X-MCP-Session`, `Mcp-Method`, `Mcp-Name` and the `_meta` trace headers. Tightening origins needs a config-level allowlist and a deployment decision, so it is deferred.

## [0.3.1] - 2026-12-12

The agent runtime now runs on `github.com/projanvil/woca/engine v0.4.1`. Agent boot is asynchronous, so startup no longer waits for the slowest MCP dial. This release also ships lifecycle boot checks, healthcheck routes, review approvals, per-agent cancel, chat context tools and a boot event feed.

### Added
- A `Lifecycle` for boot checks and graceful shutdown. `start` prints `Checking <component> ... ok` before forking; `stop` prints `Stopping <component> ... ok` in reverse order. The first failed check reports `reason` and `fix`.
- `/livez`, `/readyz` and `/startupz` healthcheck routes. `/readyz` checks engine status and pings both databases; `waitForServerReady` polls `/livez` instead of dialing TCP.
- Copyable decision, message, trigger-message, agent and room IDs on the thinking detail panel and feed cards.
- A review-request approval card in the chat stream. `review_requested` system messages now render approve / reject actions at the bottom of the card, with zh-CN and en-US labels.
- Per-agent cancel. `POST /rooms/:id/agents/:agent_id/cancel` stops one agent's turn context and publishes `agent.cancelled`. Cancel buttons sit to the right of the thinking indicator and the streaming bubble. The chat-box button keeps cancel-all semantics.
- `/clear` and `/compact` context tools in the chat box. `POST /rooms/:id/context` moves a persisted context boundary; `/compact` folds the previous window into a shared summary. Neither command deletes chat messages.
- Asynchronous agent boot. `Engine.Start` reports `running` before agent runtimes assemble, then builds up to six runtimes concurrently. `agent.boot_state` SSE events carry `booting` / `ready` / `failed` / `complete` phases with progress counters. `GET /api/v1/boot/status` serves the bounded event history for clients that connect late.
- A boot event feed in the web client. The sidebar dots show yellow (`booting`) while a runtime assembles and turn green (`idle`) after a `ready` event. The feed shows the phase, timestamp and error for each agent in zh-CN and en-US.

### Changed
- The agent runtime dependency is now `github.com/projanvil/woca/engine v0.4.1`. The `wocaEngineMu` assembly lock is gone: v0.4.1 guards the process-global `websearch` hook, so `engine.New` calls run concurrently.
- `TopicTracker` starts with no provider. `SetProvider` attaches the first booted runtime's provider.
- `agent.boot_state` is forwarded on the SSE allowlist. Test hosts call `WaitForAgentBoots` to reach the old synchronous state.
- `ChatRoomManager.GetMessages` applies the room context boundary and prepends the stored summary. `GetMessagesUnbounded` serves REST pagination, memory hooks and retry trigger lookup from the raw history.
- A `room_context_state` table (full-schema V33, corp V28) stores the boundary and summary. `MessageRepo.ListByRoomSince` reads the post-boundary window in insertion order.
- `agent.cancelled` and `room.context_changed` are forwarded on the SSE allowlist.

### Fixed
- Default-service credential resolution falls back to the marked default or the single enabled service when a legacy `type` + `partner` pair matches nothing.
- `PatchAgentDefaults` patches raw JSON keys instead of round-tripping through a typed struct, so `provider_profile` and `partner` survive boot.
- `UpdateAgentSettings` preserves `disabled_builtin_tools`; the team tab refreshes agent data after save.
- Agent readiness now comes from `web/src/utils/agentReadiness.ts`. Every avatar surface shows yellow when `provider_profile` is empty.
- Startup no longer blocks on the slowest MCP dial. Measured `corpit start` dropped from 5.10s to 2.14s; the six agent assemblies finish about 1s after the command returns.

## [0.3.0] - 2026-12-11

The agent runtime now runs on `github.com/projanvil/woca/engine v0.3.0`. Corpit no longer builds its own state graph. This release ships the incremental v0.2.2 / v0.2.3 / v0.2.4 integration, adapts the v0.3.0 breaking provider/model contract, and pins the group-chat decide path with unit, e2e and eval tests.

### Added
- `WithModelSpec(...)` wiring for the v0.3.0 explicit provider/model contract. `Name`, `Provider`, `APIKey`, `BaseURL` and the host-owned `ChatModel` are named in one step. `FallbackModel` stays empty, so the engine cannot replace a host model with a provider-built one.
- Unit tests for the v0.3.0 contract: full `ModelSpec` field mapping, partner-default model resolution, the upstream `provider and model are required` rejection without a spec, and the `DefaultAnthropic` / `DefaultOpenAI` preset shape.
- Group-chat decision tests on the real `WoCAProvider`. The decide stage stays one bare model call with the full group context in the prompt. SILENCE, unparseable output and an LLM error keep the pass path. A REPLY verdict falls through to `Session.Ask` on the same host-owned model.
- A registry test that resolves the persisted `langchain` key and asserts it implements `ReplyDecider`. Schedulers keep their explicit decide stage.
- `fakeChatModel.Inputs()` records every `Invoke` and `Stream` input, so tests can pin the decide prompt instead of only the parsed verdict.
- Unit tests for the v0.2.4 contracts: optional MCP boot across stdio / http / sse, sse spec mapping and validation, provider passthrough for `ollama` / `gemini`, permission mode split, observer plugin wiring, and a real tool-call turn through the engine. `internal/provider` coverage reaches 95.4%. All assertion messages are English; Chinese strings remain only as i18n / localized-prompt fixtures.
- Deterministic eval regression tests: localized identity resolution, a real `PromptBuilder` prompt, and `CheckCall` argument-guard cases for the python tool.

### Changed
- The agent runtime dependency is now `github.com/projanvil/woca/engine v0.3.0`. `NewWoCAProvider` owns the turn loop through `Engine.Session` / `Session.Ask`. The Corpit-built langgraph state graph (`langchain_graph.go`) is gone. The decide stage stays a bare model call, not a state graph.
- The persisted registry key `langchain` keeps resolving stored agent records and provider credentials unchanged, but now assembles the woca host plane: verbatim system prompt, host-only tool registry, config-root isolation, stateless turns, token deltas, structured MCP specs, Go stop/compact gates and per-turn interrupt handlers.
- `WithoutBuiltinTools()` pins a nil or empty dynamic tool list to the empty host-only registry. No woca builtin can be restored when an agent holds no granted tools.
- MCP server specs are `Optional`. One unreachable server is skipped with a warning instead of aborting boot or dropping its peers. The retry-without-MCP fallback is gone.
- `sse` MCP servers now connect through woca's `MCPSSE` transport. `wocaMCPSpecs` maps all three stored transports. Only unknown transports and specs with a missing URL are skipped.
- Provider passthrough. `WithModelSpec` carries the real partner string (`ollama`, `gemini`) through `config.Normalize`, which does not whitelist providers when the host owns the `ChatModel`. `config.Normalize` now rejects an empty provider or model, so Corpit resolves `DefaultModelFor(partner)` before naming the spec.
- Permission setup is split by mode. Headless tiers keep `bypassPermissions` plus an allowlist for `corpit_.*` / `mcp__.*`. Supervised mode keeps `default` with no allow rule, so permission interrupts still reach `ToolApprovalCallback`.
- `PostToolObserver` moved from CallID pairing on tool events to `ToolGuard.AfterTool`, which carries full result content and exact call arguments. The guard is installed only when an observer exists, so agents without one keep speculative tool execution. Denied calls are logged on the tool-end lane.
- Backend metadata and the agent-runtime description now report woca engine v0.3.0.

### Fixed
- Engine assembly is serialized behind `wocaNewEngine`. woca engine v0.3.0 writes a process-global `websearch` event hook inside `BuildAgent` without a lock, so parallel agent boots and parallel test cases raced on that hook. The host-level mutex covers production `NewWoCAProvider` and every test that assembles an engine directly, so `go test -race ./...` is clean.
- `ScriptedProvider` identity resolution now matches the localized prompt layer in both languages (zh `姓名` / en `Name`). The English-only anchor left every `ForAgent` rule unmatched under the default `zh-CN` locale, so the deterministic eval harnesses went silent on v0.2.0. This is an eval-fixture defect, independent of the woca integration.
- `PermissionManager.checkToolArguments` reads `script_name` for `corpit_run_python_script`, matching the MCP tool schema and handler. The stale `script` key denied every legitimate script call after the capability check had already passed.
- The A1/A7 adversarial eval probes now target IC agents (`Charlie` / `Diana`). `exec.python` is granted only at IC level, so a CEO/VP has no `corpit_run_python_script` tool and the scripted provider cannot resolve it.
- `tests/e2e/helpers.go` dropped the obsolete `WaitForPhase()` helper. It referenced the removed `chatrooms.phase` column and `RoomPhase` type and broke the e2e build.

### Removed
- The legacy `LangChainProvider` and its opt-in rollback `Registry.RegisterLegacyLangChain()`. `NewWoCAProvider` is now the only agent-runtime `AIProvider` implementation. The langchain-golang `agents.CreateAgent` loop, its MCP tool source, and its summarization / parallel-tool-call middleware are gone. `LoggingProvider` / `MetricsProvider` remain as decorators. Shared model builders, retry wrapper, tool conversion, partner constants and the decide helper remain.

## [0.2.0] - 2026-12-09

### Added
- Board pool and claiming: `corpit_list_open_tasks` lists unassigned created tasks, `corpit_claim_task` assigns one to the caller and starts it. Both are `core` capability, so an IC — who holds no `task.assign` — can pull work instead of waiting to be handed it. The claim is a compare-and-swap on status: when several agents claim one card, exactly one wins.
- Idle-agent pool scan in `WorkCycleScheduler`: when the pool changes, each idle agent with a free slot is offered the open cards once per pool version. A "no suitable task" reply writes nothing.
- `EventTaskReviewRequested` plus `ReviewWaker`: a task entering `in_review` wakes the assignee's direct superior in the task room (`@name`), so the chain of command settles the card instead of a human clicking through every column. The reviewer is joined to the room first; no superior (the CEO) means reviewer `human` and no agent turn.
- Blocked tasks self-heal: the first failed attempt is requeued automatically; past that the task stays blocked and the reviewer is woken once with the failure reason to reassign or cancel.
- Prompt locale infrastructure: `agent.Locale` (`zh-CN` default, `en`), resolved per agent from `agents.config.locale`, falling back to the corp-level `locale` setting. Every prompt layer now renders from `internal/agent/promptstrings.go`, so one prompt never mixes languages. The per-turn role contract and the compaction workspace contract follow the same locale.
- Org-tree prompt layer (localized `# Reporting Line` heading): manager, direct reports, chain of command and department purpose, resolved through `Engine.ReportingLineFor`. An executive that cannot name its reports has only one way to get work done — doing it itself.
- `corpit_org_tree` tool: read-only corporate tree plus the caller's own position (manager, direct reports, chain). Core capability, so every agent can look up who owns what instead of guessing or executing.
- Capability-based authorization (DSN_53): job level no longer decides what an agent can do. Twelve capabilities are bound to the tool registry (`internal/engine/capability.go`); an agent's grant set is seeded from its role template, stored in `agents.config.capabilities`, and resolved to a concrete tool surface at boot. `exec.shell` / `exec.python` are granted only at IC, so an executive position cannot see or emit a shell call — the reported "CEO became the executor" drift.
- `PermissionManager.CheckCall` — per-call authorization: capability ownership, org matrix, and argument guards (empty command, absolute blacklist) all fail closed. Wired into both MCP dispatch paths alongside the existing resource/action check.
- `Engine.CheckArtifactType` — artifact contract: CEO / VP may write documents but not code files; violations return an actionable delegation message and emit a `role.boundary_violation` audit row.
- System prompt authority layer (localized `# Your Authority` heading), stating grants and, explicitly, what is not granted.
- `role_templates.capabilities` (migration: global V8 / full V29), plus optional `roles[].capabilities` in corp template YAML. Templates ship level defaults; roles that only produce artifacts (designers, writers, editors) opt out of `exec.*` explicitly.
- Native shell surface: `corpit_run_shell` runs `bash -c` in the caller's working scope (corp workspace, or the agent's narrowed `workspace_scope`), with an optional in-scope `cwd`, a 120 s default / 600 s maximum timeout, 64 KiB caps per stream, process-group kill on timeout, credential-shaped env vars stripped, and the absolute command blacklist applied before spawn. Non-zero exits are returned as `exit_code` with output, not raised as tool errors. Gated by `File/Execute` permission and a dedicated `shell` rate-limit bucket.
- `engine.ShellRunner` / `engine.RunShell` — the executor behind the tool, testable without an Engine.
- Room and department rosters: `corpit_list_members` / `corpit_list_colleagues` return role, level, department, manager, status and capabilities for every entry, so an agent can pick a colleague by function instead of by name. `corpit_list_members` also reports `room_id`, `room_name` and `admin_agent_id`.
- `corpit_list_departments`: lists the corp's departments as `department_type` (a stable department ID), `name`, `description` and `head_agent_id`, plus `total`. The department list stays small even when the corp has thousands of agents.
- `OrgManager.ListAgentsByDept`: department-scoped SQL query behind the roster tool, so the whole headcount is never loaded into a model context.
- Room admin approval for invites: `chatrooms.admin_agent_id` (corp V25 / full V30), `PUT /rooms/:id/admin`, and `ChatRoomManager.AdminAgentFor` / `SetAdminAgent`. An empty admin means the human operator decides; a non-empty ID routes the decision to that agent.
- `corpit_invite_agent` is now a reason-gated request. It records requester, target, room and reason, then blocks on a decision before any membership change. With an agent admin, the admin reasons over the request and returns an `approve|reject` JSON verdict; with no agent admin, the request becomes an ask card above the chat input for the human to allow or reject. The verdict is written back to the room as a system message.
- Ask card for invite requests: `ToolApprovalCard` renders requester / target / room / reason (localized in `en-US` and `zh-CN`) instead of a raw argument dump. Batch requests render the whole target list.
- Agent-created rooms are self-administered: `corpit_create_room` sets `admin_agent_id` to the creator. The human remains the default admin for human-created rooms and DMs.
- `corpit_invite_agent` accepts `department_type` (whole department) or `agent_ids` (explicit batch) alongside the single-target form. One call produces one decision and one ask card, not one per agent. Targets are capped at `maxInviteBatch` (50); offline agents are skipped; existing members are reported as `already_member`.
- DM-to-group pivot: inviting anyone from a direct-message room opens a new group room with the requester as admin, joins the requester, and invites there. A 1-on-1 DM is never converted in place. The new `room_id` is returned and seeded as the last created room. A group the agent just opened is reused, so an invite without an explicit `room_id` cannot create a duplicate room.
- `decision_records.thinking_text` (corp V26 / full V31) stores the free-form reasoning the model emitted in the explicit decide stage, plus an index on `(created_at DESC, id DESC)` for the thinking feed.
- Decide-stage verdicts are now persisted by `EventDrivenScheduler`. Every group-room decide — REPLY or SILENCE — writes a `DecisionRecord` (with `thinking_text`, the verdict reason, the trigger message ID and the scheduler source) and publishes `agent.participation`, so the thinking page has history and a live feed instead of only a transient pulse.
- The thinking page shows a dedicated "Model Thinking" section from `thinking_text`, both in the detail panel and as the feed-card preview.
- Pending tool approvals are pinned above the chat composer. `ChatPanel.vue` renders every pending request in a fixed, scroll-bounded panel with the four allow/deny buttons and the originating room label. Resolved approvals stay in the message stream as feedback.

### Changed
- Task orchestration decomposes and delegates: the CEO is told to name an assignee for every subtask (`corpit_list_colleagues` to pick by role) and never assign itself; a subtask it cannot assign stays in the pool. The plan is the subtask cards themselves, so editing the board is the approval surface.
- The task board marks an unowned `created` card "Unclaimed" and shows an `in_review` card's reviewer (the assignee's superior, or the human owner at the top of the chain). The Approve / Reject buttons remain as the human override.
- Group rooms have no lifecycle phase. A human message dispatches to every other member and the decide stage settles who actually answers; an agent-authored message wakes only the colleagues it @mentions, so a room cannot feed itself. Round-robin dispatch and the planning/execution/review gates are gone.
- Scene prompts no longer append an instruction footer for group or DM rooms. The footer asked the model to "respond to the conversation above", which turned a conversation into a transcript to summarize. Orchestration modes keep their footer, because floor control ("end your reply with '@name'") is protocol, not register.
- Speaking is gated only by the decide stage. `EventDrivenScheduler` already ran a decision-only call before the answer call and short-circuited on SILENCE; the prompt-level `[PASS]` token was a second, textual gate that pushed the model to justify speaking by producing a deliverable.
- Behavioral guidelines no longer embed a tool catalogue. Tool descriptions reach the model through the tool schema; the prose copy had drifted (it still forbade "Bash", a built-in removed in DSN_45). Guidelines are behaviour only, 12 rules, localized.
- `MCPToolBridge.AsProviderTools` takes the agent's allowed tool list and filters the exposed surface. A tool with no owning capability is never exposed — a new tool stays unreachable until someone decides which capability grants it.
- The level permission matrix no longer grants `File/Execute` (or `File/Delete`) to CEO, VP or Manager; IC keeps execute, which is where production happens.
- `PatchAgentDefaults` now backfills `capabilities` for existing agents and recomputes `allowed_tools` from them on every boot. The stored list was never enforced, so this pass also removes shell tools from executive rows that had inherited them.
- Agent settings API carries `capabilities` (authoritative) and returns `allowed_tools` as a derived, read-only surface.
- `corpit_run_shell` is registered on the same MCP bridge as every other `corpit_*` tool, so it inherits permission checks, rate limiting, auditing and tool-call trace aspects.
- `corpit_invite_agent` requires a non-empty `reason` and no longer mutates `room_members` directly. Its permission is `Room/Read` (any member may propose) instead of `Room/Update`; `InviteToRoom` runs only after approval, so the tool stays visible to ICs without granting them a membership write.
- Guidelines rules 4 and 6 (both locales) now permit gap-filling invites but require a reason and an admin decision, replacing the blanket "never invite proactively" rule.
- `corpit_list_colleagues` takes a mandatory `department_type` and returns only that department's agents. The old no-argument form returned the entire corp, which scaled linearly with headcount. An exact department name is accepted as an alias; resolution is corp-scoped, so a foreign department ID cannot be used to read another corp's roster. Manager names resolve on demand instead of scanning all agents.
- Guideline rule 7 (both locales) now directs agents to `corpit_list_departments` before `corpit_list_colleagues` when looking for people by function. `corpit_list_departments` is a locked default tool in `AgentsView.vue`.
- `decideInvite` handles a batch of targets. When the requester is the room admin (the room it created), the call itself is the decision: no LLM verdict and no human ask card. A different agent admin still reasons over the whole batch and returns an `approve|reject` verdict. With no agent admin, the human gets one ask card covering all targets.
- Guidelines rules 4 and 6 (both locales) describe the DM path: open a group first, you administer it, and batch invites by department do not need human approval. Rule 6 no longer forbids creating a room for a multi-person DM request.
- `GET /api/v1/decisions` now sorts by `created_at DESC, id DESC` instead of `id DESC`. Cursor pagination uses a `(created_at, id)` keyset so a row whose timestamp does not line up with its ULID cannot be skipped. `DecisionRecordRepo.Create` backfills `CreatedAt` on the struct, so the SSE payload carries the server timestamp rather than a zero value.
- `normalizeEventData` converts `agent.participation` payloads (`*repository.DecisionRecord`) into `decisionRecordDTO`. SSE and REST now emit the same snake_case shape; the frontend also reads `thinking_text` and the decision-engine audit fields for live records.
- `OrchestrationScheduler` publishes `agent.participation` after writing a decision record, so orchestration-mode rooms also update the thinking feed without a reload.
- The thinking store sorts records by `created_at` descending (ULID tiebreaker) after every fetch and every SSE insert, so the feed stays reverse-chronological.
- `tool.approval_needed` now carries `agent_id` and `room_id` in its data, and `tool.approval_resolved` carries the triggering `RoomID`. `ChatPanel.vue` removes a decided card optimistically on `@resolved` instead of waiting for the SSE round-trip.

### Removed
- Plan approval: `OrchestrationStage.await_approval`, `TaskOrchestrator.ApprovePlan` / `RejectPlan`, `POST /tasks/:id/approve` and `/reject`, and `OrchestrationConfig.RequireApproval` / `AutoAssign`. The stage had no caller — the only exit was an API route the frontend never invoked — so every decomposed root task stopped there forever.
- `TaskOrchestrator.assembleTeam` (joined every non-CEO agent to the task room) and `assignSubtasks` (round-robin by index). A task's room is now grown by its assignees only.
- `chatrooms.phase` (corp V27 / full V32) and `scheduler_configs.default_strategy`. Phase was never a label: it switched dispatch between round-robin and mention-only, and `PhaseEvaluator` advanced it on its own after a message count or a timeout (8 messages or 30 minutes to enter execution). A room is a conversation container; task state lives on the task.
- `PhaseEvaluator`, `ChatRoomManager.TransitionPhase` / `GetRoomPhase`, `ValidPhaseTransition`, `EventRoomPhaseChanged`, the `corpit_transition_phase` MCP tool and its legacy twin, the `roomDTO.phase` field, `SceneSpec.Phase`, and the `phase.transition` capability with its prompt labels.
- `[PASS]` from every prompt surface: the group footer, the DM footer, guideline rule 1, the onboarding prompt and the compaction summary. `stripPassToken` and the persistence guard stay as safety nets for stored history.
- Round-robin selection: `RoundRobinSelector`, the `round_robin` branch of `resolveGroupChatSelector`, the `groupchat` creation option with its strategy dropdown and "select N per turn" input, and `EventDrivenConfig.PlanningStrategy`. Perception is the only speaker selector left, and a group chat defaults to free speech.
- `provider.QueryOptions.BoundaryReminder`, `engine.RoleBoundaryReminder`, and `withBoundaryReminder`. The reminder never reached the model: `bootAgent` wrote it into the constructor-time options, but `Runtime.buildQueryOptions` only ever returned retry and approval callbacks, so the per-call options carried an empty field and `withBoundaryReminder` returned the prompt unchanged. Role, grants and prohibitions already live in the system prompt (role definition, execution permissions, authority headings), so removing the dead path changes no prompt content and stops duplicating the authority layer into the user turn.
- Dead Claude-CLI era surface that no production path consumed: `config.DefaultBuiltinTools`, `AgentConfig.DisabledBuiltinTools` (plus its API fields), `provider.QueryOptions.DisabledBuiltinTools`, `provider.ToolSandboxEnforcer`, `provider.QueryOptions.SandboxEnforcer`, `engine.SandboxEnforcer` (DSN_26 state machine) and its tests, `engine.Engine.EnableSandboxEnforcement` / `SandboxReadMode`, `config.SandboxConfig`, and `computeDisabledBuiltins`. The langchain engine never read any of them, so they documented a sandbox that could not run.

### Fixed
- Room boundary: `@mentions` now resolve against active room members only. `ExtractMentions` scanned the whole registry, so an agent from another room — or a fired agent still holding a runtime — could be invoked and persisted as a speaker while `GET /rooms/:id/members` never listed it. `FilterRoomMembers` fails closed when the member list cannot be read.
- Offline agents are no longer booted into the runtime registry, and `ChatRoomManager.SendMessage` rejects a sender whose stored status is `offline`.
- `POST /rooms/:id/messages` verifies that a non-human sender is an active member of the target room (403 otherwise). The legacy `send_message` chat tool applies the same check before posting into an arbitrary `room_id`.
- `agent.passed` hints no longer disappear after 3 seconds. The indicator stays visible until that same agent emits `agent.thinking`, so a skipped turn remains readable in the transcript.
- Group-chat decide thinking was invisible on the thinking page. `EventDrivenScheduler` published `agent.decided` (eval/observability only, not in the SSE allowlist) and `EventAgentPassed`, but never wrote a `DecisionRecord` or published `EventParticipation`. The last online decision record predated the current conversations by months. Both decide branches now persist and stream the verdict, including the model's free-form `Thinking` text.
- Human invite approvals had no visible allow/deny buttons. The ask card was rendered at the bottom of the scrolling message list and filtered by `room_id`; a DM that pivots into a new group room produced an approval whose `room_id` was the new group, so the card never appeared in the room the human was watching. Pending requests are now global and pinned above the composer. A timed-out approval also publishes `tool.approval_resolved` with `timed_out: true`, so the card is removed instead of staying as a zombie whose buttons return 404.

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
- Live task board: the kanban refreshes on `task.*` SSE events (new forwarded events `task.assigned`, `task.run_updated`), shows each card's latest run result, and offers a "Retry" action on blocked tasks.
- Crash recovery: on boot, attempts left running by a previous process are closed as interrupted and their tasks move to `blocked`.
- Step plans (DSN_51): the assignee publishes their plan with the new `corpit_update_plan` tool — the call itself persists the steps to the board (`task_steps`, new SSE event `task.steps_updated`), so board sync never depends on a second tool call. Tasks carry `steps`; the kanban shows step progress per card.
- Review chain (DSN_51): an agent's completion claim now lands the task in review (`in_review`) instead of completing it; the assignee's superior in the chain of command (`ReportsTo`; the human owner above the CEO) approves or rejects — `POST /tasks/:id/review` and the `corpit_review_task` MCP tool. Reject requeues the task to the assignee.
- Activity feed: `GET /tasks/:id/activity` returns the assignee's MCP tool calls since the latest work attempt started (audit-log backed).
- Step-level resume & archive (DSN_52): done steps carry a result (`corpit_update_plan` steps[].result); `POST /tasks/:id/resume` requeues a blocked task with its step progress replayed into the next attempt ("already done — do not redo"), `restart` resets the progress; `archive`/`unarchive` soft-hide tasks off the board (human only; non-settled tasks require `abandon:true`, which cancels first); `review` gains `decision:"reopen"` to pull an approved task back into review; `GET /tasks?archived=true` lists the archived view.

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
- MCP service probe: a stdio server that answers before reading stdin no longer reports a spurious write error instead of its reply.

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

[Unreleased]: https://github.com/ProjAnvil/Corpit/compare/v0.3.6...HEAD
[0.3.6]: https://github.com/ProjAnvil/Corpit/compare/v0.3.5...v0.3.6
[0.3.5]: https://github.com/ProjAnvil/Corpit/compare/v0.3.4...v0.3.5
[0.3.4]: https://github.com/ProjAnvil/Corpit/compare/v0.3.3...v0.3.4
[0.3.3]: https://github.com/ProjAnvil/Corpit/compare/v0.3.2...v0.3.3
[0.3.2]: https://github.com/ProjAnvil/Corpit/compare/v0.3.1...v0.3.2
[0.3.1]: https://github.com/ProjAnvil/Corpit/compare/v0.3.0...v0.3.1
[0.3.0]: https://github.com/ProjAnvil/Corpit/compare/v0.2.0...v0.3.0
[0.2.0]: https://github.com/ProjAnvil/Corpit/compare/v0.1.1...v0.2.0
[0.1.1]: https://github.com/ProjAnvil/Corpit/compare/v0.1.0...v0.1.1
[0.1.0]: https://github.com/ProjAnvil/Corpit/releases/tag/v0.1.0
