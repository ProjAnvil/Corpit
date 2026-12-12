import type {
  Corp,
  Agent,
  Room,
  Message,
  RoomMember,
  Task,
  TaskRun,
  Department,
  Memory,
  AuditLog,
  Artifact,
  AgentSettings,
  AISettings,
  ExternalSkill,
  SkillLibraryItem,
  AgentSkillAttachment,
  McpService,
  McpServicePayload,
  McpTestResult,
  ToolInfo,
  RoleTemplate,
  ProviderConfig,
  EncryptionStatus,
  PaginatedResponse,
  ToolApproval,
  ApprovalDecision,
  SessionRule,
  TrustedZone,
  SSEEvent,
  DecisionListResponse,
  DecisionRecordDetail,
  ChatOrchestrationMode,
  OrchestrationConfig,
  MemoryEngineConfig,
  ProbeEmbeddingModelsReq,
  ProbeEmbeddingModelsResp,
  UpdateMemoryEngineResp,
  DecisionEngineConfig,
  DecisionEngineTestResp,
  ReindexJobStatus,
  UvBinaryStatus,
  SystemUvDetection,
  PythonEnvStatus,
  PipPackage,
  CorpTemplate,
  TaskActivity,
  TaskReviewDecision,
  BootStatus,
} from '@/types'

const BASE = '/api/v1'

async function request<T>(path: string, options?: RequestInit): Promise<T> {
  const res = await fetch(`${BASE}${path}`, {
    headers: { 'Content-Type': 'application/json' },
    ...options,
  })
  if (!res.ok) {
    const body = await res.json().catch(() => ({}))
    throw new Error(body?.error?.message ?? `HTTP ${res.status}`)
  }
  return res.json()
}

// --- Boot ---

/** Read asynchronous agent boot progress and its bounded event history. */
export function getBootStatus(): Promise<BootStatus> {
  return request<BootStatus>('/boot/status')
}

// --- Corp ---

export function getCorp(): Promise<Corp> {
  return request<Corp>('/corp')
}

export function listCorps(): Promise<{ corps: Corp[] }> {
  return request<{ corps: Corp[] }>('/corps')
}

/** Templates the corp-creation dialog offers; exactly one carries default:true. */
export function listCorpTemplates(): Promise<{ templates: CorpTemplate[] }> {
  return request<{ templates: CorpTemplate[] }>('/corp-templates')
}

/**
 * Create a company. `template_id` is optional — omitting it creates an empty
 * corp; an unknown id is rejected server-side with 400.
 */
export function createCorp(body: {
  name: string
  mission: string
  template_id?: string
}): Promise<Corp> {
  return request<Corp>('/corps', {
    method: 'POST',
    body: JSON.stringify(body),
  })
}

/** Make another corp the active one; returns the newly active corp. */
export function switchCorp(corpId: string): Promise<Corp> {
  return request<Corp>('/corp/switch', {
    method: 'POST',
    body: JSON.stringify({ corp_id: corpId }),
  })
}

export function pauseCorp(): Promise<void> {
  return request('/corp/pause', { method: 'POST' })
}

export function resumeCorp(): Promise<void> {
  return request('/corp/resume', { method: 'POST' })
}

// --- Departments ---

export function listDepartments(): Promise<{ departments: Department[] }> {
  return request<{ departments: Department[] }>('/departments')
}

// --- Agents ---

export function listAgents(cursor?: string, limit?: number): Promise<PaginatedResponse<Agent>> {
  const params = new URLSearchParams()
  if (cursor) params.set('cursor', cursor)
  if (limit) params.set('limit', String(limit))
  const qs = params.toString()
  return request<PaginatedResponse<Agent>>(`/agents${qs ? `?${qs}` : ''}`)
}

export function getAgent(id: string): Promise<Agent> {
  return request<Agent>(`/agents/${encodeURIComponent(id)}`)
}

export function getAgentStatus(id: string): Promise<{ id: string; name: string; status: string }> {
  return request(`/agents/${encodeURIComponent(id)}/status`)
}

export function createAgent(data: {
  name: string
  role: string
  level: string
  dept_id: string
  provider: string
  model: string
  /** langchain-only: which partner backend this agent uses */
  partner?: string
  /** DSN_47 §9.2: credential profile, resolved by exact provider-config name at boot */
  provider_profile?: string
  persona?: string
  temperament?: string
  tool_mode?: string
  disabled_builtin_tools?: string[]
}): Promise<Agent> {
  return request<Agent>('/agents', {
    method: 'POST',
    body: JSON.stringify(data),
  })
}

export function deleteAgent(id: string): Promise<{ ok: boolean }> {
  return request<{ ok: boolean }>(`/agents/${encodeURIComponent(id)}`, {
    method: 'DELETE',
  })
}

