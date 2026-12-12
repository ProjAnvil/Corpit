// API response types matching the Go DTOs

export interface Corp {
  id: string
  name: string
  mission: string
  status: string
  created_at: string
}

/**
 * A company template offered by GET /corp-templates (POST /corps selects one
 * via `template_id`). Counts (departments / roles / team) are numbers, not
 * arrays — the backend only advertises the resulting org size.
 */
export interface CorpTemplate {
  id: string
  name: string
  mission: string
  summary: string
  departments: number
  roles: number
  team: number
  default: boolean
}

export interface Agent {
  id: string
  name: string
  role: string
  level: string
  dept_id: string
  reports_to?: string
  provider: string
  model: string
  status: string
  /** Credential-profile (model service) name; empty = unassigned (legacy partner fallback). */
  provider_profile?: string
  created_at: string
  /** Explicit skill attachments (pinned defaults included) — assembly bench roster badge (DSN_39). */
  skills_count?: number
}

export interface Department {
  id: string
  name: string
  description?: string
  head_agent_id?: string
  created_at: string
}

export interface RoleTemplate {
  id: string
  name: string
  display_name: string
  level: string
  category: string     // executive, engineering, product, operations
  max_count: number    // 0 = unlimited
  current_count: number // how many agents already exist with this role
  default_provider: string
  default_model: string
  personality: string // JSON string
}

/**
 * ChatOrchestrationMode (DSN_27) selects how speakers are chosen in a group
 * chat room.
 *
 * - `freeform`   the existing freeform emergent mode (AutoChatScheduler + perception layer + [PASS]).
 * - `sequential` strict chained triggering in a preset order (A→B→C).
 * - `concurrent` concurrent fan-out: everyone speaks one round simultaneously, then results aggregate.
 * - `handoff`    @mention transfers the floor, held exclusively across rounds.
 * - `groupchat`  orchestrator-driven perception selection (legacy: no longer offered at creation).
 *
 * Field names align with the Go-side `ChatOrchestrationMode` string values (DSN §4.3, §4.8.4).
 */
export type ChatOrchestrationMode =
  | 'freeform'
  | 'sequential'
  | 'concurrent'
  | 'handoff'
  | 'groupchat'

/**
 * OrchestrationConfig (DSN_27 §4.3) is the deserialized shape of the
 * orchestration_config JSON column. Different modes use different fields;
 * unused fields stay undefined.
 */
export interface OrchestrationConfig {
  /** Sequential: agent order, cycled by array index. */
  agent_order?: string[]
  /** Sequential: how many rounds to loop before stopping (0 = one round only, K = K+1 rounds). */
  rounds?: number
  /** Handoff: stop after this many consecutive rounds with no @ target (default 2). */
  handoff_idle_limit?: number
}

/** Summary of a room's last message, embedded in the room list (avoids N+1: returned in one go by GET /rooms). */
export interface RoomLastMessage {
  content: string
  sender_id: string
  created_at: string
}

export interface Room {
  id: string
  name: string
  purpose?: string
  task_id?: string
  room_type: 'group' | 'direct'
  status: string
  created_by: string
  created_at: string
  unread_count?: number
  /** DSN_27: orchestration mode (default freeform). The backend backfills freeform for legacy rooms. */
  orchestration_mode: ChatOrchestrationMode
  /** DSN_27: mode-specific config (different fields per mode). Omitted means no config. */
  orchestration_config?: OrchestrationConfig
  /**
   * Summary of the room's last message (embedded in the GET /rooms response;
   * omitted/null for empty rooms). The frontend uses it to seed the
   * lastMessages preview in one pass, replacing the old per-room
   * listMessages N+1 fetching; SSE room.message incremental updates continue
   * as before.
   */
  last_message?: RoomLastMessage | null
}

export type MessageType = 'text' | 'system' | 'task' | 'decision' | 'artifact' | 'thinking'

export interface TaskMessageMeta {
  task_id: string
  action: string // "created" | "assigned" | "progress" | "completed" | "status_changed"
  priority?: number
  status?: string
}

export interface DecisionMessageMeta {
  decision_id: string
  action: string // "proposed" | "approved" | "rejected"
  voters?: string[]
  outcome?: string
}

export interface ArtifactMessageMeta {
  artifact_id: string
  task_id: string
  type: string // "code" | "document" | "design"
  name: string
  version?: number
}

