import { test as base, expect, type APIRequestContext, type Page } from '@playwright/test'
import type {
  Agent,
  AgentSkillAttachment,
  AISettings,
  AuditLog,
  Corp,
  Department,
  Message,
  Room,
  RoomMember,
  SkillLibraryItem,
  McpService,
  Task,
} from '../src/types'

/**
 * E2E fixture 层：在 page.route 网络层 mock /api/v1/* 的后端契约。
 *
 * - 真实浏览器 + 真实前端代码，只有后端响应是 fixture 数据；
 * - World 是可变对象：测试可以在运行中 push 消息/房间，后续 GET 会看到；
 * - SSE（/api/v1/ws）不在此层 mock —— route.fallback() 放行到 vite 插件
 *   e2eSSEServer 的真实常驻连接，用 emitSSE() 按需推送事件。
 */

const T0 = '2026-09-01T09:00:00+08:00'

export interface World {
  corp: Corp
  agents: Agent[]
  departments: Department[]
  rooms: Room[]
  /** 全量消息表（按 room_id 过滤返回） */
  messages: Message[]
  roomMembers: Record<string, RoomMember[]>
  tasks: Task[]
  logs: AuditLog[]
  /** 捕获到的 POST /rooms 请求体，供创建流程断言 */
  createRoomRequests: Record<string, unknown>[]
  /** 技能库（GET /skills）— DSN_39 装配台 */
  skillLibrary: SkillLibraryItem[]
  /** agentId → 已装配技能（GET/POST/DELETE /agents/:id/skills） */
  agentSkills: Record<string, AgentSkillAttachment[]>
  /** MCP 服务注册表（DSN_40）与各 agent 的 settings 侧 mcp 状态 */
  mcpServices: McpService[]
  /** agentId → { mcp_services, allow_all_mcp }（GET/PUT settings 的可变部分） */
  agentMcp: Record<string, { mcp_services: string[]; allow_all_mcp?: boolean }>
  _idSeq: number
}