/**
 * DSN_47 T20: PATCH /agents/:id — pointer semantics per field. Absent keys
 * are unchanged; dept_id "" explicitly unbinds the department.
 */
export function updateAgentBasic(
  id: string,
  data: { role?: string; level?: string; dept_id?: string },
): Promise<Agent> {
  return request<Agent>(`/agents/${encodeURIComponent(id)}`, {
    method: 'PATCH',
    body: JSON.stringify(data),
  })
}

export function batchDeleteAgents(ids: string[]): Promise<{ ok: boolean; deleted: number; errors: string[] }> {
  return request<{ ok: boolean; deleted: number; errors: string[] }>('/agents/batch-delete', {
    method: 'POST',
    body: JSON.stringify({ ids }),
  })
}

export function listRoleTemplates(): Promise<{ templates: RoleTemplate[] }> {
  return request<{ templates: RoleTemplate[] }>('/role-templates')
}

export function listAgentMemories(
  id: string,
  limit?: number,
): Promise<{ memories: Memory[] }> {
  const qs = limit ? `?limit=${limit}` : ''
  return request<{ memories: Memory[] }>(`/agents/${encodeURIComponent(id)}/memories${qs}`)
}

// --- Rooms ---

export function listRooms(): Promise<{ rooms: Room[] }> {
  return request<{ rooms: Room[] }>('/rooms')
}

export function getRoom(id: string): Promise<Room> {
  return request<Room>(`/rooms/${encodeURIComponent(id)}`)
}

/**
 * 列出房间消息(时间升序)。
 *
 * 分页参数:
 *  - `cursor`:朝"更新"方向的游标(取该项之后的消息);
 *  - `before`:朝"更早"方向的游标(取**严格早于**该消息的紧邻 limit 条,
 *    has_more = 是否还有更早,next_cursor = items[0].id 即下一页的 before 值)。
 *
 * `before` 与 `cursor` 互斥 —— 由调用方保证,此处不做互斥校验。
 */
export function listMessages(
  roomId: string,
  cursor?: string,
  limit?: number,
  before?: string,
): Promise<PaginatedResponse<Message>> {
  const params = new URLSearchParams()
  if (cursor) params.set('cursor', cursor)
  if (before) params.set('before', before)
  if (limit) params.set('limit', String(limit))
  const qs = params.toString()
  return request<PaginatedResponse<Message>>(
    `/rooms/${encodeURIComponent(roomId)}/messages${qs ? `?${qs}` : ''}`,
  )
}

export function listRoomMembers(roomId: string): Promise<{ members: RoomMember[] }> {
  return request<{ members: RoomMember[] }>(`/rooms/${encodeURIComponent(roomId)}/members`)
}

/**
 * createRoom POSTs a new room. 对齐 DSN_27 §4.8.4 的 createRoomReq：
 * - `schedulerType` 仍是 freeform 内部细分（event_driven / auto）
 * - `orchestrationMode` 是更高层调度语义，默认 freeform
 * - `orchestrationConfig` 按 mode 构造，undefined 时省略字段
 *
 * 不传 orchestration 字段时后端行为不变（向后兼容）。
 */
export function createRoom(
  name: string,
  purpose: string,
  agentIds: string[],
  schedulerType: string = 'event_driven',
  orchestration: { mode?: ChatOrchestrationMode; config?: OrchestrationConfig } = {},
): Promise<Room> {
  const body: Record<string, unknown> = {
    name,
    purpose,
    agent_ids: agentIds,
    scheduler_type: schedulerType,
  }
  if (orchestration.mode) {
    body.orchestration_mode = orchestration.mode
  }
  if (orchestration.config !== undefined) {
    body.orchestration_config = orchestration.config
  }
  return request<Room>('/rooms', {
    method: 'POST',
    body: JSON.stringify(body),
  })
}

export function sendMessage(
  roomId: string,
  senderId: string,
  content: string,
  type = 'text',
): Promise<Message> {
  return request<Message>(`/rooms/${encodeURIComponent(roomId)}/messages`, {
    method: 'POST',
    body: JSON.stringify({ sender_id: senderId, content, type }),
  })
}

export function addRoomMember(roomId: string, agentId: string): Promise<{ ok: boolean }> {
  return request<{ ok: boolean }>(`/rooms/${encodeURIComponent(roomId)}/members`, {
    method: 'POST',
    body: JSON.stringify({ agent_id: agentId }),
  })
}

export function archiveRoom(roomId: string): Promise<{ ok: boolean }> {
  return request<{ ok: boolean }>(`/rooms/${encodeURIComponent(roomId)}`, {
    method: 'DELETE',
  })
}

export function markRoomRead(roomId: string): Promise<{ ok: boolean }> {
  return request<{ ok: boolean }>(`/rooms/${encodeURIComponent(roomId)}/read`, {
    method: 'POST',
  })
}