export interface Message {
  id: string
  room_id: string
  sender_id: string
  type: MessageType
  content: string
  metadata?: string
  reply_to?: string
  created_at: string
}

export interface RoomMember {
  agent_id: string
  joined_at: string
}

/**
 * TaskRun is one background work attempt of the assignee on a task
 * (GET /tasks/:id/runs lists them newest first). `report` is the agent's
 * final summary on success; `error` explains failed / interrupted runs.
 */
export interface TaskRun {
  id: string
  task_id: string
  agent_id: string
  status: 'running' | 'succeeded' | 'failed' | 'interrupted'
  report: string
  error: string
  started_at: string
  finished_at?: string
}

/**
 * TaskStep is one step of the assignee's plan for a task (display order).
 * The `steps` list is omitted from the task DTO while the task has no steps.
 * `result` is the done-step outcome (replayed on resume, shown in the drawer).
 */
export interface TaskStep {
  title: string
  status: 'pending' | 'in_progress' | 'done'
  updated_at: string
  run_id?: string
  result?: string
}

/** One MCP tool call of the assignee since the latest run started (newest last). */
export interface TaskActivity {
  tool: string
  detail: string
  created_at: string
}

/**
 * Human review decision for a task: approve/reject act on `in_review`;
 * reopen (undo approval) moves a `completed` task back to `in_review`.
 */
export type TaskReviewDecision = 'approve' | 'reject' | 'reopen'

export interface Task {
  id: string
  parent_id?: string
  title: string
  description?: string
  assigned_to?: string
  created_by: string
  status: string
  priority: number
  room_id?: string
  /** Echoed by the backend (task DTO) so the UI can render the context room
   *  name without a separate room lookup. TasksView still falls back to its
   *  own roomMap for resilience. */
  room_name?: string
  created_at: string
  updated_at: string
  completed_at?: string
  /** Latest run of the assignee, embedded in the task DTO; omitted when the
   *  task has never run. */
  latest_run?: TaskRun
  /** Current plan steps (display order); omitted when the task has none. */
  steps?: TaskStep[]
  /** Set while the task is archived (GET /tasks?archived=true lists only
   *  those; the active board excludes them). Omitted for active tasks. */
  archived_at?: string
}

export interface Artifact {
  id: string
  task_id: string
  type: string
  name: string
  content: string
  version: number
  agent_id: string
  created_at: string
}

export interface AuditLog {
  id: string
  agent_id: string
  action: string
  detail: unknown
  created_at: string
}

export interface Memory {
  id: string
  agent_id?: string
  type: string
  content: string
  created_at: string
}

export type Temperament = 'steady' | 'balanced' | 'lively'

export type ToolMode = 'restricted' | 'open'

/**
 * PermissionTier (DSN_26) is the three-tier boundary-driven permission model.
 *
 * - `restricted`: sandbox in-zone by command risk (rm still blocked); out-of-zone asks.
 * - `open`:       sandbox in-zone fully open; out-of-zone read is audit-only, write asks.
 * - `supervised`: CLI per-tool human review + sandbox hook backstop.
 *
 * The legacy `default` value is an alias for `restricted` (see backend
 * config.ResolvePermissionMode). New agents default to `restricted`.
 */
export type PermissionTier = 'restricted' | 'open' | 'supervised'

/**
 * PermissionMode is the raw value stored in agent config. It includes the
 * legacy `default` alias so existing agents that still carry it load without
 * error; the UI normalizes it to `restricted` for display and editing.
 */
export type PermissionMode = PermissionTier | 'default'

export interface AgentSettings {
  personality: {
    persona: string
    temperament: Temperament
  }
  allowed_tools: string[]
  max_turns: number
  provider: string
  model: string
  /** langchain-only: which partner backend to use (anthropic / openai / ollama / gemini) */
  partner?: string
  /** DSN_47 §9.2: credential profile resolved by exact provider-config name at boot */
  provider_profile?: string
  external_skills: string[]
  tool_mode: ToolMode
  disabled_builtin_tools: string[]
  permission_mode: PermissionMode
  /** MCP assembly whitelist (only when allow_all_mcp === false). */
  mcp_services?: string[]
  /** Absent = true (default: agent may use all enabled MCP services). */
  allow_all_mcp?: boolean
  /** Explicit model params (DSN_47). A non-nil empty object clears overrides
   *  back to temperament-derived defaults; omitted keys are left untouched. */
  model_params?: { temperature?: number }
  /** Effective temperature resolved by the backend (explicit > temperament-derived). */
  effective_temperature?: number
}