export function makeWorld(): World {
  return {
    corp: {
      id: 'corp-1',
      name: '星尘科技',
      mission: '做出用户真正需要的产品',
      status: 'running',
      created_at: T0,
    },
    departments: [
      { id: 'dept-eng', name: '工程部', description: '产品研发', head_agent_id: 'agent-ada', created_at: T0 },
      { id: 'dept-prod', name: '产品部', description: '产品规划', head_agent_id: 'agent-bella', created_at: T0 },
    ],
    agents: [
      { id: 'agent-ada', name: '艾达', role: 'CEO', level: 'CEO', dept_id: 'dept-eng', reports_to: undefined, provider: 'langchain', model: 'claude-sonnet-4-5', status: 'thinking', created_at: T0 },
      { id: 'agent-xiao', name: '小明', role: '工程师', level: 'IC', dept_id: 'dept-eng', reports_to: 'agent-ada', provider: 'langchain', model: 'claude-sonnet-4-5', status: 'idle', created_at: T0 },
      { id: 'agent-bella', name: '贝拉', role: '产品经理', level: 'Manager', dept_id: 'dept-prod', reports_to: 'agent-ada', provider: 'langchain', model: 'claude-sonnet-4-5', status: 'idle', created_at: T0 },
    ],
    rooms: [
      {
        id: 'room-general',
        name: '产品讨论组',
        purpose: '讨论产品方向',
        room_type: 'group',
        phase: 'chat',
        status: 'active',
        created_by: 'user',
        created_at: T0,
        unread_count: 0,
        orchestration_mode: 'freeform',
      },
      {
        id: 'room-direct-xiao',
        name: '',
        purpose: 'direct:agent-xiao',
        room_type: 'direct',
        phase: 'chat',
        status: 'active',
        created_by: 'user',
        created_at: T0,
        unread_count: 0,
        orchestration_mode: 'freeform',
      },
    ],
    messages: [
      { id: 'msg-1', room_id: 'room-general', sender_id: 'user', type: 'text', content: '大家好，新的迭代开始了', created_at: '2026-09-01T09:05:00+08:00' },
      { id: 'msg-2', room_id: 'room-general', sender_id: 'agent-xiao', type: 'text', content: '收到！我先梳理一下需求', created_at: '2026-09-01T09:06:00+08:00' },
    ],
    roomMembers: {
      'room-general': [
        { agent_id: 'agent-ada', joined_at: T0 },
        { agent_id: 'agent-xiao', joined_at: T0 },
        { agent_id: 'agent-bella', joined_at: T0 },
      ],
      'room-direct-xiao': [{ agent_id: 'agent-xiao', joined_at: T0 }],
    },
    tasks: [
      {
        id: 'task-1',
        title: '编写 API 文档',
        description: '补充 v1 接口说明',
        assigned_to: 'agent-xiao',
        created_by: 'user',
        status: 'in_progress',
        priority: 2,
        room_id: 'room-general',
        room_name: '产品讨论组',
        created_at: T0,
        updated_at: T0,
      },
      {
        id: 'task-2',
        title: '设计登录页改版方案',
        description: '高优先级',
        assigned_to: undefined,
        created_by: 'user',
        status: 'created',
        priority: 3,
        created_at: T0,
        updated_at: T0,
      },
      {
        id: 'task-3',
        title: '部署测试环境',
        assigned_to: 'agent-bella',
        created_by: 'user',
        status: 'completed',
        priority: 1,
        created_at: T0,
        updated_at: T0,
        completed_at: T0,
      },
    ],
    logs: [
      { id: 'log-1', agent_id: 'agent-xiao', action: 'tool_call', detail: { tool: 'Read', path: 'README.md' }, created_at: '2026-09-01T10:00:00+08:00' },
      { id: 'log-2', agent_id: 'agent-ada', action: 'message_sent', detail: { room: 'room-general' }, created_at: '2026-09-01T11:00:00+08:00' },
    ],
    createRoomRequests: [],
    mcpServices: [
      { id: 'mcp-1', name: 'github', transport: 'stdio', command: 'npx', args: ['-y', 'github-mcp'], url: '', env_configured: false, headers_configured: false, enabled: true, used_by_count: 3, created_at: T0 },
      { id: 'mcp-2', name: 'docs', transport: 'http', command: '', args: [], url: 'https://docs.example/mcp', env_configured: false, headers_configured: true, enabled: true, used_by_count: 3, created_at: T0 },
      { id: 'mcp-3', name: 'legacy-sse', transport: 'sse', command: '', args: [], url: 'https://sse.example', env_configured: false, headers_configured: false, enabled: false, used_by_count: 0, created_at: T0 },
    ],
    agentMcp: {},
    skillLibrary: [
      { name: 'divergent-thinking', description: '发散思维引导：先发散后收敛，产出多方案对比', source: 'bundled', enabled: true },
      { name: 'structured-breakdown', description: 'MECE 结构化拆解到可执行任务', source: 'bundled', enabled: true },
      { name: 'five-whys', description: '五问根因分析：表象→因果链→真因→对策', source: 'bundled', enabled: true },
      { name: 'stakeholder-perspective', description: '干系人地图与换位沟通', source: 'bundled', enabled: true },
      { name: 'legacy-skill', description: '已停用的技能', source: 'workspace', enabled: false },
    ],
    agentSkills: {
      'agent-bella': [
        { name: 'divergent-thinking', description: '发散思维引导', source: 'bundled', pinned: true, origin: 'builtin' },
      ],
      'agent-ada': [
        { name: 'structured-breakdown', description: 'MECE 拆解', source: 'bundled', pinned: true, origin: 'builtin' },
      ],
    },
    _idSeq: 100,
  }
}

function nextId(world: World, prefix: string): string {
  return `${prefix}-${world._idSeq++}`
}

function nowIso(): string {
  return new Date().toISOString()
}

const AGENT_SETTINGS = {
  personality: { persona: '认真负责，沟通清晰', temperament: 'balanced' },
  allowed_tools: [],
  max_turns: 25,
  provider: 'demo',
  model: 'demo-large',
  external_skills: [],
  tool_mode: 'restricted',
  disabled_builtin_tools: [],
  permission_mode: 'restricted',
}

interface MockResponse {
  status?: number
  body: unknown
}

const NOT_FOUND: unique symbol = Symbol('not-found')

/**
 * 按 (method, path) 解析 mock 响应。路径需按最长前缀优先排列
 * （如 /agents/:id/settings 在 /agents/:id 之前）。
 */