export function cancelRoom(roomId: string): Promise<{ ok: boolean }> {
  return request<{ ok: boolean }>(`/rooms/${encodeURIComponent(roomId)}/cancel`, {
    method: 'POST',
  })
}

/** Stop one agent's generation without stopping the other agents in the room. */
export function cancelAgent(roomId: string, agentId: string): Promise<{ ok: boolean; agent_id: string; cancelled: boolean }> {
  return request(`/rooms/${encodeURIComponent(roomId)}/agents/${encodeURIComponent(agentId)}/cancel`, {
    method: 'POST',
  })
}

export interface RoomContextResult {
  ok: boolean
  action: 'clear' | 'compact'
  boundary_message_id: string
  messages_compacted: number
  summary_present: boolean
}

/** Apply the /clear or /compact context command to every agent in a room. */
export function applyRoomContext(roomId: string, action: 'clear' | 'compact'): Promise<RoomContextResult> {
  return request(`/rooms/${encodeURIComponent(roomId)}/context`, {
    method: 'POST',
    body: JSON.stringify({ action }),
  })
}

/**
 * Retry a single agent's reply for a trigger message (DSN_30 §5.7).
 * Manual-retry entry point for failed bubbles — "resend" semantics.
 *
 * Returns the new message_id (for streamingMessages correlation) and the
 * trigger_message_id that was used.
 */
export function retryAgent(
  roomId: string,
  agentId: string,
  triggerMessageId?: string,
): Promise<{ ok: boolean; message_id: string; trigger_message_id: string }> {
  return request(`/rooms/${encodeURIComponent(roomId)}/agents/${encodeURIComponent(agentId)}/retry`, {
    method: 'POST',
    body: JSON.stringify({ trigger_message_id: triggerMessageId ?? '' }),
  })
}

export function searchMessages(
  roomId: string,
  query: string,
  limit?: number,
): Promise<{ messages: Message[] }> {
  const params = new URLSearchParams({ q: query })
  if (limit) params.set('limit', String(limit))
  return request<{ messages: Message[] }>(
    `/rooms/${encodeURIComponent(roomId)}/messages/search?${params}`,
  )
}

export function searchAllMessages(
  query: string,
  limit?: number,
): Promise<{ messages: Message[] }> {
  const params = new URLSearchParams({ q: query })
  if (limit) params.set('limit', String(limit))
  return request<{ messages: Message[] }>(`/messages/search?${params}`)
}

// --- Agent settings ---

export function getAgentSettings(id: string): Promise<AgentSettings> {
  return request<AgentSettings>(`/agents/${encodeURIComponent(id)}/settings`)
}

export function updateAgentSettings(
  id: string,
  settings: Partial<AgentSettings>,
): Promise<AgentSettings> {
  return request<AgentSettings>(`/agents/${encodeURIComponent(id)}/settings`, {
    method: 'PUT',
    body: JSON.stringify(settings),
  })
}

// --- External Skills ---

export function listExternalSkills(): Promise<{ skills: ExternalSkill[] }> {
  return request<{ skills: ExternalSkill[] }>('/settings/skills')
}

// --- Skill assembly (DSN_39) ---

export function listSkillLibrary(): Promise<{ skills: SkillLibraryItem[] }> {
  return request<{ skills: SkillLibraryItem[] }>('/skills')
}

export function listAgentSkills(id: string): Promise<{ skills: AgentSkillAttachment[] }> {
  return request<{ skills: AgentSkillAttachment[] }>(`/agents/${encodeURIComponent(id)}/skills`)
}

export function attachAgentSkill(id: string, skill: string): Promise<{ skills: AgentSkillAttachment[] }> {
  return request<{ skills: AgentSkillAttachment[] }>(
    `/agents/${encodeURIComponent(id)}/skills/${encodeURIComponent(skill)}`,
    { method: 'POST' },
  )
}

export function detachAgentSkill(id: string, skill: string): Promise<{ skills: AgentSkillAttachment[] }> {
  return request<{ skills: AgentSkillAttachment[] }>(
    `/agents/${encodeURIComponent(id)}/skills/${encodeURIComponent(skill)}`,
    { method: 'DELETE' },
  )
}

/** Delete a skill from the library (DSN_47). Bundled skills are rejected
 *  server-side with 400; grants and role defaults cascade. */
export function deleteSkill(id: string): Promise<{ ok: boolean }> {
  return request<{ ok: boolean }>(`/skills/${encodeURIComponent(id)}`, { method: 'DELETE' })
}

// --- MCP services (DSN_40) ---

export function listMcpServices(): Promise<{ services: McpService[] }> {
  return request<{ services: McpService[] }>('/mcp/services')
}