export interface ExternalSkill {
  name: string
  description: string
  source: string
}

// --- Skill assembly (DSN_39) ---

export type SkillSource = 'bundled' | 'claude' | 'workspace'

/** One entry of the corp-wide skill library (GET /skills). */
export interface SkillLibraryItem {
  /** Row id — used by DELETE /skills/:id (DSN_47). */
  id: string
  name: string
  description: string
  source: SkillSource
  enabled: boolean
}

/** One explicit skill attachment of an agent (GET /agents/:id/skills). */
export interface AgentSkillAttachment {
  name: string
  description: string
  source: SkillSource
  /** Role-default skills are locked and cannot be detached. */
  pinned: boolean
  /** builtin | human | system | <agentID> */
  origin: string
}

// --- MCP services (DSN_40) ---

export type McpTransport = 'stdio' | 'sse' | 'http'

/** A registered external MCP service (GET /mcp/services). Secret values are
 *  masked: only *_configured booleans ever leave the backend. */
export interface McpService {
  id: string
  name: string
  transport: McpTransport
  command: string
  args: string[]
  url: string
  env_configured: boolean
  headers_configured: boolean
  enabled: boolean
  used_by_count: number
  created_at: string
}

/** Create/update payload. env/headers use merge semantics; remove_* deletes
 *  explicitly; unmentioned secret keys keep their stored values. */
export interface McpServicePayload {
  name?: string
  transport?: McpTransport
  command?: string
  args?: string[]
  env?: Record<string, string>
  url?: string
  headers?: Record<string, string>
  enabled?: boolean
  remove_env?: string[]
  remove_headers?: string[]
}

export interface McpTestResult {
  ok: boolean
  message: string
}

export interface ToolInfo {
  name: string
  description: string
}

// Streaming event data types
export interface StreamDeltaData {
  message_id: string
  delta: string
  block_type: 'text' | 'thinking'
}

export interface StreamEndData {
  message_id: string
  content: string
  thinking?: string
}

/**
 * Error category as classified by the backend provider.ClassifyError
 * (DSN_30 §4.2). The frontend maps each value to a localized message via
 * `chat.error.<category>` in the i18n namespace.
 */
export type AgentErrorCategory =
  | 'rate_limited'
  | 'max_turns'
  | 'cancelled'
  | 'timeout'
  | 'unknown'
  // DSN_42 W2: typed model-error categories surfaced via lcerrors.
  | 'auth'
  | 'permission_denied'
  | 'invalid_request'
  | 'not_found'
  | 'context_overflow'

/**
 * agent.retry event payload (DSN_30 §5.1). Published before each provider
 * retry backoff (will_retry=true) and once on final exhaustion
 * (will_retry=false).
 */
export interface AgentRetryData {
  message_id: string
  attempt: number
  max_attempts: number
  category: AgentErrorCategory
  will_retry: boolean
}

/**
 * agent.failed event payload (DSN_30 §5.1). Published when the provider call
 * fails permanently (retries exhausted or non-retryable). Cancelled errors
 * do NOT publish this event — they go through stream.end silently.
 */
export interface AgentFailedData {
  message_id: string
  category: AgentErrorCategory
  /** English developer-readable message; the frontend localizes via category. */
  message: string
  /** When false, the manual retry button is disabled (e.g. max_turns). */
  retryable: boolean
}

/**
 * Streaming bubble lifecycle state (DSN_30 §5.3.1). The state machine is:
 *
 *   stream.delta → [streaming] --agent.retry--> [retrying] --agent.failed--> [failed]
 *                         ^                          │                          │
 *                         └────── stream.delta ──────┘                          │
 *                          (clears content,                          user clicks retry
 *                           starts a new attempt)                              ↓
 *                                                                  [clear entry, new stream]
 */
export type StreamingStatus = 'streaming' | 'retrying' | 'failed' | 'cancelled'

/**
 * StreamingEntry is the value type of the rooms store's streamingMessages
 * Map. The first four fields (agentId, roomId, content, thinking) are the
 * pre-DSN_30 happy-path shape; the rest drive the retry / failed UX.
 *
 * `content` and `thinking` accumulate deltas in the streaming and retrying
 * states. In the retrying state the content is CLEARED on each agent.retry
 * event so provider mid-stream retry doesn't show duplicated text (DSN_30
 * §5.3.2 — frontend dedup; provider-level delta buffering is deferred to P2).
 */
