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

export type PermissionMode = 'default' | 'supervised'

export interface AgentSettings {
  personality: {
    persona: string
    temperament: Temperament
  }
  allowed_tools: string[]
  max_turns: number
  provider: string
  model: string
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
  api_key?: string
  has_api_key: boolean
  created_at: string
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

// Tool approval types (supervised permission mode)
export interface ToolApproval {
  id: string
  agent_id: string
  agent_name: string
  tool_name: string
  input: Record<string, unknown>
  created_at: string
}

export type ApprovalDecision = 'allow' | 'deny' | 'always_allow' | 'always_deny'

export interface SessionRule {
  id: string
  tool_name: string
  decision: ApprovalDecision
  agent_id: string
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