export function createMcpService(payload: McpServicePayload): Promise<McpService> {
  return request<McpService>('/mcp/services', {
    method: 'POST',
    body: JSON.stringify(payload),
  })
}

export function updateMcpService(id: string, payload: McpServicePayload): Promise<McpService> {
  return request<McpService>(`/mcp/services/${encodeURIComponent(id)}`, {
    method: 'PATCH',
    body: JSON.stringify(payload),
  })
}

export function deleteMcpService(id: string): Promise<{ ok: boolean }> {
  return request<{ ok: boolean }>(`/mcp/services/${encodeURIComponent(id)}`, { method: 'DELETE' })
}

export function testMcpService(id: string): Promise<McpTestResult> {
  return request<McpTestResult>(`/mcp/services/${encodeURIComponent(id)}/test`, { method: 'POST' })
}

// --- Available Tools ---

export function listTools(): Promise<{ tools: ToolInfo[] }> {
  return request<{ tools: ToolInfo[] }>('/tools')
}

export function scanExternalSkills(path?: string): Promise<{ skills: ExternalSkill[] }> {
  return request<{ skills: ExternalSkill[] }>('/settings/skills/scan', {
    method: 'POST',
    body: JSON.stringify(path ? { path } : {}),
  })
}

// --- AI Settings ---

export function getAISettings(): Promise<AISettings> {
  return request<AISettings>('/settings/ai')
}

export function updateAISettings(settings: Partial<AISettings>): Promise<AISettings> {
  return request<AISettings>('/settings/ai', {
    method: 'PUT',
    body: JSON.stringify(settings),
  })
}

// --- Providers ---

export function listProviders(): Promise<{ providers: ProviderConfig[]; available_types: string[] }> {
  return request<{ providers: ProviderConfig[]; available_types: string[] }>('/providers')
}

export function getProvider(id: string): Promise<ProviderConfig> {
  return request<ProviderConfig>(`/providers/${encodeURIComponent(id)}`)
}

export function createProvider(data: {
  name: string
  type: string
  api_key?: string
  base_url?: string
  /** langchain-only: which partner backend this config corresponds to */
  partner?: string
  /** Optional pinned model id (e.g. deepseek/glm/qwen on an OpenAI-compatible base_url); empty = partner default */
  model?: string
  /** openai partner only: "responses" | "chat_completions"; "" = back to auto */
  api_style?: string
  /** Mark this config as the corp default service (clears other marks) */
  is_default?: boolean
  enabled?: boolean
}): Promise<ProviderConfig> {
  return request<ProviderConfig>('/providers', {
    method: 'POST',
    body: JSON.stringify(data),
  })
}

export function updateProvider(
  id: string,
  data: {
    api_key?: string
    base_url?: string
    /** Optional pinned model id; "" = clear back to the partner default */
    model?: string
    /** openai partner only: "responses" | "chat_completions"; "" = clear back to auto */
    api_style?: string
    /** Set/clear the corp default service mark (exclusive) */
    is_default?: boolean
    enabled?: boolean
  },
): Promise<ProviderConfig> {
  return request<ProviderConfig>(`/providers/${encodeURIComponent(id)}`, {
    method: 'PUT',
    body: JSON.stringify(data),
  })
}

export function deleteProvider(id: string): Promise<{ ok: boolean }> {
  return request<{ ok: boolean }>(`/providers/${encodeURIComponent(id)}`, {
    method: 'DELETE',
  })
}

export function getProviderAPIKey(
  id: string,
  reveal = false,
): Promise<{ api_key: string; masked: boolean }> {
  return request<{ api_key: string; masked: boolean }>(
    `/providers/${encodeURIComponent(id)}/api-key?reveal=${reveal}`,
  )
}

export function pingProvider(id: string): Promise<{ ok: boolean; error?: string }> {
  return request<{ ok: boolean; error?: string }>(
    `/providers/${encodeURIComponent(id)}/ping`,
    { method: 'POST' },
  )
}

export function pingTestProvider(data: {
  type: string
  api_key?: string
  model?: string
  base_url?: string
  /** langchain-only: which partner backend to ping */
  partner?: string
  /** openai partner only: ping with the selected API style */
  api_style?: string
}): Promise<{ ok: boolean; error?: string }> {
  return request<{ ok: boolean; error?: string }>('/providers/ping-test', {
    method: 'POST',
    body: JSON.stringify(data),
  })
}

// --- Security / Encryption ---

export function getEncryptionStatus(): Promise<EncryptionStatus> {
  return request<EncryptionStatus>('/security/encryption-status')
}

export function generateEncryptionKey(): Promise<{
  created: boolean
  initialized: boolean
}> {
  return request<{ created: boolean; initialized: boolean }>(
    '/security/encryption-key',
    { method: 'POST' },
  )
}