export interface StreamingEntry {
  agentId: string
  roomId: string
  content: string
  thinking: string
  /** Lifecycle state; defaults to 'streaming' for pre-DSN_30 callers. */
  status: StreamingStatus
  /** retrying-state fields (set when status === 'retrying'). */
  attempt?: number
  maxAttempts?: number
  category?: AgentErrorCategory
  willRetry?: boolean
  /** failed-state fields (set when status === 'failed'). */
  errorMessage?: string
  retryable?: boolean
}

// Corp-level AI settings
// DSN_45: langchain is the only engine; the Claude Agent SDK backend was removed.
export type AgentBackend = 'langchain'
export type LangChainPartner = 'anthropic' | 'openai' | 'ollama' | 'gemini'

export interface AISettings {
  stream_output: boolean
  agent_backend: AgentBackend
  langchain_partner: LangChainPartner
  /** DSN_47 T19: computed count of agents whose Provider is empty (boot on the corp default engine). Absent on older payloads. */
  legacy_default_agents?: number
}

// Provider configuration
export interface ProviderConfig {
  id: string
  name: string
  type: string
  enabled: boolean
  base_url?: string
  /** langchain-only: which partner this config corresponds to */
  partner?: string
  /** Optional pinned model id (custom models on OpenAI-compatible endpoints); absent = partner default */
  model?: string
  /** True for the one corp default service model-less agents inherit from */
  is_default?: boolean
  /** openai partner only: "responses" | "chat_completions"; absent = auto */
  api_style?: string
  api_key?: string
  has_api_key: boolean
  created_at: string
}

// Encryption key / security status reported by the security settings page.
export interface EncryptionStatus {
  initialized: boolean
  has_encrypted_data: boolean
  encrypted_count: number
}

// Paginated response — matches Go PageResponse (field: "items")
export interface PaginatedResponse<T> {
  items: T[]
  next_cursor?: string
  has_more: boolean
}

// SSE Event
export interface SSEEvent {
  type: string
  timestamp: string
  room_id?: string
  agent_id?: string
  data?: unknown
}

/** One agent's runtime-assembly transition. Phases: booting | ready | failed | complete. */
export interface BootEvent {
  agent_id: string
  agent_name: string
  phase: string
  error?: string
  timestamp: string
}

/** Progress of the asynchronous agent boot, plus bounded event history. */
export interface BootStatus {
  running: boolean
  total: number
  pending: number
  booted: number
  failed: number
  events: BootEvent[]
}

// Tool approval types (supervised permission mode + DSN_26 boundary tiers)
export interface ToolApproval {
  id: string
  agent_id: string
  agent_name: string
  tool_name: string
  input: Record<string, unknown>
  created_at: string
  /** DSN_26: boundary context (normalized target path / command base). Empty for legacy supervised flow. */
  boundary_key?: string
  /**
   * Room attribution for the approval. Passed through from the SSE envelope's
   * room_id (same field as stream.delta); the Go-side approval entity has no
   * room association yet (the CanUseTool callback where approvals originate
   * has no room context). When absent, consumers fall back on their own
   * (e.g. look up the agent's room).
   */
  room_id?: string
}

export type ApprovalDecision = 'allow' | 'deny' | 'always_allow' | 'always_deny'

export interface SessionRule {
  id: string
  tool_name: string
  decision: ApprovalDecision
  agent_id: string
  /** DSN_26: boundary key this rule is scoped to. Empty = tool-only (legacy) scope. */
  boundary_key?: string
}

/**
 * TrustedZone (DSN_26 L3) is a persistent, agent-scoped directory the agent is
 * authorized to operate within. Survives across sessions (sandbox_zones table).
 *
 * Wired to GET/DELETE /api/v1/agents/:id/trusted-zones (landed in commit
 * 16f61d5). The SessionRule visualization (L2) is served by the global
 * /tool-approvals/rules endpoint.
 */
export interface TrustedZone {
  id: string
  agent_id: string
  zone_path: string
  permissions: number
  recursive: boolean
  description?: string
}

export type EdgeType = 'INVITED' | 'INVITED_BY' | 'MENTIONED' | 'REPLIED_TO' | 'CO_DISCUSSED' | 'REACTED' | 'IGNORED'