function resolve(
  method: string,
  path: string,
  url: URL,
  world: World,
  requestBody: () => Record<string, unknown>,
): MockResponse | typeof NOT_FOUND {
  const page_ = <T>(items: T[]) => ({ items, next_cursor: '', has_more: false })

  let m: RegExpMatchArray | null

  // --- SSE：放行到 vite e2eSSEServer 的真实连接 ---
  if (path === '/ws') return NOT_FOUND

  // --- Corp ---
  if (method === 'GET' && path === '/corp') return { body: world.corp }
  if (method === 'POST' && (path === '/corp/pause' || path === '/corp/resume')) return { body: {} }

  // --- Departments ---
  if (method === 'GET' && path === '/departments') return { body: { departments: world.departments } }

  // --- Agents（带查询参数的在裸路径之前匹配）---
  if (method === 'GET' && path === '/agents') return { body: page_(world.agents) }
  if (method === 'POST' && path === '/agents') {
    const body = requestBody()
    const agent: Agent = {
      id: nextId(world, 'agent'),
      name: String(body.name ?? ''),
      role: String(body.role ?? 'IC'),
      level: String(body.level ?? 'IC'),
      dept_id: String(body.dept_id ?? ''),
      provider: String(body.provider ?? 'langchain'),
      model: String(body.model ?? 'demo-large'),
      status: 'idle',
      created_at: nowIso(),
    }
    world.agents.push(agent)
    return { body: agent }
  }
  if (method === 'GET' && path === '/role-templates') return { body: { templates: [] } }
  if ((m = path.match(/^\/agents\/([^/]+)\/settings$/))) {
    if (method === 'GET') {
      const ov = world.agentMcp[m[1]!]
      return { body: { ...AGENT_SETTINGS, mcp_services: ov?.mcp_services ?? [], allow_all_mcp: ov?.allow_all_mcp } }
    }
    if (method === 'PUT' || method === 'PATCH') {
      const body = requestBody()
      const ov = world.agentMcp[m[1]!] ?? { mcp_services: [] }
      if (body.mcp_services !== undefined) ov.mcp_services = body.mcp_services as string[]
      if (body.allow_all_mcp !== undefined) ov.allow_all_mcp = !!body.allow_all_mcp
      world.agentMcp[m[1]!] = ov
      return { body: { ...AGENT_SETTINGS, mcp_services: ov.mcp_services, allow_all_mcp: ov.allow_all_mcp } }
    }
  }
  if (method === 'GET' && path === '/skills') return { body: { skills: world.skillLibrary } }
  if ((m = path.match(/^\/agents\/([^/]+)\/skills$/))) {
    return { body: { skills: world.agentSkills[m[1]] ?? [] } }
  }
  if ((m = path.match(/^\/agents\/([^/]+)\/skills\/([^/]+)$/))) {
    const agentId = m[1]!
    const skillName = decodeURIComponent(m[2]!)
    const list = () => world.agentSkills[agentId] ?? []
    if (method === 'GET') return { body: { skills: list() } }
    if (method === 'POST') {
      const lib = world.skillLibrary.find((sk) => sk.name === skillName)
      if (!lib) return { status: 404, body: { error: { code: 'not_found', message: 'skill not found' } } }
      const existing = list()
      if (!existing.some((sk) => sk.name === skillName)) {
        world.agentSkills[agentId] = [
          ...existing,
          { name: lib.name, description: lib.description, source: lib.source, pinned: false, origin: 'human' },
        ]
      }
      return { body: { skills: world.agentSkills[agentId] } }
    }
    if (method === 'DELETE') {
      const existing = list()
      const hit = existing.find((sk) => sk.name === skillName)
      if (!hit) return { status: 404, body: { error: { code: 'not_found', message: '该技能未装配到此 agent' } } }
      if (hit.pinned) return { status: 409, body: { error: { code: 'skill_pinned', message: '角色默认技能不可拆卸' } } }
      world.agentSkills[agentId] = existing.filter((sk) => sk.name !== skillName)
      return { body: { skills: world.agentSkills[agentId] } }
    }
  }
  // --- MCP services (DSN_40) ---
  if (method === 'GET' && path === '/mcp/services') {
    return { body: { services: world.mcpServices.map((svc) => ({ ...svc })) } }
  }
  if (method === 'POST' && path === '/mcp/services') {
    const body = requestBody()
    const name = String(body.name ?? '')
    if (!/^[a-z0-9][a-z0-9-]*$/.test(name)) {
      return { status: 400, body: { error: { code: 'bad_request', message: 'invalid name' } } }
    }
    if (world.mcpServices.some((x) => x.name === name)) {
      return { status: 409, body: { error: { code: 'conflict', message: 'duplicate name' } } }
    }
    const svc: McpService = {
      id: nextId(world, 'mcp'),
      name,
      transport: (body.transport ?? 'stdio') as McpService['transport'],
      command: String(body.command ?? ''),
      args: (body.args as string[]) ?? [],
      url: String(body.url ?? ''),
      env_configured: !!body.env,
      headers_configured: !!body.headers,
      enabled: body.enabled === undefined ? true : !!body.enabled,
      used_by_count: 0,
      created_at: nowIso(),
    }
    world.mcpServices.push(svc)
    return { status: 201, body: svc }
  }
  if ((m = path.match(/^\/mcp\/services\/([^/]+)$/))) {
    const id = m[1]!
    const idx = world.mcpServices.findIndex((x) => x.id === id)
    if (idx < 0) return { status: 404, body: { error: { code: 'not_found', message: 'service not found' } } }
    if (method === 'PATCH') {
      const body = requestBody()
      const svc = { ...world.mcpServices[idx]! }
      if (body.command !== undefined) svc.command = String(body.command)
      if (body.args !== undefined) svc.args = body.args as string[]
      if (body.url !== undefined) svc.url = String(body.url)
      if (body.enabled !== undefined) svc.enabled = !!body.enabled
      if (body.env) svc.env_configured = true
      if (body.remove_env) svc.env_configured = body.remove_env.length > 0 && svc.env_configured
      if (body.headers) svc.headers_configured = true
      if (body.remove_headers) svc.headers_configured = body.remove_headers.length > 0 && svc.headers_configured
      world.mcpServices[idx] = svc
      return { body: svc }
    }
    if (method === 'DELETE') {
      const [gone] = world.mcpServices.splice(idx, 1)
      // Prune whitelist references (server-side behavior).
      for (const list of Object.values(world.agentMcp)) {
        list.mcp_services = list.mcp_services.filter((n) => n !== gone!.name)
      }
      return { body: { ok: true } }
    }
  }
  if ((m = path.match(/^\/mcp\/services\/([^/]+)\/test$/))) {
    const svc = world.mcpServices.find((x) => x.id === m![1])
    if (!svc) return { status: 404, body: { error: { code: 'not_found', message: 'service not found' } } }
    if (svc.transport === 'sse') return { body: { ok: false, message: 'SSE 传输暂不支持自动测试' } }
    // Deterministic mock: stdio with command 'false' fails, everything else ok.
    const ok = svc.transport === 'http' || svc.command !== 'false'
    return { body: { ok, message: ok ? `连接正常（${svc.name} 1.0）` : '启动失败' } }
  }
  if ((m = path.match(/^\/agents\/([^/]+)\/memories$/))) return { body: { memories: [] } }
  if ((m = path.match(/^\/agents\/([^/]+)\/trusted-zones$/))) {
    return { body: { zones: [], permission_label: {} } }
  }
  if ((m = path.match(/^\/agents\/([^/]+)\/status$/))) {
    const agent = world.agents.find((a) => a.id === m![1])
    return agent ? { body: { id: agent.id, name: agent.name, status: agent.status } } : NOT_FOUND
  }
  if ((m = path.match(/^\/agents\/([^/]+)$/))) {
    if (method === 'GET') {
      const agent = world.agents.find((a) => a.id === m![1])
      return agent ? { body: agent } : { status: 404, body: { error: { message: 'agent not found' } } }
    }
    if (method === 'DELETE') return { body: { ok: true } }
  }
  if (method === 'POST' && path === '/agents/batch-delete') {
    return { body: { ok: true, deleted: (requestBody().ids as string[] | undefined)?.length ?? 0, errors: [] } }
  }

  // --- Rooms ---
  if (method === 'GET' && path === '/rooms') return { body: { rooms: world.rooms } }
  if (method === 'POST' && path === '/rooms') {
    const body = requestBody()
    world.createRoomRequests.push(body)
    const agentIds = (body.agent_ids as string[] | undefined) ?? []
    const room: Room = {
      id: nextId(world, 'room'),
      name: String(body.name ?? ''),
      purpose: String(body.purpose ?? ''),
      room_type: body.purpose?.startsWith('direct:') ? 'direct' : 'group',
      phase: 'chat',
      status: 'active',
      created_by: 'user',
      created_at: nowIso(),
      unread_count: 0,
      orchestration_mode: (body.orchestration_mode as Room['orchestration_mode']) ?? 'freeform',
    }
    world.rooms.unshift(room)
    world.roomMembers[room.id] = agentIds.map((agent_id) => ({ agent_id, joined_at: nowIso() }))
    return { body: room }
  }
  if ((m = path.match(/^\/rooms\/([^/]+)\/messages\/search$/))) {
    const q = (url.searchParams.get('q') ?? '').toLowerCase()
    const hits = world.messages.filter(
      (msg) => msg.room_id === m![1] && msg.content.toLowerCase().includes(q),
    )
    return { body: { messages: hits } }
  }
  if ((m = path.match(/^\/rooms\/([^/]+)\/messages$/))) {
    const roomId = m[1]
    if (method === 'GET') {
      const all = world.messages.filter((msg) => msg.room_id === roomId)
      const limit = Number(url.searchParams.get('limit') ?? 0)
      const items = limit > 0 ? all.slice(-limit) : all
      return { body: page_(items) }
    }
    if (method === 'POST') {
      const body = requestBody()
      const msg: Message = {
        id: nextId(world, 'msg'),
        room_id: roomId,
        sender_id: String(body.sender_id ?? 'user'),
        type: (body.type as Message['type']) ?? 'text',
        content: String(body.content ?? ''),
        created_at: nowIso(),
      }
      world.messages.push(msg)
      return { body: msg }
    }
  }
  if ((m = path.match(/^\/rooms\/([^/]+)\/members$/))) {
    const roomId = m[1]
    if (method === 'GET') return { body: { members: world.roomMembers[roomId] ?? [] } }
    if (method === 'POST') {
      const agentId = String(requestBody().agent_id ?? '')
      ;(world.roomMembers[roomId] ??= []).push({ agent_id: agentId, joined_at: nowIso() })
      return { body: { ok: true } }
    }
  }
  if ((m = path.match(/^\/rooms\/([^/]+)\/agents\/([^/]+)\/retry$/))) {
    return { body: { ok: true, message_id: nextId(world, 'msg'), trigger_message_id: '' } }
  }
  if ((m = path.match(/^\/rooms\/([^/]+)\/read$/)) && method === 'POST') return { body: { ok: true } }
  if ((m = path.match(/^\/rooms\/([^/]+)\/cancel$/)) && method === 'POST') return { body: { ok: true } }
  if ((m = path.match(/^\/rooms\/([^/]+)$/))) {
    const roomId = m[1]
    if (method === 'GET') {
      const room = world.rooms.find((r) => r.id === roomId)
      return room ? { body: room } : { status: 404, body: { error: { message: 'room not found' } } }
    }
    if (method === 'DELETE') {
      world.rooms = world.rooms.filter((r) => r.id !== roomId)
      return { body: { ok: true } }
    }
  }

  // --- 全局消息搜索 ---
  if (method === 'GET' && path === '/messages/search') return { body: { messages: [] } }

  // --- Settings / providers / tools ---
  if (path === '/settings/ai') {
    const ai: AISettings = { stream_output: true, agent_backend: 'langchain', langchain_partner: 'anthropic' }
    return { body: ai }
  }
  if (method === 'GET' && path === '/providers') {
    return { body: { providers: [], available_types: ['anthropic', 'openai', 'ollama'] } }
  }
  if (method === 'GET' && path === '/settings/skills') return { body: { skills: [] } }
  if (method === 'GET' && path === '/tools') return { body: { tools: [] } }

  // --- Tasks ---
  if (method === 'GET' && path === '/tasks') return { body: page_(world.tasks) }
  if ((m = path.match(/^\/tasks\/([^/]+)\/artifacts$/))) return { body: { artifacts: [] } }
  if ((m = path.match(/^\/tasks\/([^/]+)\/status$/)) && method === 'PATCH') {
    const task = world.tasks.find((t) => t.id === m![1])
    if (task) task.status = String(requestBody().status ?? task.status)
    return { body: task ?? {} }
  }
  if ((m = path.match(/^\/tasks\/([^/]+)\/assign$/)) && method === 'POST') {
    const task = world.tasks.find((t) => t.id === m![1])
    if (task) task.assigned_to = String(requestBody().agent_id ?? '')
    return { body: task ?? {} }
  }
  if ((m = path.match(/^\/tasks\/([^/]+)$/))) {
    if (method === 'GET') {
      const task = world.tasks.find((t) => t.id === m![1])
      return task ? { body: task } : NOT_FOUND
    }
    if (method === 'DELETE') return { body: {} }
  }

  // --- Audit / approvals / metrics ---
  if (method === 'GET' && path === '/logs') return { body: { logs: world.logs } }
  if (method === 'GET' && path === '/tool-approvals') return { body: { approvals: [] } }
  if (method === 'GET' && path === '/tool-approvals/rules') return { body: { rules: [] } }
  if (method === 'GET' && path === '/metrics') {
    return {
      body: {
        timestamp: nowIso(),
        provider_metrics: {},
        agent_metrics: {},
        system_metrics: { active_schedulers: 1, total_messages: world.messages.length, total_tasks: world.tasks.length, uptime_ms: 1000 },
      },
    }
  }

  // --- Memory engine / python bridge（仅子页访问时触发）---
  if ((m = path.match(/^\/corps\/([^/]+)\/memory-engine$/)) && method === 'GET') {
    return { body: { type: 'ladym' } }
  }
  if ((m = path.match(/^\/corps\/([^/]+)\/memory\/reindex$/)) && method === 'GET') {
    return { status: 404, body: { status: 'no reindex job' } }
  }
  if ((m = path.match(/^\/corps\/([^/]+)\/python-env\/packages$/)) && method === 'GET') {
    return { body: { packages: [] } }
  }
  if ((m = path.match(/^\/corps\/([^/]+)\/python-env$/)) && method === 'GET') {
    return { body: { exists: false } }
  }
  if (method === 'GET' && path === '/settings/uv') {
    return { body: { source: 'not-found', path: '', version: '', explicit_path: '', system_uv: null } }
  }
  if (method === 'GET' && path === '/security/encryption-status') {
    return { body: { initialized: false, has_encrypted_data: false, encrypted_count: 0 } }
  }

  return NOT_FOUND
}