// --- Tasks ---

/**
 * List tasks. `opts.archived` selects the archived board (only tasks with
 * archived_at); the default call lists the active board, which excludes them.
 */
export function listTasks(
  status?: string,
  opts?: { archived?: boolean },
): Promise<PaginatedResponse<Task>> {
  const params = new URLSearchParams()
  if (status) params.set('status', status)
  if (opts?.archived) params.set('archived', 'true')
  const qs = params.toString()
  return request<PaginatedResponse<Task>>(`/tasks${qs ? `?${qs}` : ''}`)
}

export function getTask(id: string): Promise<Task> {
  return request<Task>(`/tasks/${encodeURIComponent(id)}`)
}

export function listArtifacts(taskId: string): Promise<{ artifacts: Artifact[] }> {
  return request<{ artifacts: Artifact[] }>(`/tasks/${encodeURIComponent(taskId)}/artifacts`)
}

/** Run history of a task, newest first (GET /tasks/:id/runs?limit=N). */
export function listTaskRuns(id: string, limit?: number): Promise<{ runs: TaskRun[] }> {
  const qs = limit ? `?limit=${limit}` : ''
  return request<{ runs: TaskRun[] }>(`/tasks/${encodeURIComponent(id)}/runs${qs}`)
}

// Human supervision endpoints (kanban board actions). The server attributes
// the write to `actor` (defaults to "human") so audit rows answer who moved
// the card; 409 means the card moved concurrently — re-read and retry.
export function updateTaskStatus(
  id: string,
  status: Task['status'],
  actor?: string,
): Promise<Task> {
  return request<Task>(`/tasks/${encodeURIComponent(id)}/status`, {
    method: 'PATCH',
    body: JSON.stringify({ status, actor }),
  })
}

export function assignTask(id: string, agentId: string): Promise<Task> {
  return request<Task>(`/tasks/${encodeURIComponent(id)}/assign`, {
    method: 'POST',
    body: JSON.stringify({ agent_id: agentId }),
  })
}

export function cancelTask(id: string): Promise<Task> {
  return request<Task>(`/tasks/${encodeURIComponent(id)}`, { method: 'DELETE' })
}

/** Human review of a task in `in_review` (POST /tasks/:id/review):
 *  approve → completed; reject (with an optional note) → requeued for redo.
 *  400 when the decision is invalid or the task is not awaiting review. */
export function reviewTask(id: string, decision: TaskReviewDecision, note?: string): Promise<Task> {
  const body: { decision: TaskReviewDecision; note?: string } = { decision }
  if (note) body.note = note
  return request<Task>(`/tasks/${encodeURIComponent(id)}/review`, {
    method: 'POST',
    body: JSON.stringify(body),
  })
}

/** Assignee's MCP tool calls since the latest run started (newest last; may be empty). */
export function listTaskActivity(id: string): Promise<{ activity: TaskActivity[] }> {
  return request<{ activity: TaskActivity[] }>(`/tasks/${encodeURIComponent(id)}/activity`)
}

// --- Blocked-task lifecycle (continue vs start over) ---
//
// Both endpoints act on `blocked` tasks only (400 otherwise):
//   resume  — requeue the task; the next attempt replays done-step results
//             instead of re-running those steps (继续)
//   restart — reset step progress and requeue; the assignee re-plans and
//             redoes every step (重新开始)

export function resumeTask(id: string): Promise<Task> {
  return request<Task>(`/tasks/${encodeURIComponent(id)}/resume`, {
    method: 'POST',
    body: JSON.stringify({}),
  })
}

export function restartTask(id: string): Promise<Task> {
  return request<Task>(`/tasks/${encodeURIComponent(id)}/restart`, {
    method: 'POST',
    body: JSON.stringify({}),
  })
}

// --- Archive (归档 / 恢复) ---
//
// Settled tasks (completed/cancelled) archive directly; any other status is
// rejected with 400 unless abandon=true (放弃并归档, which also cancels the
// task and cascades to subtasks server-side). Unarchive restores the task to
// its pre-archive column with the status unchanged.

export function archiveTask(id: string, abandon?: boolean): Promise<Task> {
  return request<Task>(`/tasks/${encodeURIComponent(id)}/archive`, {
    method: 'POST',
    body: JSON.stringify(abandon ? { abandon: true } : {}),
  })
}

export function unarchiveTask(id: string): Promise<Task> {
  return request<Task>(`/tasks/${encodeURIComponent(id)}/unarchive`, {
    method: 'POST',
    body: JSON.stringify({}),
  })
}

// --- Decisions ---