export interface GraphNode {
  id: string
  name: string
  role: string
  level: string
  department: string
  dept_id: string
  status: string
  /** Model service binding; empty = unassigned. Drives the readiness dot. */
  provider_profile?: string
}

export interface SocialEdge {
  id: string
  from_id: string
  to_id: string
  from_name: string
  to_name: string
  edge_type: EdgeType
  weight: number
  event_count: number
  normalized_weight: number
  last_update: string
  created_at: string
}

export interface GraphStats {
  total_agents: number
  total_edges: number
  total_interactions: number
  edge_type_counts: Record<EdgeType | string, number>
}

export interface SocialGraphResponse {
  nodes: GraphNode[]
  edges: SocialEdge[]
  stats: GraphStats
}

export interface AgentEdgesResponse {
  agent_id: string
  outgoing: SocialEdge[]
  incoming: SocialEdge[]
}

export type DecisionType = 'REPLY_NOW' | 'CONSIDER' | 'SILENCE'
export type FinalAction = 'REPLY' | 'SILENCE' | ''

export interface DecisionRecord {
  id: string
  event_id: string
  agent_id: string
  room_id: string
  graph_score: number
  semantic_score: number
  topic_score: number
  composite_score: number
  decision: DecisionType
  monologue_action: FinalAction
  final_action: FinalAction
  reasoning: string
  /** Free-form reasoning produced by the explicit decide stage. */
  thinking_text: string
  created_at: string
  /** Decision-engine audit (DSN_44). Empty engine = legacy decide paths. */
  engine?: string
  engine_probability?: number
  engine_mode?: 'active' | 'error' | ''
  engine_latency_ms?: number
}

export interface DecisionRecordDetail extends DecisionRecord {
  trigger_message?: {
    id: string
    sender_id: string
    content: string
    type: string
    created_at: string
  }
}

export interface DecisionStats {
  total: number
  reply_now: number
  consider: number
  silence: number
}

export interface DecisionListResponse extends PaginatedResponse<DecisionRecord> {
  stats?: DecisionStats
}

// ---------------------------------------------------------------------------
// Memory engine configuration (mirrors internal/memory/config.go)
//
// These types match the JSON shape persisted in Corp.Config under the
// "memory_engine" key and exchanged with the five memory-engine API endpoints
// wired in 20260706-memory-engine-config-exposure.md.
// ---------------------------------------------------------------------------

/** MemoryEngineType selects the engine implementation. LadyM is the sole engine (DSN_38). */
export type MemoryEngineType = 'ladym'

/** EmbeddingProvider selects the embedding backend for the LadyM engine. */
export type EmbeddingProvider = 'hashing' | 'openai' | 'ollama'

/** LLMProvider selects the LLM backend for LadyM System-2 cognitive operations. */
export type LadyMLLMProvider = 'none' | 'ollama' | 'openai'

/**
 * LadyMOptions mirrors memory.LadyMOptions. All fields are optional and fall
 * back to factory defaults when omitted (empty = auto).
 *
 * The apiKey is intentionally absent here — it is resolved at runtime from
 * the encrypted provider_configs table (DSN_25 KeyResolver).
 */
export interface LadyMOptions {
  /** LadyM SQLite file location. Empty = ~/.corpit/corps/{corp}/ladym.db. */
  db_path?: string
  /** embedding backend. Empty/absent = "hashing" (offline, zero-config, CJK-aware). */
  embedding?: EmbeddingProvider
  /** embedding model name. Empty = provider default. */
  embedding_model?: string
  /** embedding API base URL. Empty = provider default. */
  embedding_base_url?: string
  /** LLM backend for consolidate/proceduralize/L5/L6. Empty = "none" (heuristic). */
  llm_provider?: LadyMLLMProvider
  /** LLM model name (when llm_provider is set). */
  llm_model?: string
  /** LLM API base URL (Ollama endpoint etc.). */
  llm_base_url?: string
  /** enable code-symbol indexing of the corp workspace (ships in DSN_38 P1). */
  index_workspace?: boolean
}

/**
 * MemoryEngineConfig mirrors memory.EngineConfig. Persisted in Corp.Config
 * under the "memory_engine" key. Used as the PATCH /corps/:id/memory-engine
 * request payload (wrapped in `{ memory_engine: ... }`) and the optional
 * field on POST /corps.
 */
export interface MemoryEngineConfig {
  type?: MemoryEngineType
  ladym_options?: LadyMOptions
}

// --- Decision engine configuration (DSN_44) ---