async function installApiMock(page: Page, world: World) {
  await page.route('**/api/v1/**', async (route) => {
    const req = route.request()
    const url = new URL(req.url())
    const path = url.pathname.replace(/^\/api\/v1/, '')

    // SSE 放行到 vite e2eSSEServer（真实流式连接）
    if (path === '/ws') {
      await route.fallback()
      return
    }

    const bodies: Record<string, unknown>[] = []
    const requestBody = (): Record<string, unknown> => {
      if (bodies.length === 0) {
        try {
          bodies.push(req.postDataJSON() as Record<string, unknown>)
        } catch {
          bodies.push({})
        }
      }
      return bodies[0]
    }

    const res = resolve(req.method(), path, url, world, requestBody)
    if (res === NOT_FOUND) {
      // 未 mock 的端点：404 + 告警，便于发现遗漏（视图层大多静默容错）
      console.warn(`[e2e-mock] unmocked ${req.method()} ${path}`)
      await route.fulfill({
        status: 404,
        contentType: 'application/json',
        body: JSON.stringify({ error: { message: `e2e mock: unmocked ${req.method()} ${path}` } }),
      })
      return
    }
    await route.fulfill({
      status: res.status ?? 200,
      contentType: 'application/json',
      body: JSON.stringify(res.body ?? {}),
    })
  })
}

/** 等待应用的 SSE 连接真正建立（App mount 后才会连）。 */
export async function waitSseConnected(request: APIRequestContext) {
  await expect
    .poll(
      async () => {
        const res = await request.get('/api/v1/__e2e/sse/clients')
        return ((await res.json()) as { count: number }).count
      },
      { message: '等待应用 SSE 连接建立', timeout: 10_000 },
    )
    .toBeGreaterThan(0)
}

/** 通过真实 SSE 连接向应用广播事件（单事件或数组）。 */
export async function emitSSE(request: APIRequestContext, events: unknown | unknown[]) {
  const list = Array.isArray(events) ? events : [events]
  const res = await request.post('/api/v1/__e2e/sse', { data: list })
  expect(res.status(), 'emitSSE 控制端点应返回 204').toBe(204)
}

export const test = base.extend<{ world: World }, { page: Page }>({
  world: async ({}, use) => {
    await use(makeWorld())
  },
  page: async ({ page, world }, use) => {
    await installApiMock(page, world)
    await use(page)
  },
})

export { expect }