export function listDecisions(params: {
  agent_id?: string
  room_id?: string
  decision?: string
  date_from?: string
  date_to?: string
  cursor?: string
  limit?: number
} = {}): Promise<DecisionListResponse> {
  const qs = new URLSearchParams()
  Object.entries(params).forEach(([key, value]) => {
    if (value !== undefined && value !== null && value !== '') qs.set(key, String(value))
  })
  const query = qs.toString()
  return request<DecisionListResponse>(`/decisions${query ? `?${query}` : ''}`)
}

export function getDecision(id: string): Promise<DecisionRecordDetail> {
  return request<DecisionRecordDetail>(`/decisions/${encodeURIComponent(id)}`)
}

// --- Audit ---

export interface AuditLogFilters {
  limit?: number
  agent_id?: string
  action?: string
  since?: string
}

export function listLogs(filters?: AuditLogFilters): Promise<{ logs: AuditLog[] }> {
  const params = new URLSearchParams()
  if (filters?.limit) params.set('limit', String(filters.limit))
  if (filters?.agent_id) params.set('agent_id', filters.agent_id)
  if (filters?.action) params.set('action', filters.action)
  if (filters?.since) params.set('since', filters.since)
  const qs = params.toString()
  return request<{ logs: AuditLog[] }>(`/logs${qs ? `?${qs}` : ''}`)
}

// --- Tool Approvals (supervised permission mode + DSN_26 boundary tiers) ---

export function listPendingApprovals(): Promise<{ approvals: ToolApproval[] }> {
  return request<{ approvals: ToolApproval[] }>('/tool-approvals')
}

export function resolveToolApproval(
  id: string,
  decision: ApprovalDecision,
  message?: string,
): Promise<{ ok: boolean }> {
  return request<{ ok: boolean }>(`/tool-approvals/${encodeURIComponent(id)}`, {
    method: 'POST',
    body: JSON.stringify({ decision, message: message ?? '' }),
  })
}

export function listApprovalRules(): Promise<{ rules: SessionRule[] }> {
  return request<{ rules: SessionRule[] }>('/tool-approvals/rules')
}

export function removeApprovalRule(id: string): Promise<{ ok: boolean }> {
  return request<{ ok: boolean }>(`/tool-approvals/rules/${encodeURIComponent(id)}`, {
    method: 'DELETE',
  })
}

// --- TrustedZone (DSN_26 L3 boundary directories, agent-scoped) ---

/**
 * listTrustedZones fetches the L3 trusted-zone list for an agent. These are the
 * persistent boundary directories (sandbox_zones table) the agent is authorized
 * to operate in, including the auto-created workspace and any user-approved
 * out-of-bounds paths.
 */
export function listTrustedZones(
  agentID: string,
): Promise<{ zones: TrustedZone[]; permission_label: Record<string, string> }> {
  return request<{ zones: TrustedZone[]; permission_label: Record<string, string> }>(
    `/agents/${encodeURIComponent(agentID)}/trusted-zones`,
  )
}

/**
 * removeTrustedZone deletes a single trusted zone. The agent's sandbox cache is
 * invalidated server-side, so subsequent tool calls to that path will once again
 * be treated as out-of-bounds.
 */
export function removeTrustedZone(agentID: string, zoneID: string): Promise<{ ok: boolean }> {
  return request<{ ok: boolean }>(
    `/agents/${encodeURIComponent(agentID)}/trusted-zones/${encodeURIComponent(zoneID)}`,
    { method: 'DELETE' },
  )
}

// --- SSE ---

export interface SSECallbacks {
  onEvent: (event: SSEEvent) => void
  onReconnect?: () => void
  onDisconnect?: () => void
  onConnect?: () => void
}

export function connectSSE(
  callbacks: SSECallbacks,
  types?: string[],
): EventSource {
  const qs = types?.length ? `?types=${types.join(',')}` : ''
  const es = new EventSource(`${BASE}/ws${qs}`)
  let wasConnected = false

  es.onopen = () => {
    callbacks.onConnect?.()
    if (wasConnected && callbacks.onReconnect) {
      callbacks.onReconnect()
    }
    wasConnected = true
  }

  es.onerror = () => {
    if (wasConnected) {
      callbacks.onDisconnect?.()
    }
  }

  es.onmessage = (e) => {
    try {
      const parsed = JSON.parse(e.data)
      callbacks.onEvent(parsed)
    } catch {
      // ignore parse errors
    }
  }

  return es
}

// --- Metrics ---

export interface MetricsSnapshot {
  timestamp: string
  provider_metrics: Record<string, ProviderMetric>
  agent_metrics: Record<string, AgentMetric>
  system_metrics: SystemMetric
}

export interface ProviderMetric {
  name: string
  total_requests: number
  total_errors: number
  error_rate: number
  avg_response_time_ms: number
  p50_response_time_ms: number
  p95_response_time_ms: number
  p99_response_time_ms: number
  total_tokens_in: number
  total_tokens_out: number
  last_request_time: string
}