/** SystemOne backend selector: local Ollama or TypeSafe cloud. */
export type SystemOneBackend = 'ollama' | 'typesafe'

/**
 * SystemOneOptions mirrors decision.SystemOneOptions (frontend shape).
 * `api_key` is write-only (upserted into encrypted provider_configs on
 * PATCH, used inline on test); responses only carry `api_key_configured`.
 */
export interface SystemOneOptions {
  backend: SystemOneBackend
  base_url?: string
  model?: string
  timeout_sec?: number
  api_key?: string
  api_key_configured?: boolean
}

/**
 * DecisionEngineConfig mirrors decision.EngineConfig. Persisted in
 * Corp.Config under the "decision_engine" key (segment-merged — other
 * segments like memory_engine are preserved).
 */
export interface DecisionEngineConfig {
  type: 'builtin' | 'systemone'
  threshold?: number
  systemone?: SystemOneOptions
}

/** DecisionEngineTestResp is returned by POST /corps/:id/decision-engine/test. */
export interface DecisionEngineTestResp {
  ok: boolean
  engine: string
  probability?: number
  reply?: boolean
  latency_ms?: number
  error?: string
}

/** EmbeddingModelInfo is a single entry returned by POST /memory/probe-embedding-models. */
export interface EmbeddingModelInfo {
  /** model identifier as reported by the provider (e.g. "nomic-embed-text"). */
  name: string
  /** true for models known to produce embedding vectors (frontend highlights). */
  recommended: boolean
}

/** ProbeEmbeddingModelsReq is the body of POST /memory/probe-embedding-models. */
export interface ProbeEmbeddingModelsReq {
  /** hashing is a local deterministic embedder — nothing to probe remotely. */
  provider: Exclude<EmbeddingProvider, 'hashing'>
  base_url: string
  api_key?: string
}

/** ProbeEmbeddingModelsResp is the success body returned by the probe endpoint. */
export interface ProbeEmbeddingModelsResp {
  models: EmbeddingModelInfo[]
}

/** UpdateMemoryEngineResp is returned by PATCH /corps/:id/memory-engine. */
export interface UpdateMemoryEngineResp {
  ok: boolean
  corp_id: string
  /** active engine type after reload — frontend uses this to prompt reindex */
  engine_type: MemoryEngineType | 'ladym'
}

/**
 * ReindexJobStatus mirrors engine.ReindexJobStatus.
 *
 * status transitions: running → completed | failed.
 * - POST /corps/:id/memory/reindex returns the initial snapshot immediately.
 * - GET /corps/:id/memory/reindex returns 404 with `{status:"no reindex job"}`
 *   when no job has ever been started; the frontend treats 404 as "idle".
 */
export interface ReindexJobStatus {
  status: 'running' | 'completed' | 'failed' | string
  added: number
  error?: string
  started_at: string
  finished_at?: string
}

// ---------------------------------------------------------------------------
// DSN_32 — uv Python Bridge management plane types
// (mirror internal/mcp UvBinaryResolution / SystemUvDetection /
//  PythonEnvStatusDTO / PipPackage; see DSN_32 §11.5 + §12.3)
// ---------------------------------------------------------------------------

/**
 * UvBinaryStatus mirrors the DTO returned by GET /settings/uv.
 * `source` reflects which tier the resolver landed on (DSN_32 §4.4.1):
 *   - "explicit": user-configured path (app_settings uv.binary_path)
 *   - "system": uv found on PATH (exec.LookPath)
 *   - "corpit-managed": ~/.corpit/bin/uv
 *   - "not-found": none of the above
 */
export interface UvBinaryStatus {
  source: 'explicit' | 'system' | 'corpit-managed' | 'not-found'
  path: string
  version: string
  explicit_path: string
  system_uv: SystemUvDetection | null
}

/**
 * SystemUvDetection is the result of searching for uv on the system PATH.
 * Returned standalone by POST /settings/uv/detect and nested in UvBinaryStatus.
 */
export interface SystemUvDetection {
  found: boolean
  path?: string
  version?: string
}

/**
 * PythonEnvStatus mirrors the DTO returned by POST/GET /corps/:id/python-env.
 * `exists` reflects whether the corp's persistent venv has been created.
 */
export interface PythonEnvStatus {
  exists: boolean
  path?: string
  python_version?: string
}

/** PipPackage is a single entry in the uv pip list output. */
export interface PipPackage {
  name: string
  version: string
}
