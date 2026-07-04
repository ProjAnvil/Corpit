// API response types matching the Go DTOs

export interface Corp {
  id: string
  name: string
  mission: string
  status: string
  created_at: string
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
  created_at: string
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
 * - `freeform`   现有自由涌现式（AutoChatScheduler + 感知层 + [PASS]）。
 * - `sequential` 严格按预设顺序链式触发（A→B→C）。
 * - `concurrent` 并发扇出，全员同时发言一轮后聚合。
 * - `handoff`    @mention 转交发言权，跨轮独占。
 * - `groupchat`  编排器主导的可插拔选人策略（感知/轮询/自定义）。
 *
 * 字段名与 Go 端 `ChatOrchestrationMode` 字符串值对齐（DSN §4.3, §4.8.4）。
 */
export type ChatOrchestrationMode =
  | 'freeform'
  | 'sequential'
  | 'concurrent'
  | 'handoff'
  | 'groupchat'

/**
 * OrchestrationConfig (DSN_27 §4.3) 是 orchestration_config JSON 列的反序列化
 * 结构。不同 mode 用不同字段，未用字段保持 undefined。
 */
export interface OrchestrationConfig {
  /** Sequential: agent 顺序，按数组下标循环。 */
  agent_order?: string[]
  /** Sequential: 循环几轮后停止（0 = 仅一轮，K = K+1 轮）。 */
  rounds?: number
  /** GroupChat: selection 策略名。"perception"(默认) | "round_robin"。 */
  selection_func?: 'perception' | 'round_robin'
  /** GroupChat: round-robin 模式下每轮选 N 个（默认 1）。 */
  select_per_turn?: number
  /** Handoff: 连续多少轮无 @ 目标后停止（默认 2）。 */
  handoff_idle_limit?: number
}

export interface Room {
  id: string
  name: string
  purpose?: string
  task_id?: string
  room_type: 'group' | 'direct'
  phase: string
  status: string
  created_by: string
  created_at: string
  unread_count?: number
  /** DSN_27: 编排模式（默认 freeform）。旧房间后端会回填 freeform。 */
  orchestration_mode: ChatOrchestrationMode
  /** DSN_27: 模式相关配置（按 mode 用不同字段）。省略时表示无配置。 */
  orchestration_config?: OrchestrationConfig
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
  created_at: string
  updated_at: string
  completed_at?: string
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
  /** langchain-only: which partner backend to use (anthropic / openai / ollama) */
  partner?: string
  external_skills: string[]
  tool_mode: ToolMode
  disabled_builtin_tools: string[]
  permission_mode: PermissionMode
}

export interface ExternalSkill {
  name: string
  description: string
  source: string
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

// Corp-level AI settings
export interface AISettings {
  stream_output: boolean
}

// Provider configuration
export interface ProviderConfig {
  id: string
  name: string
  type: string
  enabled: boolean
  model?: string
  base_url?: string
  /** langchain-only: which partner this config corresponds to */
  partner?: string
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
  created_at: string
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