export interface AgentMetric {
  agent_id: string
  agent_name: string
  total_chats: number
  total_work_tasks: number
  total_think_time_ms: number
  avg_think_time_ms: number
  last_active_time: string
  current_status: string
}

export interface SystemMetric {
  active_schedulers: number
  total_messages: number
  total_tasks: number
  uptime_ms: number
}

export function getMetrics(): Promise<MetricsSnapshot> {
  return request<MetricsSnapshot>('/metrics')
}

export function getProviderMetrics(): Promise<{ providers: Record<string, ProviderMetric> }> {
  return request<{ providers: Record<string, ProviderMetric> }>('/metrics/providers')
}

export function getAgentMetrics(): Promise<{ agents: Record<string, AgentMetric> }> {
  return request<{ agents: Record<string, AgentMetric> }>('/metrics/agents')
}

// --- Memory engine configuration & reindex (20260706-memory-engine-config-exposure) ---
//
// Five endpoints (POST /corps is reused and already supports an optional
// `memory_engine` payload). These functions cover PATCH/POST/GET on the
// four dedicated routes.

/**
 * updateCorpMemoryEngine PATCHes a new memory_engine config to the corp and
 * triggers a runtime engine reload. Returns the active engine type so the
 * caller can prompt the user to reindex historical memories after switching
 * the LadyM embedding provider.
 */
export function updateCorpMemoryEngine(
  corpId: string,
  config: MemoryEngineConfig,
): Promise<UpdateMemoryEngineResp> {
  return request<UpdateMemoryEngineResp>(
    `/corps/${encodeURIComponent(corpId)}/memory-engine`,
    { method: 'PATCH', body: JSON.stringify({ memory_engine: config }) },
  )
}

/**
 * getCorpMemoryEngine reads the corp's persisted memory_engine configuration
 * for form repopulation. The response always carries a concrete `type`
 * (corps without a persisted segment return `{"type":"ladym"}`), so callers
 * can bind directly without special-casing "no config".
 */
export function getCorpMemoryEngine(corpId: string): Promise<MemoryEngineConfig> {
  return request<MemoryEngineConfig>(
    `/corps/${encodeURIComponent(corpId)}/memory-engine`,
  )
}

// --- Decision engine configuration (DSN_44) ---

/**
 * getCorpDecisionEngine reads the corp's persisted decision_engine segment
 * (DSN_44). The response always carries a concrete `type` (corps without a
 * segment return `{"type":"builtin"}`), so the settings form can bind
 * directly without special-casing "no config".
 */
export function getCorpDecisionEngine(corpId: string): Promise<DecisionEngineConfig> {
  return request<DecisionEngineConfig>(
    `/corps/${encodeURIComponent(corpId)}/decision-engine`,
  )
}

/**
 * updateCorpDecisionEngine persists the decision_engine segment and hot-swaps
 * the live engine — the next CONSIDER-zone message is judged by the new
 * engine. An inline `systemone.api_key` is upserted into the encrypted
 * provider_configs store; it is never echoed back.
 */
export function updateCorpDecisionEngine(
  corpId: string,
  config: DecisionEngineConfig,
): Promise<DecisionEngineConfig> {
  return request<DecisionEngineConfig>(
    `/corps/${encodeURIComponent(corpId)}/decision-engine`,
    { method: 'PATCH', body: JSON.stringify(config) },
  )
}

/**
 * testCorpDecisionEngine probes a decision engine with UNSAVED values: the
 * endpoint fires one real /v1/systemone call with a sample participation
 * state and reports ok / latency / probability. Nothing is persisted — both
 * backends (local Ollama and TypeSafe cloud) can be validated before save.
 */
export function testCorpDecisionEngine(
  corpId: string,
  config: DecisionEngineConfig,
): Promise<DecisionEngineTestResp> {
  return request<DecisionEngineTestResp>(
    `/corps/${encodeURIComponent(corpId)}/decision-engine/test`,
    { method: 'POST', body: JSON.stringify(config) },
  )
}

/**
 * probeEmbeddingModels statelessly queries the given provider for available
 * embedding models. The endpoint does not read any saved corp config — the
 * caller passes provider + baseURL + apiKey directly so the dropdown can be
 * populated before the user saves.
 */
export function probeEmbeddingModels(
  req: ProbeEmbeddingModelsReq,
): Promise<ProbeEmbeddingModelsResp> {
  return request<ProbeEmbeddingModelsResp>('/memory/probe-embedding-models', {
    method: 'POST',
    body: JSON.stringify(req),
  })
}

/**
 * startReindex triggers an asynchronous reindex of the corp's memories into
 * the vector index. Returns the job status immediately — the actual reindex
 * runs in the background. Calling again while a job is running returns the
 * existing job's status (no duplicate).
 */
export function startReindex(
  corpId: string,
  opts?: { owner_id?: string; scope?: string },
): Promise<ReindexJobStatus> {
  const body: Record<string, string> = {}
  if (opts?.owner_id) body.owner_id = opts.owner_id
  if (opts?.scope) body.scope = opts.scope
  return request<ReindexJobStatus>(
    `/corps/${encodeURIComponent(corpId)}/memory/reindex`,
    { method: 'POST', body: JSON.stringify(body) },
  )
}

/**
 * getReindexStatus polls the most recent or currently running reindex job.
 *
 * Returns `{status: 'idle'}` when no reindex has ever been started — the
 * backend responds 404 with `{status: 'no reindex job'}`, which we coerce
 * into an idle snapshot so callers don't have to special-case the rejection.
 */
export async function getReindexStatus(
  corpId: string,
): Promise<ReindexJobStatus> {
  const res = await fetch(
    `${BASE}/corps/${encodeURIComponent(corpId)}/memory/reindex`,
    { headers: { 'Content-Type': 'application/json' } },
  )
  if (res.status === 404) {
    // No job has ever been started for this corp.
    return { status: 'idle', added: 0, started_at: '' }
  }
  if (!res.ok) {
    const body = await res.json().catch(() => ({}))
    throw new Error(body?.error?.message ?? `HTTP ${res.status}`)
  }
  return res.json()
}

// ---------------------------------------------------------------------------
// DSN_32 — uv Python Bridge management plane API (§11.4 + §12.3)
//
// 8 endpoints split into two groups:
//   1. uv binary management (global, not per-corp) — GET/PUT/POST /settings/uv
//   2. persistent Python environment (per-corp) — /corps/:id/python-env/*
// ---------------------------------------------------------------------------

// --- uv binary management (global) ---

/**
 * getUvStatus returns the current uv binary resolution status.
 * Read-only: the backend uses allowDownload=false so this never triggers a
 * ~30MB download (DSN_32 §4.4.1).
 */
export function getUvStatus(): Promise<UvBinaryStatus> {
  return request<UvBinaryStatus>('/settings/uv')
}

/**
 * setUvPath sets (or clears with empty string) the explicit uv binary path
 * in global app_settings. Returns the updated resolution status.
 */
export function setUvPath(path: string): Promise<UvBinaryStatus> {
  return request<UvBinaryStatus>('/settings/uv', {
    method: 'PUT',
    body: JSON.stringify({ binary_path: path }),
  })
}

/**
 * detectSystemUv triggers an OS-level uv detection via exec.LookPath.
 * Read-only: only runs PATH lookup, never downloads.
 */
export function detectSystemUv(): Promise<SystemUvDetection> {
  return request<SystemUvDetection>('/settings/uv/detect', { method: 'POST' })
}

// --- persistent Python environment (per-corp) ---

/**
 * createPythonEnv creates/initializes the corp's persistent Python environment.
 * Idempotent: if the env already exists the backend returns its status without
 * error (DSN_32 §12.2.3). May take up to 120s on first run (Python runtime
 * download).
 */
export function createPythonEnv(corpId: string): Promise<PythonEnvStatus> {
  return request<PythonEnvStatus>(`/corps/${encodeURIComponent(corpId)}/python-env`, {
    method: 'POST',
  })
}

/** getPythonEnvStatus returns whether the corp's persistent venv exists. */
export function getPythonEnvStatus(corpId: string): Promise<PythonEnvStatus> {
  return request<PythonEnvStatus>(`/corps/${encodeURIComponent(corpId)}/python-env`)
}

/** listPythonPackages lists installed packages in the corp's venv. */
export function listPythonPackages(corpId: string): Promise<{ packages: PipPackage[] }> {
  return request<{ packages: PipPackage[] }>(
    `/corps/${encodeURIComponent(corpId)}/python-env/packages`,
  )
}

/**
 * installPythonPackage installs one or more packages (e.g. ["httpx", "numpy"])
 * into the corp's venv. Synchronous: blocks until install completes or times
 * out (300s, DSN_32 §4.5.5).
 */
export function installPythonPackage(
  corpId: string,
  packages: string[],
): Promise<{ installed: string[] }> {
  return request<{ installed: string[] }>(
    `/corps/${encodeURIComponent(corpId)}/python-env/packages`,
    { method: 'POST', body: JSON.stringify({ packages }) },
  )
}

/** uninstallPythonPackage removes a single package from the corp's venv. */
export function uninstallPythonPackage(
  corpId: string,
  pkg: string,
): Promise<{ ok: boolean }> {
  return request<{ ok: boolean }>(
    `/corps/${encodeURIComponent(corpId)}/python-env/packages/${encodeURIComponent(pkg)}`,
    { method: 'DELETE' },
  )
}
