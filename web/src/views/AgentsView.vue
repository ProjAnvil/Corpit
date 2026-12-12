<script setup lang="ts">
import { ref, watch, computed, onMounted } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { useCorpStore } from '@/stores/corp'
import { useAgentActions } from '@/composables/useAgentActions'
import {
  getAgentSettings, updateAgentSettings, listTools, listProviders,
  createAgent, deleteAgent, batchDeleteAgents, listRoleTemplates,
  updateAgentBasic,
  listApprovalRules,
  pingProvider,
} from '@/api/client'
import type { AgentSettings, Temperament, ToolMode, ToolInfo, RoleTemplate, SessionRule, ProviderConfig, PermissionTier } from '@/types'
import AgentSkillsReadonly from '@/components/skills/AgentSkillsReadonly.vue'
import AgentMcpReadonly from '@/components/mcp/AgentMcpReadonly.vue'
import { agentColor, roleIcon } from '@/utils/agentColor'
import { PARTNER_MODEL_CANDIDATES, PARTNER_MODEL_HINTS, RETIRED_MODEL_ALIASES } from '@/constants/models'
import StatusBadge from '@/components/StatusBadge.vue'
import { isServiceBound } from '@/utils/agentReadiness'
import {
  Users, Brain, Wrench, Bot, Thermometer, Save, Check,
  Puzzle, Lock, Plus, Trash2, X, ShieldCheck, ShieldOff, User, ShieldAlert,
  Eye, Unlock,
} from 'lucide-vue-next'

const route = useRoute()
const router = useRouter()
const { t } = useI18n()
const corpStore = useCorpStore()
const { showCreateModal, batchDeleteMode, selectedForDelete, openCreate: openCreateModal, closeCreate, exitBatchDelete } = useAgentActions()

const agentId = computed(() => route.params.id as string | undefined)
const agent = computed(() => agentId.value ? corpStore.getAgent(agentId.value) : undefined)

// Settings state
const settings = ref<AgentSettings | null>(null)
const loading = ref(false)
const saving = ref(false)
const error = ref('')
const success = ref('')

// Editable fields
const persona = ref('')
const allowedTools = ref<string[]>([])
const maxTurns = ref(10)
const provider = ref('')
const model = ref('')
const partner = ref('')
// DSN_47 §9.2: credential profile, resolved by exact provider-config name
// at boot. Empty string = not set (legacy partner fallback).
const providerProfile = ref('')
const temperament = ref<Temperament>('balanced')
const toolMode = ref<ToolMode>('restricted')
const disabledBuiltinTools = ref<string[]>([])
// DSN_47 T23 (migrated from AgentSettingsPanel): permissionTier holds the
// canonical DSN_26 tier. The backend may return the legacy "default" alias;
// we normalize it to "restricted" on load so the radio group always reflects
// a real tier. New agents default to "restricted".
const permissionTier = ref<PermissionTier>('restricted')
// showOpenConfirm queues a switch to "open" behind the risk-confirmation
// modal (DSN_26 R5) — same pending semantics as the Panel implementation.
const showOpenConfirm = ref(false)

// Provider dropdown state (populated from listProviders per DSN_25 design A).
const availableTypes = ref<string[]>([])
const providerConfigs = ref<ProviderConfig[]>([])

function isProviderConfigured(t: string): boolean {
  return providerConfigs.value.some((p) => p.type === t && p.has_api_key)
}

// configuredProviderConfigs lists only provider configs that have an api key
// set — these are the only valid choices when binding a new agent to a
// provider instance (DSN_25 provider-binding refactor).
const configuredProviderConfigs = computed(() =>
  providerConfigs.value.filter((c) => c.has_api_key),
)

// selectableProfiles (DSN_47 §9.2): enabled langchain provider configs that
// can serve as credential profiles — keyed (has_api_key) or keyless with a
// base_url, mirroring the engine's keyless matching. Unlike
// configuredProviderConfigs, keyless proxy endpoints are included.
const selectableProfiles = computed(() =>
  providerConfigs.value.filter(
    (c) => c.type === 'langchain' && c.enabled && (c.has_api_key || c.base_url),
  ),
)

// Partner derived from the selected profile (read-only display; the save
// path sends it as the agent's partner).
const profileDerivedPartner = computed(() => {
  if (!providerProfile.value) return ''
  return providerConfigs.value.find((c) => c.name === providerProfile.value)?.partner ?? ''
})

// AC-11: a saved profile that is no longer selectable (missing or disabled)
// must be flagged instead of silently falling back.
const providerProfileMissing = computed(() =>
  provider.value === 'langchain' && !!providerProfile.value
  && !selectableProfiles.value.some((c) => c.name === providerProfile.value),
)

// Effective partner: profile-derived when a profile is set, otherwise the
// saved legacy partner.
const effectivePartner = computed(() =>
  provider.value === 'langchain'
    ? (providerProfile.value ? profileDerivedPartner.value : partner.value)
    : '',
)

// Role-template default model for this agent's role (AC-4 source detection).
const roleTemplateDefaultModel = computed(() => {
  const role = agent.value?.role
  if (!role) return ''
  return roleTemplates.value.find((tmpl) => tmpl.display_name === role)?.default_model ?? ''
})

// AC-4: the effective model and where it comes from — member settings >
// role template > engine default (partner SDK built-in).
const effectiveModelInfo = computed(() => {
  if (model.value) return { model: model.value, source: t('agents.sourceMemberSettings') }
  if (roleTemplateDefaultModel.value) return { model: roleTemplateDefaultModel.value, source: t('agents.sourceRoleTemplate') }
  return { model: PARTNER_MODEL_HINTS[effectivePartner.value] || '—', source: t('agents.sourceEngineDefault') }
})

// ── Model service layer (Phase 1 UX) ─────────────────────────────
// One user-facing concept: a "model service" is an enabled langchain
// provider config (name + partner + pinned model + endpoint). The agent
// binds by profile name; '' means unassigned (legacy partner fallback).
const modelService = computed({
  get: () => (provider.value === 'langchain' ? providerProfile.value : ''),
  set: (name: string) => {
    provider.value = 'langchain'
    providerProfile.value = name
    partner.value = name ? (providerConfigs.value.find((c) => c.name === name)?.partner ?? '') : ''
  },
})

const selectedService = computed(() =>
  providerConfigs.value.find((c) => c.name === modelService.value),
)
const servicePinnedModel = computed(() => selectedService.value?.model ?? '')
const servicePartner = computed(() =>
  selectedService.value?.partner ?? (provider.value === 'langchain' ? partner.value : ''),
)

// Two-state model: follow the service default (empty model — the backend
// resolution chain takes over) or pin an explicit id.
const modelOverride = computed({
  get: () => !!model.value,
  set: (on: boolean) => {
    if (!on) model.value = ''
  },
})

const retiredAliasWarning = computed(() =>
  RETIRED_MODEL_ALIASES.has(model.value.trim().toLowerCase()),
)

const partnerMismatchWarning = computed(() => {
  const m = model.value.trim().toLowerCase()
  if (!m) return false
  const p = servicePartner.value
  if (p === 'anthropic') return m.startsWith('gpt-') || m.startsWith('gemini-')
  if (p === 'openai') return m.startsWith('claude-') || m.startsWith('gemini-')
  if (p === 'gemini') return m.startsWith('claude-') || m.startsWith('gpt-')
  return false
})

const modelCandidates = computed(() => {
  const list = [...(PARTNER_MODEL_CANDIDATES[servicePartner.value] ?? [])]
  const pinned = servicePinnedModel.value
  if (pinned && !list.includes(pinned)) list.unshift(pinned)
  const tmpl = roleTemplateDefaultModel.value
  if (tmpl && !list.includes(tmpl)) list.push(tmpl)
  return list
})

// Runtime-effective chain (mirrors the engine boot precedence):
// member-pinned > selected service's pinned model > partner default table.
const effectiveChain = computed(() => [
  { label: '成员指定模型', value: model.value, hit: !!model.value },
  { label: '服务默认模型', value: servicePinnedModel.value, hit: !model.value && !!servicePinnedModel.value },
  { label: 'partner 默认', value: PARTNER_MODEL_HINTS[servicePartner.value] ?? '', hit: !model.value && !servicePinnedModel.value },
])

const effectiveModel = computed(() =>
  effectiveChain.value.find((l) => l.hit)?.value ?? '',
)

// Dirty check for the model tab only.
const modelTabSnapshot = ref('')
function snapshotModelTab() {
  modelTabSnapshot.value = JSON.stringify([modelService.value, model.value, maxTurns.value])
}
const modelTabDirty = computed(
  () => JSON.stringify([modelService.value, model.value, maxTurns.value]) !== modelTabSnapshot.value,
)

// Saved-config connectivity test for the selected service.
const modelTabPinging = ref(false)
const modelTabPingResult = ref<{ ok: boolean; error?: string } | null>(null)
async function pingSelectedService() {
  const svc = selectedService.value
  if (!svc) return
  modelTabPinging.value = true
  modelTabPingResult.value = null
  try {
    modelTabPingResult.value = await pingProvider(svc.id)
  } catch (e) {
    modelTabPingResult.value = { ok: false, error: (e as Error).message }
  } finally {
    modelTabPinging.value = false
  }
}

async function handleSaveModelTab() {
  await handleSave()
  snapshotModelTab()
}

// providerConfigLabel renders a human-readable label for a provider config
// instance, annotating type (and partner for langchain), e.g.
// "langchain-anthropic (LangChain · anthropic)".
function providerConfigLabel(c: ProviderConfig): string {
  const typeLabel = providerLabel(c.type)
  return c.type === 'langchain' && c.partner
    ? `${c.name} (${typeLabel} · ${c.partner})`
    : `${c.name} (${typeLabel})`
}

// onProviderConfigChange inherits provider/partner from the selected provider
// config instance into the newAgent form. DSN_47 §9.2: provider configs carry
// credentials only — the model comes from the role template (applyTemplate),
// not from the config.
function onProviderConfigChange(configId: string) {
  const cfg = providerConfigs.value.find((c) => c.id === configId)
  if (!cfg) {
    newAgent.value.provider = ''
    newAgent.value.partner = ''
    return
  }
  newAgent.value.provider = cfg.type
  newAgent.value.partner = cfg.type === 'langchain' ? (cfg.partner ?? '') : ''
}

function providerLabel(t: string): string {
  const labels: Record<string, string> = {
    openai: 'OpenAI', langchain: 'LangChain',
    gemini: 'Google Gemini', ollama: 'Ollama',
  }
  return labels[t] ?? t
}

// Settings tab navigation
type SettingsTab = 'profile' | 'personality' | 'tools' | 'skills' | 'model' | 'permissions'
const settingsTabKeys: readonly SettingsTab[] = [
  'profile', 'personality', 'tools', 'skills', 'model', 'permissions',
]

// DSN_47 T22: deep-link support — the initial tab comes from ?tab= in the
// URL; absent or invalid values fall back to 'profile'.
function resolveTabFromQuery(value: unknown): SettingsTab {
  return typeof value === 'string' && (settingsTabKeys as readonly string[]).includes(value)
    ? (value as SettingsTab)
    : 'profile'
}
const activeSettingsTab = ref<SettingsTab>(resolveTabFromQuery(route.query.tab))

// Keep the active tab in sync when ?tab= changes (e.g. re-entering the same
// agent detail with a different tab, or browser back/forward navigation).
watch(() => route.query.tab, (value) => {
  activeSettingsTab.value = resolveTabFromQuery(value)
})

// DSN_47 T20: basic info editing (role / level / dept) on the profile tab.
const basicRole = ref('')
const basicLevel = ref('IC')
const basicDeptId = ref('')
const savingBasic = ref(false)

watch(agent, (a) => {
  if (!a) return
  basicRole.value = a.role
  basicLevel.value = a.level || 'IC'
  basicDeptId.value = a.dept_id ?? ''
}, { immediate: true })

async function handleSaveBasic() {
  if (!agentId.value || !basicRole.value.trim()) return
  savingBasic.value = true
  error.value = ''
  success.value = ''
  try {
    await updateAgentBasic(agentId.value, {
      role: basicRole.value.trim(),
      level: basicLevel.value,
      // "" explicitly unbinds the department (PATCH pointer semantics).
      dept_id: basicDeptId.value,
    })
    await corpStore.fetchAgents()
    success.value = t('agents.basicSaved')
    setTimeout(() => (success.value = ''), 2000)
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    savingBasic.value = false
  }
}

// Available resources
const availableTools = ref<ToolInfo[]>([])

// Permission approval rules
const approvalRules = ref<SessionRule[]>([])
const loadingRules = ref(false)
const temperamentOptions: { value: Temperament; label: string; desc: string }[] = [
  { value: 'steady', label: '沉稳冷静', desc: '严谨理性，输出稳定可预测' },
  { value: 'balanced', label: '张弛有度', desc: '兼顾严谨与灵活' },
  { value: 'lively', label: '俏皮灵动', desc: '活泼有创意，表达更丰富' },
]

// Default tools that cannot be removed
const defaultTools = new Set([
  'corpit_whoami', 'corpit_list_departments', 'corpit_list_colleagues', 'corpit_get_agent_status',
  'corpit_send_message', 'corpit_get_messages', 'corpit_list_rooms',
  'corpit_list_members', 'corpit_invite_agent', 'corpit_direct_message',
  'corpit_leave_room', 'corpit_store_memory', 'corpit_search_memory',
  'corpit_recall_memory', 'corpit_list_my_tasks', 'corpit_update_task_status',
])

function isDefaultTool(name: string): boolean {
  return defaultTools.has(name)
}

async function loadSettings() {
  if (!agentId.value) return
  loading.value = true
  error.value = ''
  try {
    const [settingsRes, toolsRes, providersRes] = await Promise.all([
      getAgentSettings(agentId.value),
      listTools(),
      listProviders(),
    ])
    settings.value = settingsRes
    availableTools.value = toolsRes.tools ?? []
    availableTypes.value = providersRes.available_types ?? []
    providerConfigs.value = providersRes.providers ?? []
    persona.value = settingsRes.personality?.persona ?? ''
    allowedTools.value = settingsRes.allowed_tools ?? []
    maxTurns.value = settingsRes.max_turns || 10
    provider.value = settingsRes.provider ?? ''
    model.value = settingsRes.model ?? ''
    partner.value = settingsRes.partner ?? ''
    providerProfile.value = settingsRes.provider_profile ?? ''
    temperament.value = settingsRes.personality?.temperament || 'balanced'
    toolMode.value = settingsRes.tool_mode ?? 'restricted'
    disabledBuiltinTools.value = settingsRes.disabled_builtin_tools ?? []
    // DSN_47 T23: normalize the stored permission_mode to a canonical DSN_26
    // tier. The legacy "default" value (and empty string) alias to
    // "restricted"; any other unknown value also falls back to "restricted"
    // (safe default) — same normalization as the former Panel implementation.
    const storedMode = settingsRes.permission_mode
    permissionTier.value =
      storedMode === 'open' ? 'open'
      : storedMode === 'supervised' ? 'supervised'
      : 'restricted'
    snapshotModelTab()
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    loading.value = false
  }
}

function toggleTool(name: string) {
  if (isDefaultTool(name)) return
  const idx = allowedTools.value.indexOf(name)
  if (idx >= 0) {
    allowedTools.value.splice(idx, 1)
  } else {
    allowedTools.value.push(name)
  }
}

// --- DSN_47 T23: three-tier permission selector (migrated verbatim from
// AgentSettingsPanel, DSN_26 §3.1; i18n keys reused) ---

// Tier metadata for the three-way selector. Icons and colors match the
// existing visual language of the tools tab.
const tierOptions = computed(() => [
  {
    value: 'restricted' as PermissionTier,
    icon: Lock,
    label: t('permission.tierRestrictedName'),
    desc: t('permission.tierRestrictedDesc'),
  },
  {
    value: 'open' as PermissionTier,
    icon: Unlock,
    label: t('permission.tierOpenName'),
    desc: t('permission.tierOpenDesc'),
  },
  {
    value: 'supervised' as PermissionTier,
    icon: Eye,
    label: t('permission.tierSupervisedName'),
    desc: t('permission.tierSupervisedDesc'),
  },
])

// selectTier is invoked when the user clicks a tier radio. Switching TO "open"
// requires a second confirmation (DSN_26 R5: open-tier misuse risk). Switching
// away from "open" (or to restricted/supervised) applies immediately.
function selectTier(tier: PermissionTier) {
  if (tier === 'open' && permissionTier.value !== 'open') {
    // Queue the switch behind the confirmation modal.
    showOpenConfirm.value = true
    return
  }
  permissionTier.value = tier
}

// confirmOpenTier is called when the user acknowledges the risk in the modal.
function confirmOpenTier() {
  permissionTier.value = 'open'
  showOpenConfirm.value = false
}

// cancelOpenTier dismisses the modal without changing the tier.
function cancelOpenTier() {
  showOpenConfirm.value = false
}

async function handleSave() {
  if (!agentId.value) return
  saving.value = true
  error.value = ''
  success.value = ''
  try {
    const updated = await updateAgentSettings(agentId.value, {
      personality: { persona: persona.value, temperament: temperament.value },
      allowed_tools: allowedTools.value,
      max_turns: maxTurns.value,
      provider: provider.value,
      model: model.value,
      // partner is only meaningful for langchain; clear it for other providers.
      // With a profile selected, send the partner derived from that profile.
      partner: provider.value === 'langchain'
        ? (providerProfile.value ? profileDerivedPartner.value : partner.value)
        : '',
      // DSN_47 §9.2: empty string clears the profile (legacy partner
      // fallback); non-langchain providers always clear it.
      provider_profile: provider.value === 'langchain' ? providerProfile.value : '',
      tool_mode: toolMode.value,
      disabled_builtin_tools: disabledBuiltinTools.value,
      // DSN_47 T23: always send the canonical tier. Even if the stored value
      // was the legacy "default", we persist "restricted" so the config
      // migrates (semantics carried over from the Panel handleSave).
      permission_mode: permissionTier.value,
    })
    settings.value = updated
    // The team overview groups agents by provider_profile from the store.
    // Refresh it so a saved service binding is visible immediately.
    await corpStore.fetchAgents()
    success.value = '保存成功'
    setTimeout(() => (success.value = ''), 2000)
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    saving.value = false
  }
}

async function loadApprovalRules() {
  if (!agentId.value) return
  loadingRules.value = true
  try {
    const res = await listApprovalRules()
    // Filter to only show rules for the current agent
    approvalRules.value = (res.rules ?? []).filter((r) => r.agent_id === agentId.value)
  } catch {
    // silent
  } finally {
    loadingRules.value = false
  }
}

function deptName(deptId: string): string {
  const dept = corpStore.departments.find((d) => d.id === deptId)
  return dept?.name ?? '未分配'
}

function levelLabel(level: string): string {
  const map: Record<string, string> = { CEO: 'CEO', VP: 'VP', Manager: '经理', IC: '个人贡献者' }
  return map[level] ?? level
}

function reportsToName(agentReportsTo?: string): string {
  if (!agentReportsTo) return '无'
  return corpStore.agentName(agentReportsTo)
}

// ---------------------------------------------------------------------------
// Create agent
// ---------------------------------------------------------------------------
const roleTemplates = ref<RoleTemplate[]>([])
const creating = ref(false)
const newAgent = ref({
  name: '',
  templateName: '',  // selected template name
  role: '',
  level: 'IC' as string,
  deptId: '',
  persona: '',
  temperament: 'balanced' as Temperament,
  provider: 'langchain',
  model: '',
  // Selected provider config id (the agent inherits provider/model/partner
  // from the chosen config instance — see DSN_25 / provider-binding refactor).
  providerConfigId: '' as string,
  // partner is inherited from the selected provider config (langchain only).
  partner: '' as string,
  toolMode: 'restricted' as ToolMode,
  disabledBuiltinTools: [] as string[],
})

// Claude CLI built-in tools for restricted mode
const builtinTools: { name: string; label: string; desc: string }[] = [
  { name: 'Read', label: 'Read', desc: '读取文件内容' },
  { name: 'Write', label: 'Write', desc: '创建/写入文件' },
  { name: 'Edit', label: 'Edit', desc: '编辑已有文件' },
  { name: 'Bash', label: 'Bash', desc: '执行 Shell 命令' },
]

// Settings: builtin tool helpers for existing agent
function isBuiltinEnabled(name: string): boolean {
  return !disabledBuiltinTools.value.includes(name)
}

function toggleBuiltinTool(name: string) {
  const idx = disabledBuiltinTools.value.indexOf(name)
  if (idx >= 0) {
    disabledBuiltinTools.value.splice(idx, 1)
  } else {
    disabledBuiltinTools.value.push(name)
  }
}

function isNewBuiltinEnabled(name: string): boolean {
  return !newAgent.value.disabledBuiltinTools.includes(name)
}

function toggleNewBuiltinTool(name: string) {
  const idx = newAgent.value.disabledBuiltinTools.indexOf(name)
  if (idx >= 0) {
    newAgent.value.disabledBuiltinTools.splice(idx, 1)
  } else {
    newAgent.value.disabledBuiltinTools.push(name)
  }
}

// Category display names and order
const categoryLabels: Record<string, string> = {
  executive: '高管',
  engineering: '工程',
  product: '产品与设计',
  operations: '运营',
}
const categoryOrder = ['executive', 'engineering', 'product', 'operations']

// Group templates by category
const groupedTemplates = computed(() => {
  const groups: { key: string; label: string; items: RoleTemplate[] }[] = []
  for (const cat of categoryOrder) {
    const items = roleTemplates.value.filter((t) => t.category === cat)
    if (items.length > 0) {
      groups.push({ key: cat, label: categoryLabels[cat] ?? cat, items })
    }
  }
  // Catch any uncategorized
  const known = new Set(categoryOrder)
  const rest = roleTemplates.value.filter((t) => !known.has(t.category))
  if (rest.length > 0) {
    groups.push({ key: 'other', label: '其他', items: rest })
  }
  return groups
})

// Whether the level field should be locked (template selected)
const levelLocked = computed(() => !!newAgent.value.templateName)

function isTemplateDisabled(tmpl: RoleTemplate): boolean {
  return tmpl.max_count > 0 && tmpl.current_count >= tmpl.max_count
}

function openCreateModalFresh() {
  newAgent.value = { name: '', templateName: '', role: '', level: 'IC', deptId: '', persona: '', temperament: 'balanced', provider: 'langchain', model: '', providerConfigId: '', partner: '', toolMode: 'restricted', disabledBuiltinTools: [] }
  openCreateModal()
}

function applyTemplate(tmplName: string) {
  if (!tmplName) {
    clearTemplate()
    return
  }
  const tmpl = roleTemplates.value.find((t) => t.name === tmplName)
  if (!tmpl || isTemplateDisabled(tmpl)) return
  newAgent.value.templateName = tmplName
  newAgent.value.role = tmpl.display_name
  newAgent.value.level = tmpl.level
  // Provider/partner derive from the selected provider config; the model is
  // prefilled from the role template (DSN_47 §9.2: provider configs carry
  // credentials only). Pre-select a matching configured config if one exists;
  // otherwise leave the selector empty so the user explicitly picks an
  // instance.
  const match = configuredProviderConfigs.value.find((c) => c.type === tmpl.default_provider)
  if (match) {
    newAgent.value.providerConfigId = match.id
    newAgent.value.provider = match.type
    newAgent.value.model = tmpl.default_model
    newAgent.value.partner = match.type === 'langchain' ? (match.partner ?? '') : ''
  } else {
    newAgent.value.providerConfigId = ''
    newAgent.value.provider = tmpl.default_provider
    newAgent.value.model = tmpl.default_model
    newAgent.value.partner = ''
  }
  try {
    const p = JSON.parse(tmpl.personality)
    newAgent.value.persona = p.persona ?? ''
  } catch {
    newAgent.value.persona = ''
  }
}

function clearTemplate() {
  newAgent.value.templateName = ''
  newAgent.value.role = ''
  newAgent.value.level = 'IC'
  newAgent.value.persona = ''
  newAgent.value.temperament = 'balanced'
}

// ── Create-dialog service selection (Phase 1 UX) ──────────────────
// Services available to a new member: enabled langchain configs (keyed or
// keyless with a base_url). Single service → preselected + collapsed.
const createServices = computed(() =>
  providerConfigs.value.filter((c) => c.type === 'langchain' && c.enabled && (c.has_api_key || c.base_url)),
)
const createServiceCollapsed = ref(true)

// Recommendation: template default_model partner prefix → pinned model
// equality → level heuristic (executive tiers bias to stronger models).
const recommendedCreateService = computed(() => {
  const services = createServices.value
  if (services.length <= 1) return undefined
  const tmplModel = newAgent.value.model
    || roleTemplates.value.find((t) => t.name === newAgent.value.templateName)?.default_model
    || ''
  const prefix = tmplModel.startsWith('claude-') ? 'anthropic'
    : tmplModel.startsWith('gpt-') || tmplModel.startsWith('o') ? 'openai'
    : tmplModel.startsWith('gemini-') ? 'gemini' : ''
  let candidates = prefix ? services.filter((c) => c.partner === prefix) : []
  if (candidates.length > 1) {
    const exact = candidates.filter((c) => c.model && c.model === tmplModel)
    if (exact.length) candidates = exact
  }
  if (!candidates.length && tmplModel) return undefined
  if (!candidates.length) candidates = services
  const isExec = newAgent.value.level === 'CEO' || newAgent.value.level === 'VP'
  const strong = (m?: string) => /opus|pro|max/i.test(m ?? '')
  const light = (m?: string) => /flash|mini|haiku/i.test(m ?? '')
  if (isExec) {
    const s = candidates.find((c) => strong(c.model))
    if (s) return { service: s, reason: '匹配高管层级的强模型配置' }
  } else {
    const s = candidates.find((c) => light(c.model))
    if (s) return { service: s, reason: '匹配执行层级的轻量模型配置' }
  }
  return { service: candidates[0], reason: tmplModel ? '匹配角色模板的默认模型' : '' }
})

// Prefill the service selection whenever the dialog opens or the template
// changes: recommended first, otherwise the single/corp-default service.
watch([() => newAgent.value.templateName, () => showCreateModal.value], () => {
  if (!showCreateModal.value) return
  const rec = recommendedCreateService.value
  if (rec?.service) {
    newAgent.value.providerConfigId = rec.service.id
    newAgent.value.partner = rec.service.partner ?? ''
    return
  }
  if (createServices.value.length === 1) {
    const only = createServices.value[0]!
    newAgent.value.providerConfigId = only.id
    newAgent.value.partner = only.partner ?? ''
  }
}, { immediate: true })

const selectedCreateService = computed(() =>
  createServices.value.find((c) => c.id === newAgent.value.providerConfigId),
)

async function handleCreate() {
  if (!newAgent.value.name.trim() || !newAgent.value.role.trim()) return
  creating.value = true
  error.value = ''
  try {
    const created = await createAgent({
      name: newAgent.value.name.trim(),
      role: newAgent.value.role.trim(),
      level: newAgent.value.level,
      dept_id: newAgent.value.deptId,
      provider: newAgent.value.provider || 'langchain',
      model: newAgent.value.model
        || roleTemplates.value.find((t) => t.name === newAgent.value.templateName)?.default_model
        || '',
      partner: newAgent.value.provider === 'langchain' && newAgent.value.partner
        ? newAgent.value.partner
        : undefined,
      // DSN_47 §9.2: send the selected provider config's NAME as the
      // credential profile (boot resolves it by exact name).
      provider_profile: newAgent.value.provider === 'langchain' && newAgent.value.providerConfigId
        ? providerConfigs.value.find((c) => c.id === newAgent.value.providerConfigId)?.name
        : undefined,
      persona: newAgent.value.persona,
      temperament: newAgent.value.temperament,
      tool_mode: newAgent.value.toolMode,
      disabled_builtin_tools: newAgent.value.disabledBuiltinTools,
    })
    closeCreate()
    await corpStore.fetchAgents()
    // Refresh templates to update current_count
    try {
      const res = await listRoleTemplates()
      roleTemplates.value = res.templates ?? []
    } catch { /* optional */ }
    router.push(`/agents/${created.id}`)
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    creating.value = false
  }
}

// ---------------------------------------------------------------------------
// Delete agent
// ---------------------------------------------------------------------------
const showDeleteConfirm = ref(false)
const deleting = ref(false)

async function handleDelete() {
  if (!agentId.value) return
  deleting.value = true
  error.value = ''
  try {
    await deleteAgent(agentId.value)
    showDeleteConfirm.value = false
    await corpStore.fetchAgents()
    router.push('/agents')
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    deleting.value = false
  }
}

// ---------------------------------------------------------------------------
// Batch delete
// ---------------------------------------------------------------------------
const showBatchDeleteConfirm = ref(false)
const batchDeleting = ref(false)

function confirmBatchDelete() {
  if (selectedForDelete.value.size === 0) return
  showBatchDeleteConfirm.value = true
}

async function handleBatchDelete() {
  const ids = Array.from(selectedForDelete.value)
  if (ids.length === 0) return
  batchDeleting.value = true
  error.value = ''
  try {
    await batchDeleteAgents(ids)
    showBatchDeleteConfirm.value = false
    exitBatchDelete()
    await corpStore.fetchAgents()
    // Refresh templates to update current_count
    try {
      const res = await listRoleTemplates()
      roleTemplates.value = res.templates ?? []
    } catch { /* optional */ }
    // If current agent was deleted, navigate away
    if (agentId.value && ids.includes(agentId.value)) {
      router.push('/agents')
    }
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    batchDeleting.value = false
  }
}

onMounted(async () => {
  try {
    const res = await listRoleTemplates()
    roleTemplates.value = res.templates ?? []
  } catch { /* templates are optional */ }
  // Fetch provider types up front so the create-agent dropdown is populated
  // even before any agent is selected (DSN_25 design A consistency).
  try {
    const providersRes = await listProviders()
    availableTypes.value = providersRes.available_types ?? []
    providerConfigs.value = providersRes.providers ?? []
  } catch { /* providers list is optional */ }
  if (agentId.value) loadSettings()
})

watch(agentId, () => {
  if (agentId.value) loadSettings()
})

watch(activeSettingsTab, (tab) => {
  if (tab === 'permissions') loadApprovalRules()
})

// ── Team model overview (P2): the no-agent-selected empty state becomes
// the corp-wide model map — agents grouped by their bound service, an
// unassigned group, and an invert hint for odd assignments.
const overviewServices = computed(() =>
  providerConfigs.value.filter((c) => c.type === 'langchain' && c.enabled),
)

const overviewGroups = computed(() => {
  const byProfile = new Map<string, typeof corpStore.agents>()
  for (const a of corpStore.agents) {
    // Use the shared readiness rule so the unassigned group matches the
    // yellow avatar dots in the sidebar and the group-chat member panel.
    const key = isServiceBound(a) ? a.provider_profile!.trim() : ''
    if (!byProfile.has(key)) byProfile.set(key, [])
    byProfile.get(key)!.push(a)
  }
  return byProfile
})

const overviewUnassigned = computed(() => overviewGroups.value.get('') ?? [])

// Invert hint (dismissible nudge): executives on light models or ICs alone
// on strong ones. Suggestion only — never blocks.
const overviewHintDismissed = ref(false)
const overviewInvertHint = computed(() => {
  for (const [name, members] of overviewGroups.value) {
    if (!name) continue
    const svc = overviewServices.value.find((c) => c.name === name)
    const strong = /opus|pro|max/i.test(svc?.model ?? '')
    const light = /flash|mini|haiku/i.test(svc?.model ?? '')
    const exec = members.some((m) => m.level === 'CEO' || m.level === 'VP')
    if (light && exec && members.every((m) => m.level === 'CEO' || m.level === 'VP')) {
      return `高管成员都在轻量服务 ${name} 上，建议检查是否需要更强的配置`
    }
    if (strong && !exec && members.length === 1 && members[0]!.level === 'IC') {
      return `IC 成员独占强模型服务 ${name}，建议确认这是有意为之`
    }
  }
  return ''
})

async function loadOverviewData() {
  try {
    const res = await listProviders()
    providerConfigs.value = res.providers ?? []
    availableTypes.value = res.available_types ?? []
  } catch { /* overview degrades to unassigned-only */ }
  await corpStore.fetchAgents()
}
onMounted(loadOverviewData)

// ── Batch rebind (P2): rebind the batch-selected agents to another
// service, or back to the corp default (clear the override). Reuses the
// existing batch-select interaction.
const batchRebindTarget = ref('')
const batchRebinding = ref(false)
async function confirmBatchRebind() {
  if (selectedForDelete.value.size === 0) return
  batchRebinding.value = true
  try {
    const target = overviewServices.value.find((c) => c.id === batchRebindTarget.value)
    for (const id of [...selectedForDelete.value]) {
      await updateAgentSettings(id, {
        provider: 'langchain',
        partner: target?.partner ?? '',
        provider_profile: target?.name ?? '',
      })
    }
    exitBatchDelete()
    batchRebindTarget.value = ''
    await corpStore.fetchAgents()
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    batchRebinding.value = false
  }
}
</script>

<template>
  <!-- Team model overview (was the empty state) -->
  <div v-if="!agentId" class="p-6 max-w-4xl mx-auto w-full overflow-y-auto h-full">
    <div class="flex items-center justify-between mb-4">
      <div>
        <h2 class="text-lg font-semibold flex items-center gap-2">
          <Bot class="w-5 h-5 text-info" />
          团队模型总览
        </h2>
        <p class="text-xs text-base-content/40 mt-0.5">
          {{ overviewServices.length }} 个模型服务 · {{ corpStore.agents.length }} 位成员
        </p>
      </div>
      <button class="btn btn-primary btn-sm gap-2" @click="openCreateModalFresh">
        <Plus class="w-4 h-4" />
        新增成员
      </button>
    </div>

    <div
      v-if="overviewInvertHint && !overviewHintDismissed"
      class="mb-4 p-2.5 rounded-lg bg-warning/10 border border-warning/30 flex items-start gap-2"
    >
      <p class="text-xs text-warning flex-1">💡 {{ overviewInvertHint }}</p>
      <button class="btn btn-ghost btn-xs" @click="overviewHintDismissed = true">知道了</button>
    </div>

    <div v-if="overviewServices.length === 0" class="bg-base-200 rounded-xl p-8 text-center">
      <p class="text-sm text-base-content/40">还没有模型服务</p>
      <p class="text-xs text-base-content/30 mt-1">创建服务 → 分配成员 → 开始协作</p>
      <router-link to="/settings/providers" class="btn btn-primary btn-sm mt-4">去创建第一个服务</router-link>
    </div>

    <div v-else class="flex flex-col gap-4">
      <div v-for="svc in overviewServices" :key="svc.id" class="bg-base-200 rounded-xl p-4">
        <div class="flex items-center gap-2 flex-wrap">
          <span class="w-2 h-2 rounded-full" :class="svc.partner === 'anthropic' ? 'bg-orange-400' : svc.partner === 'openai' ? 'bg-green-500' : svc.partner === 'gemini' ? 'bg-blue-400' : 'bg-purple-400'"></span>
          <span class="text-sm font-semibold">{{ svc.name }}</span>
          <span class="badge badge-xs badge-outline">{{ svc.partner }}</span>
          <span v-if="svc.is_default" class="badge badge-xs badge-primary badge-outline">全司默认</span>
          <span class="text-xs text-base-content/40 font-mono">{{ svc.model || '未固定模型' }}</span>
          <span class="text-xs text-base-content/40">· {{ svc.base_url ? '自定义端点' : '官方端点' }}</span>
        </div>
        <div class="mt-3 flex flex-wrap gap-2">
          <button
            v-for="a in overviewGroups.get(svc.name) ?? []"
            :key="a.id"
            class="btn btn-ghost btn-sm gap-1.5 normal-case font-normal"
            @click="router.push(`/agents/${a.id}?tab=model`)"
          >
            {{ a.name }}
            <span v-if="a.model && a.model !== svc.model" class="badge badge-xs badge-accent font-mono">⚡{{ a.model }}</span>
          </button>
          <span v-if="(overviewGroups.get(svc.name) ?? []).length === 0" class="text-xs text-base-content/25 py-1.5">
            暂无成员
          </span>
        </div>
      </div>

      <div v-if="overviewUnassigned.length > 0" class="rounded-xl p-4 border border-dashed border-warning/40">
        <div class="flex items-center gap-2">
          <span class="text-sm font-semibold text-warning">未分配服务（{{ overviewUnassigned.length }}）</span>
        </div>
        <div class="mt-3 flex flex-wrap gap-2">
          <button
            v-for="a in overviewUnassigned"
            :key="a.id"
            class="btn btn-ghost btn-sm normal-case font-normal"
            @click="router.push(`/agents/${a.id}?tab=model`)"
          >
            {{ a.name }}
          </button>
        </div>
        <p class="text-xs text-warning/70 mt-2">这些成员按 partner 默认模型运行，建议逐一分配服务。</p>
      </div>
    </div>
  </div>

  <!-- Loading -->
  <div v-else-if="loading" class="flex items-center justify-center h-full">
    <span class="loading loading-spinner loading-lg text-primary"></span>
  </div>

  <!-- Agent detail -->
  <div v-else-if="agent" class="flex flex-col h-full">
    <!-- Header bar -->
    <div class="flex items-center gap-4 px-6 py-4 border-b border-base-300 bg-base-100 shrink-0">
      <div class="avatar placeholder">
        <div class="w-12 rounded-xl flex items-center justify-center" :class="agentColor(agent.id)">
          <component :is="roleIcon(agent.role)" class="w-6 h-6" />
        </div>
      </div>
      <div class="flex-1">
        <div class="font-bold text-lg">{{ agent.name }}</div>
        <div class="text-sm text-base-content/50 flex items-center gap-2">
          <span>{{ agent.role }}</span>
          <span class="text-base-content/20">·</span>
          <span>{{ deptName(agent.dept_id) }}</span>
          <span class="text-base-content/20">·</span>
          <span>{{ levelLabel(agent.level) }}</span>
        </div>
      </div>
      <StatusBadge :status="agent.status" :service-bound="isServiceBound(agent)" />
      <button class="btn btn-ghost btn-sm" @click="openCreateModalFresh" title="新增成员">
        <Plus class="w-4 h-4" />
      </button>
      <button class="btn btn-ghost btn-sm text-error" @click="showDeleteConfirm = true" title="删除成员">
        <Trash2 class="w-4 h-4" />
      </button>
    </div>

    <!-- Settings: sidebar + content -->
    <div class="flex flex-1 overflow-hidden">
      <!-- Settings sidebar nav -->
      <nav class="w-44 shrink-0 border-r border-base-300 bg-base-100 overflow-y-auto py-3 px-2 space-y-0.5">
        <button
          v-for="tab in ([
            { key: 'profile', label: '简介', icon: User },
            { key: 'personality', label: '性格特征', icon: Brain },
            { key: 'tools', label: '工具权限', icon: Wrench },
            { key: 'skills', label: '技能', icon: Puzzle },
            { key: 'model', label: '模型设置', icon: Bot },
            { key: 'permissions', label: '权限审批', icon: ShieldAlert },
          ] as const)"
          :key="tab.key"
          class="w-full flex items-center gap-2 px-3 py-2 rounded-lg text-sm transition-colors"
          :class="activeSettingsTab === tab.key
            ? 'bg-primary/10 text-primary font-semibold'
            : 'text-base-content/60 hover:bg-base-200 hover:text-base-content'"
          @click="activeSettingsTab = tab.key"
        >
          <component :is="tab.icon" class="w-4 h-4 shrink-0" />
          {{ tab.label }}
        </button>
      </nav>

      <!-- Settings content area -->
      <div class="flex-1 overflow-y-auto">
        <div class="max-w-2xl px-6 py-6 space-y-6">
          <!-- Profile summary -->
          <template v-if="activeSettingsTab === 'profile'">
            <div class="flex items-center gap-2 mb-4">
              <User class="w-5 h-5 text-primary" />
              <h3 class="font-semibold">简介</h3>
            </div>
            <div class="grid grid-cols-2 gap-4 text-sm">
              <div>
                <span class="text-base-content/40 text-xs">汇报对象</span>
                <div class="font-medium mt-0.5">{{ reportsToName(agent.reports_to) }}</div>
              </div>
              <div>
                <span class="text-base-content/40 text-xs">模型</span>
                <div class="font-medium font-mono text-xs mt-0.5">{{ provider || 'langchain' }} / {{ model || 'default' }}</div>
              </div>
              <div>
                <span class="text-base-content/40 text-xs">最大回合数</span>
                <div class="font-medium mt-0.5">{{ maxTurns }}</div>
              </div>
              <div>
                <span class="text-base-content/40 text-xs">创建时间</span>
                <div class="font-medium mt-0.5">{{ new Date(agent.created_at).toLocaleDateString() }}</div>
              </div>
            </div>

            <!-- DSN_47 T20: basic info editing (role / level / dept) -->
            <div class="mt-6 pt-6 border-t border-base-300">
              <h4 class="font-semibold text-sm mb-3">{{ t('agents.basicEditTitle') }}</h4>
              <div class="grid grid-cols-3 gap-3">
                <div>
                  <label class="text-xs text-base-content/40 mb-1 block">{{ t('agents.basicRoleLabel') }}</label>
                  <input v-model="basicRole" type="text" class="input input-bordered input-sm w-full" />
                </div>
                <div>
                  <label class="text-xs text-base-content/40 mb-1 block">{{ t('agents.basicLevelLabel') }}</label>
                  <select v-model="basicLevel" class="select select-bordered select-sm w-full">
                    <option v-for="lv in (['CEO', 'VP', 'Manager', 'IC'] as const)" :key="lv" :value="lv">
                      {{ levelLabel(lv) }}
                    </option>
                  </select>
                </div>
                <div>
                  <label class="text-xs text-base-content/40 mb-1 block">{{ t('agents.basicDeptLabel') }}</label>
                  <select v-model="basicDeptId" class="select select-bordered select-sm w-full">
                    <option value="">{{ t('agents.basicDeptNone') }}</option>
                    <option v-for="d in corpStore.departments" :key="d.id" :value="d.id">{{ d.name }}</option>
                  </select>
                </div>
              </div>
              <button
                class="btn btn-primary btn-sm mt-4 gap-2"
                :disabled="savingBasic || !basicRole.trim()"
                @click="handleSaveBasic"
              >
                <Save class="w-4 h-4" />
                {{ t('agents.basicSave') }}
              </button>
            </div>
          </template>

          <!-- Personality -->
          <template v-if="activeSettingsTab === 'personality'">
            <div class="flex items-center gap-2 mb-4">
              <Brain class="w-5 h-5 text-primary" />
              <h3 class="font-semibold">性格特征</h3>
            </div>
            <div class="space-y-4">
              <div>
                <label class="text-xs text-base-content/40 mb-1 block">角色人设</label>
                <textarea
                  v-model="persona"
                  class="textarea textarea-bordered w-full text-sm leading-relaxed"
                  rows="4"
                  placeholder="例如：严谨细致的代码审查者，注重数据驱动决策，沟通简洁高效"
                ></textarea>
              </div>
              <div>
                <label class="text-xs text-base-content/40 mb-1.5 block">
                  <span class="inline-flex items-center gap-1">
                    <Thermometer class="w-3 h-3" />
                    性格气质
                  </span>
                </label>
                <div class="flex gap-2">
                  <label
                    v-for="opt in temperamentOptions"
                    :key="opt.value"
                    class="flex-1 flex items-center gap-2 px-3 py-2 rounded-lg cursor-pointer border transition-colors"
                    :class="temperament === opt.value
                      ? 'border-primary bg-primary/10'
                      : 'border-base-300 hover:bg-base-300'"
                  >
                    <input
                      v-model="temperament"
                      type="radio"
                      name="temperament"
                      :value="opt.value"
                      class="radio radio-primary radio-sm"
                    />
                    <div>
                      <div class="text-sm font-medium">{{ opt.label }}</div>
                      <div class="text-[11px] text-base-content/40">{{ opt.desc }}</div>
                    </div>
                  </label>
                </div>
              </div>
            </div>
          </template>

          <!-- Tool permissions -->
          <template v-if="activeSettingsTab === 'tools'">
            <div class="flex items-center gap-2 mb-4">
              <Wrench class="w-5 h-5 text-accent" />
              <h3 class="font-semibold">工具权限</h3>
            </div>

            <!-- Permission tier selector (DSN_26 three-tier, migrated from
                 AgentSettingsPanel in DSN_47 T23) -->
            <div class="mb-4">
              <label class="text-xs text-base-content/40 mb-2 block">{{ t('permission.sectionTitle') }}</label>
              <p class="text-[10px] text-base-content/40 mb-2">{{ t('permission.sectionDesc') }}</p>
              <div class="flex gap-2">
                <label
                  v-for="opt in tierOptions"
                  :key="opt.value"
                  class="flex-1 flex items-center gap-2 px-3 py-2 rounded-lg cursor-pointer border transition-colors"
                  :class="permissionTier === opt.value
                    ? 'border-error bg-error/10'
                    : 'border-base-300 hover:bg-base-300'"
                  @click.prevent="selectTier(opt.value)"
                >
                  <input
                    type="radio"
                    name="permissionTier"
                    :value="opt.value"
                    :checked="permissionTier === opt.value"
                    class="radio radio-error radio-sm"
                    @click.prevent="selectTier(opt.value)"
                  />
                  <div>
                    <div class="text-xs font-medium flex items-center gap-1">
                      <component :is="opt.icon" class="w-3.5 h-3.5" />
                      {{ opt.label }}
                    </div>
                    <div class="text-[10px] text-base-content/40">{{ opt.desc }}</div>
                  </div>
                </label>
              </div>
            </div>

            <!-- Tool mode selector -->
            <div class="mb-4">
              <label class="text-xs text-base-content/40 mb-2 block">权限模式</label>
              <div class="flex gap-2">
                <label
                  class="flex-1 flex items-center gap-2 px-3 py-2 rounded-lg cursor-pointer border transition-colors"
                  :class="toolMode === 'restricted'
                    ? 'border-accent bg-accent/10'
                    : 'border-base-300 hover:bg-base-300'"
                >
                  <input v-model="toolMode" type="radio" name="settings-toolmode" value="restricted" class="radio radio-accent radio-sm" />
                  <ShieldCheck class="w-4 h-4 text-accent" />
                  <div>
                    <div class="text-xs font-medium">受限模式</div>
                    <div class="text-[10px] text-base-content/40">仅允许选定的内置工具</div>
                  </div>
                </label>
                <label
                  class="flex-1 flex items-center gap-2 px-3 py-2 rounded-lg cursor-pointer border transition-colors"
                  :class="toolMode === 'open'
                    ? 'border-warning bg-warning/10'
                    : 'border-base-300 hover:bg-base-300'"
                >
                  <input v-model="toolMode" type="radio" name="settings-toolmode" value="open" class="radio radio-warning radio-sm" />
                  <ShieldOff class="w-4 h-4 text-warning" />
                  <div>
                    <div class="text-xs font-medium">开放模式</div>
                    <div class="text-[10px] text-base-content/40">不限制任何工具</div>
                  </div>
                </label>
              </div>
            </div>

            <!-- Builtin tool toggles (restricted mode only) -->
            <div v-if="toolMode === 'restricted'" class="mb-4">
              <label class="text-xs text-base-content/40 mb-2 block">内置工具</label>
              <div class="grid grid-cols-2 gap-1">
                <div
                  v-for="tool in builtinTools"
                  :key="tool.name"
                  class="flex items-center gap-2 px-3 py-2 rounded-lg cursor-pointer transition-colors"
                  :class="isBuiltinEnabled(tool.name) ? 'bg-accent/10' : 'hover:bg-base-300'"
                  @click="toggleBuiltinTool(tool.name)"
                >
                  <input
                    type="checkbox"
                    class="checkbox checkbox-accent checkbox-sm"
                    :checked="isBuiltinEnabled(tool.name)"
                    @click.stop
                    @change="toggleBuiltinTool(tool.name)"
                  />
                  <div>
                    <div class="text-xs font-medium">{{ tool.label }}</div>
                    <div class="text-[10px] text-base-content/40">{{ tool.desc }}</div>
                  </div>
                </div>
              </div>
            </div>

            <!-- MCP tool permissions -->
            <div>
              <div class="flex items-center gap-2 mb-2">
                <label class="text-xs text-base-content/40">内置 MCP 工具</label>
                <div class="text-xs text-base-content/40 flex items-center gap-1">
                  <Lock class="w-3 h-3" />
                  带锁图标为默认权限，不可取消
                </div>
              </div>
              <div v-if="availableTools.length > 0" class="grid grid-cols-1 sm:grid-cols-2 gap-1">
                <div
                  v-for="tool in availableTools"
                  :key="tool.name"
                  class="flex items-center gap-2 px-3 py-2 rounded-lg transition-colors"
                  :class="[
                    allowedTools.includes(tool.name) ? 'bg-accent/10' : 'hover:bg-base-300',
                    isDefaultTool(tool.name) ? 'cursor-default' : 'cursor-pointer',
                  ]"
                  @click="toggleTool(tool.name)"
                >
                  <input
                    type="checkbox"
                    class="checkbox checkbox-accent checkbox-sm"
                    :checked="allowedTools.includes(tool.name)"
                    :disabled="isDefaultTool(tool.name)"
                    @click.stop
                    @change="toggleTool(tool.name)"
                  />
                  <div class="flex-1 min-w-0">
                    <div class="text-xs font-medium truncate flex items-center gap-1">
                      {{ tool.name.replace('corpit_', '') }}
                      <Lock v-if="isDefaultTool(tool.name)" class="w-3 h-3 text-base-content/25 shrink-0" />
                    </div>
                    <div class="text-[10px] text-base-content/40 truncate">{{ tool.description }}</div>
                  </div>
                </div>
              </div>
              <div v-else class="text-xs text-base-content/30 py-2">暂无可用工具</div>
            </div>

            <!-- External MCP services (read-only; edit in the assembly center, DSN_40) -->
            <AgentMcpReadonly :agent-id="agent.id" :provider="agent.provider" />
          </template>

          <!-- Skills (read-only; editing converged into the skills center, DSN_39) -->
          <template v-if="activeSettingsTab === 'skills'">
            <AgentSkillsReadonly :agent-id="agent.id" />
          </template>

          <!-- Model settings -->
          <template v-if="activeSettingsTab === 'model'">
            <div class="flex items-center gap-2 mb-4">
              <Bot class="w-5 h-5 text-info" />
              <h3 class="font-semibold">模型设置</h3>
            </div>

            <!-- 模型服务：一个用户概念（启用的 langchain 配置 = 服务） -->
            <div class="flex flex-col gap-4 max-w-xl">
              <div>
                <label class="text-xs text-base-content/40 mb-1 block">模型服务</label>
                <select v-model="modelService" class="select select-bordered select-sm w-full text-sm">
                  <option value="">未分配（回退引擎默认）</option>
                  <option
                    v-if="providerProfileMissing"
                    :value="providerProfile"
                    class="text-error"
                  >
                    {{ providerProfile }}（已失效）
                  </option>
                  <option v-for="c in selectableProfiles" :key="c.id" :value="c.name">
                    {{ c.name }} · {{ c.partner }}{{ c.model ? ` · 默认 ${c.model}` : '' }}{{ c.is_default ? ' · 全司默认' : '' }}{{ !c.has_api_key && c.base_url ? ' · 本地/代理' : '' }}
                  </option>
                </select>
                <p v-if="modelService && selectedService" class="text-[11px] text-base-content/40 mt-1">
                  端点：{{ selectedService.base_url || '官方默认' }}
                  <button
                    class="btn btn-ghost btn-xs ml-1 gap-1"
                    :disabled="modelTabPinging"
                    @click="pingSelectedService"
                  >
                    <span v-if="modelTabPinging" class="loading loading-spinner loading-xs"></span>
                    测试连接
                  </button>
                  <span v-if="modelTabPingResult" :class="modelTabPingResult.ok ? 'text-success' : 'text-error'" class="ml-1">
                    {{ modelTabPingResult.ok ? '✓ 连接正常' : `✗ ${modelTabPingResult.error ?? '连接失败'}` }}
                  </span>
                </p>
                <p v-if="!modelService && selectableProfiles.length > 0" class="text-[11px] text-warning mt-1">
                  未分配服务：该成员将按 partner 默认模型运行，建议选择一个服务。
                </p>
                <p v-if="selectableProfiles.length === 0" class="text-xs text-warning mt-2">
                  尚未配置任何模型服务，请先到
                  <router-link to="/settings/providers" class="link link-hover">模型服务设置</router-link>
                  创建一条（选 partner 后保存即可）。
                </p>
              </div>

              <!-- 模型：跟随服务默认 / 指定 -->
              <div>
                <label class="text-xs text-base-content/40 mb-1 block">模型</label>
                <div class="flex flex-col gap-1.5">
                  <label class="flex items-center gap-2 cursor-pointer text-sm">
                    <input v-model="modelOverride" :value="false" type="radio" name="model-override" class="radio radio-primary radio-xs" />
                    <span>跟随服务默认<span v-if="servicePinnedModel" class="text-base-content/40 font-mono text-xs ml-1">{{ servicePinnedModel }}</span></span>
                  </label>
                  <label class="flex items-center gap-2 cursor-pointer text-sm">
                    <input v-model="modelOverride" :value="true" type="radio" name="model-override" class="radio radio-primary radio-xs" />
                    <span>指定模型</span>
                  </label>
                  <div v-if="modelOverride" class="pl-6">
                    <input
                      v-model="model"
                      type="text"
                      list="model-candidates"
                      class="input input-bordered input-sm w-full text-sm font-mono"
                      :placeholder="servicePinnedModel || PARTNER_MODEL_HINTS[servicePartner] || '自定义模型 ID'"
                    />
                    <datalist id="model-candidates">
                      <option v-for="m in modelCandidates" :key="m" :value="m" />
                    </datalist>
                    <p v-if="retiredAliasWarning" class="text-xs text-warning mt-1 flex items-center gap-2">
                      ⚠ 「{{ model.trim() }}」是已退役的别名，保存后将回退为服务默认模型。
                      <button
                        v-if="servicePinnedModel"
                        class="btn btn-warning btn-xs"
                        @click="model = servicePinnedModel"
                      >使用完整模型名</button>
                    </p>
                    <p v-else-if="partnerMismatchWarning" class="text-xs text-warning mt-1">
                      ⚠ 「{{ model.trim() }}」可能不在 {{ servicePartner || '当前' }} 服务的端点上，建议先测试连接。
                    </p>
                    <p v-else-if="model && !modelCandidates.includes(model.trim())" class="text-[11px] text-base-content/40 mt-1">
                      自定义模型 ID（兼容端点），建议先测试连接。
                    </p>
                  </div>
                </div>
              </div>

              <div class="w-40">
                <label class="text-xs text-base-content/40 mb-1 block">最大回合数</label>
                <input v-model.number="maxTurns" type="number" min="1" max="100" class="input input-bordered input-sm w-full text-sm" />
              </div>

              <!-- 生效预览：运行时真实链（成员指定 > 服务默认 > partner 默认表） -->
              <div class="bg-base-200 rounded-lg p-3">
                <p class="text-xs text-base-content/40 mb-1.5">此成员实际运行在</p>
                <p class="text-sm font-mono">{{ effectiveModel || '—' }}</p>
                <ul class="mt-2 flex flex-col gap-0.5">
                  <li
                    v-for="(layer, i) in effectiveChain"
                    :key="i"
                    class="text-[11px] flex items-center gap-1.5"
                    :class="layer.hit ? 'text-success font-medium' : 'text-base-content/30'"
                  >
                    <span>{{ layer.hit ? '●' : '○' }}</span>
                    <span>{{ layer.label }}：</span>
                    <span class="font-mono">{{ layer.value || '—' }}</span>
                  </li>
                </ul>
              </div>

              <div class="flex items-center gap-2">
                <button
                  class="btn btn-primary btn-sm"
                  :disabled="saving || !modelTabDirty"
                  @click="handleSaveModelTab"
                >
                  <span v-if="saving" class="loading loading-spinner loading-xs"></span>
                  {{ modelTabDirty ? '保存模型设置' : '未更改' }}
                </button>
              </div>
            </div>
          </template>

          <!-- Permission approval rules -->
          <template v-if="activeSettingsTab === 'permissions'">
            <div class="flex items-center justify-between mb-4">
              <div class="flex items-center gap-2">
                <ShieldAlert class="w-5 h-5 text-warning" />
                <h3 class="font-semibold">权限审批历史</h3>
              </div>
              <button class="btn btn-ghost btn-xs" @click="loadApprovalRules" :disabled="loadingRules">
                <span v-if="loadingRules" class="loading loading-spinner loading-xs"></span>
                <span v-else>刷新</span>
              </button>
            </div>
            <!-- DSN_47 T25: approval rules are managed centrally in the
                 permission boundary settings — this tab is read-only. -->
            <p class="text-xs text-base-content/40 mb-3">
              {{ t('agents.approvalNotice') }}
              <router-link to="/settings/permissions" class="link link-hover">{{ t('agents.approvalGoToSettings') }}</router-link>
            </p>

            <div v-if="loadingRules" class="flex justify-center py-8">
              <span class="loading loading-spinner loading-md text-warning"></span>
            </div>

            <div v-else-if="approvalRules.length > 0" class="space-y-2">
              <div
                v-for="rule in approvalRules"
                :key="rule.id"
                class="flex items-center gap-3 px-4 py-3 rounded-xl border transition-colors"
                :class="rule.decision === 'always_allow'
                  ? 'border-success/20 bg-success/5'
                  : 'border-error/20 bg-error/5'"
              >
                <div class="flex-1 min-w-0">
                  <div class="flex items-center gap-2">
                    <span class="font-mono text-sm font-medium">{{ rule.tool_name }}</span>
                    <span
                      class="text-[10px] font-semibold px-2 py-0.5 rounded-full"
                      :class="rule.decision === 'always_allow'
                        ? 'bg-success/15 text-success'
                        : 'bg-error/15 text-error'"
                    >
                      {{ rule.decision === 'always_allow' ? '始终允许' : '始终拒绝' }}
                    </span>
                  </div>
                </div>
              </div>
            </div>

            <div v-else class="text-center py-8">
              <ShieldCheck class="w-8 h-8 text-base-content/15 mx-auto mb-2" />
              <p class="text-xs text-base-content/30">暂无自动审批规则</p>
              <p class="text-[11px] text-base-content/20 mt-1">开启 Supervised 模式后，用户的"始终允许/拒绝"操作会在此处显示</p>
            </div>
          </template>

          <!-- Error -->
          <div v-if="error" class="text-error text-sm">{{ error }}</div>
        </div>
      </div>
    </div>

    <!-- Save bar -->
    <div class="px-6 py-3 border-t border-base-300 bg-base-100 shrink-0">
      <div class="max-w-3xl mx-auto flex items-center justify-between">
        <Transition name="fade">
          <div v-if="success" class="flex items-center gap-1.5 text-success text-sm">
            <Check class="w-4 h-4" />
            <span>{{ success }}</span>
          </div>
          <div v-else />
        </Transition>
        <div class="flex items-center gap-2">
          <button class="btn btn-primary btn-sm gap-2" :disabled="saving || loading" @click="handleSave">
            <Save v-if="!saving" class="w-4 h-4" />
            <span v-if="saving" class="loading loading-spinner loading-xs"></span>
            {{ saving ? '保存中...' : '保存设置' }}
          </button>
        </div>
      </div>
    </div>
  </div>

  <!-- Batch delete floating action bar -->
  <Transition name="fade">
    <div
      v-if="batchDeleteMode && selectedForDelete.size > 0"
      class="fixed bottom-6 left-1/2 -translate-x-1/2 z-50 bg-base-200 border border-error/30 rounded-xl px-6 py-3 shadow-xl flex items-center gap-4"
    >
      <span class="text-sm font-medium">已选择 {{ selectedForDelete.size }} 位成员</span>
      <select v-model="batchRebindTarget" class="select select-bordered select-sm">
        <option value="">改绑到…</option>
        <option v-for="c in overviewServices" :key="c.id" :value="c.id">
          {{ c.name }} · {{ c.partner }}{{ c.model ? ` · ${c.model}` : '' }}
        </option>
      </select>
      <button class="btn btn-primary btn-sm" :disabled="!batchRebindTarget || batchRebinding" @click="confirmBatchRebind">
        <span v-if="batchRebinding" class="loading loading-spinner loading-xs"></span>
        改绑
      </button>
      <button class="btn btn-error btn-sm gap-2" @click="confirmBatchDelete">
        <Trash2 class="w-4 h-4" />
        确认删除
      </button>
      <button class="btn btn-ghost btn-sm" @click="exitBatchDelete">取消</button>
    </div>
  </Transition>

  <!-- open-tier confirmation modal (DSN_26 R5: misuse risk; migrated from
       AgentSettingsPanel in DSN_47 T23) -->
  <Teleport to="body">
    <Transition name="fade">
      <div
        v-if="showOpenConfirm"
        class="fixed inset-0 z-50 flex items-center justify-center bg-black/40 p-4"
        @click.self="cancelOpenTier"
      >
        <div class="bg-base-100 rounded-2xl shadow-xl max-w-sm w-full p-5 border border-error/30">
          <div class="flex items-start gap-3 mb-3">
            <div class="w-9 h-9 rounded-lg bg-error/15 text-error flex items-center justify-center shrink-0">
              <ShieldAlert class="w-5 h-5" />
            </div>
            <div>
              <div class="text-sm font-semibold">{{ t('permission.openConfirmTitle') }}</div>
            </div>
          </div>
          <p class="text-xs text-base-content/60 leading-relaxed mb-4">
            {{ t('permission.openConfirmBody') }}
          </p>
          <div class="flex justify-end gap-2">
            <button class="btn btn-ghost btn-sm" @click="cancelOpenTier">
              {{ t('common.cancel') }}
            </button>
            <button class="btn btn-error btn-sm gap-1" @click="confirmOpenTier">
              <Unlock class="w-3.5 h-3.5" />
              {{ t('permission.openConfirmAck') }}
            </button>
          </div>
        </div>
      </div>
    </Transition>
  </Teleport>

  <!-- Create agent modal — two-column layout -->
  <dialog class="modal" :class="{ 'modal-open': showCreateModal }">
    <div class="modal-box max-w-4xl max-h-[90vh]">
      <div class="flex items-center justify-between mb-4">
        <h3 class="font-bold text-lg">新增成员</h3>
        <button class="btn btn-sm btn-circle btn-ghost" @click="closeCreate">
          <X class="w-4 h-4" />
        </button>
      </div>

      <div class="flex gap-6">
        <!-- Left column: Role template selector -->
        <div class="w-56 shrink-0">
          <label class="text-xs text-base-content/40 mb-2 block">选择角色 <span class="text-error">*</span></label>
          <div v-if="roleTemplates.length > 0" class="space-y-3 max-h-[60vh] overflow-y-auto pr-1">
            <div v-for="group in groupedTemplates" :key="group.key">
              <div class="text-[11px] text-base-content/40 font-semibold mb-1.5">{{ group.label }}</div>
              <div class="flex flex-col gap-1">
                <button
                  v-for="tmpl in group.items"
                  :key="tmpl.name"
                  type="button"
                  class="w-full text-left px-3 py-2 rounded-lg text-xs font-medium border transition-all"
                  :class="[
                    newAgent.templateName === tmpl.name
                      ? 'border-primary bg-primary text-primary-content shadow-sm'
                      : 'border-base-300 bg-base-100 hover:border-primary/40 hover:bg-primary/5',
                    isTemplateDisabled(tmpl) ? 'opacity-30 cursor-not-allowed' : 'cursor-pointer',
                  ]"
                  :disabled="isTemplateDisabled(tmpl)"
                  @click="newAgent.templateName === tmpl.name ? applyTemplate('') : applyTemplate(tmpl.name)"
                >
                  {{ tmpl.display_name }}
                  <span v-if="tmpl.max_count > 0" class="text-[10px] opacity-70 ml-1">{{ tmpl.current_count }}/{{ tmpl.max_count }}</span>
                </button>
              </div>
            </div>
          </div>
          <div v-else class="text-xs text-base-content/30 py-4">无可用角色模板</div>
        </div>

        <!-- Right column: Details -->
        <div class="flex-1 space-y-3 max-h-[60vh] overflow-y-auto pr-1">
          <div>
            <label class="text-xs text-base-content/40 mb-1 block">姓名 <span class="text-error">*</span></label>
            <input v-model="newAgent.name" type="text" class="input input-bordered input-sm w-full" placeholder="例如：Eve Wang" />
          </div>
          <div class="grid grid-cols-2 gap-3">
            <div>
              <label class="text-xs text-base-content/40 mb-1 block">
                级别
                <span v-if="levelLocked" class="text-info text-[10px] ml-1">由模板决定</span>
              </label>
              <select v-model="newAgent.level" class="select select-bordered select-sm w-full" :disabled="levelLocked">
                <option value="CEO">CEO</option>
                <option value="VP">VP</option>
                <option value="Manager">经理</option>
                <option value="IC">个人贡献者</option>
              </select>
            </div>
            <div>
              <label class="text-xs text-base-content/40 mb-1 block">部门</label>
              <select v-model="newAgent.deptId" class="select select-bordered select-sm w-full">
                <option value="">不分配</option>
                <option v-for="d in corpStore.departments" :key="d.id" :value="d.id">{{ d.name }}</option>
              </select>
            </div>
          </div>
          <div>
            <label class="text-xs text-base-content/40 mb-1 block">角色人设</label>
            <textarea v-model="newAgent.persona" class="textarea textarea-bordered w-full text-sm" rows="3" placeholder="描述这个 Agent 的性格、技能和沟通风格..."></textarea>
          </div>
          <div>
            <label class="text-xs text-base-content/40 mb-1.5 block">
              <span class="inline-flex items-center gap-1">
                <Thermometer class="w-3 h-3" />
                性格气质
              </span>
            </label>
            <div class="flex gap-2">
              <label
                v-for="opt in temperamentOptions"
                :key="opt.value"
                class="flex-1 flex items-center gap-2 px-3 py-2 rounded-lg cursor-pointer border transition-colors"
                :class="newAgent.temperament === opt.value
                  ? 'border-primary bg-primary/10'
                  : 'border-base-300 hover:bg-base-300'"
              >
                <input
                  v-model="newAgent.temperament"
                  type="radio"
                  name="create-temperament"
                  :value="opt.value"
                  class="radio radio-primary radio-sm"
                />
                <div>
                  <div class="text-sm font-medium">{{ opt.label }}</div>
                  <div class="text-[11px] text-base-content/40">{{ opt.desc }}</div>
                </div>
              </label>
            </div>
          </div>
          <!-- Tool mode -->
          <div class="card bg-base-200 border border-base-300">
            <div class="card-body p-3 gap-2">
              <div class="flex items-center gap-2">
                <Wrench class="w-4 h-4 text-accent" />
                <span class="font-semibold text-xs">工具权限模式</span>
              </div>
              <div class="flex gap-2">
                <label
                  class="flex-1 flex items-center gap-2 px-3 py-2 rounded-lg cursor-pointer border transition-colors"
                  :class="newAgent.toolMode === 'restricted'
                    ? 'border-accent bg-accent/10'
                    : 'border-base-300 hover:bg-base-300'"
                >
                  <input v-model="newAgent.toolMode" type="radio" name="create-toolmode" value="restricted" class="radio radio-accent radio-sm" />
                  <ShieldCheck class="w-4 h-4 text-accent" />
                  <div>
                    <div class="text-xs font-medium">受限模式</div>
                    <div class="text-[10px] text-base-content/40">仅允许选定的内置工具</div>
                  </div>
                </label>
                <label
                  class="flex-1 flex items-center gap-2 px-3 py-2 rounded-lg cursor-pointer border transition-colors"
                  :class="newAgent.toolMode === 'open'
                    ? 'border-warning bg-warning/10'
                    : 'border-base-300 hover:bg-base-300'"
                >
                  <input v-model="newAgent.toolMode" type="radio" name="create-toolmode" value="open" class="radio radio-warning radio-sm" />
                  <ShieldOff class="w-4 h-4 text-warning" />
                  <div>
                    <div class="text-xs font-medium">开放模式</div>
                    <div class="text-[10px] text-base-content/40">不限制任何工具</div>
                  </div>
                </label>
              </div>
              <!-- Builtin tool toggles (restricted mode only) -->
              <div v-if="newAgent.toolMode === 'restricted'" class="grid grid-cols-2 gap-1 mt-1">
                <div
                  v-for="tool in builtinTools"
                  :key="tool.name"
                  class="flex items-center gap-2 px-2 py-1.5 rounded-lg cursor-pointer transition-colors"
                  :class="isNewBuiltinEnabled(tool.name) ? 'bg-accent/10' : 'hover:bg-base-300'"
                  @click="toggleNewBuiltinTool(tool.name)"
                >
                  <input
                    type="checkbox"
                    class="checkbox checkbox-accent checkbox-xs"
                    :checked="isNewBuiltinEnabled(tool.name)"
                    @click.stop
                    @change="toggleNewBuiltinTool(tool.name)"
                  />
                  <div>
                    <div class="text-xs font-medium">{{ tool.label }}</div>
                    <div class="text-[10px] text-base-content/40">{{ tool.desc }}</div>
                  </div>
                </div>
              </div>
            </div>
          </div>
          <!-- 模型服务：一个用户概念。单服务→折叠摘要；多服务→推荐置顶。
               provider/model/partner 从所选服务继承，模型默认跟随服务。 -->
          <div v-if="createServices.length === 0" class="mb-3 p-2 rounded-lg bg-warning/10 border border-warning/30">
            <p class="text-xs text-warning">
              尚未配置任何模型服务。请先到
              <router-link to="/settings/providers" class="link link-hover" @click="closeCreate">模型服务设置</router-link>
              创建一条（选 partner 后保存即可）。
            </p>
          </div>
          <div v-else-if="createServices.length === 1 && createServiceCollapsed" class="mb-3 p-2.5 rounded-lg bg-base-200 flex items-center justify-between">
            <div class="text-xs">
              <span class="text-base-content/40">模型：</span>
              <span class="font-medium">{{ createServices[0]!.name }}</span>
              <span class="text-base-content/40"> · {{ createServices[0]!.partner }}{{ createServices[0]!.model ? ` · ${createServices[0]!.model}` : '' }} · 跟随服务默认</span>
            </div>
            <button type="button" class="btn btn-ghost btn-xs" @click="createServiceCollapsed = false">更改</button>
          </div>
          <div v-else class="grid grid-cols-2 gap-3">
            <div>
              <label class="text-xs text-base-content/40 mb-1 block">模型服务</label>
              <select
                v-model="newAgent.providerConfigId"
                class="select select-bordered input-sm w-full"
                @change="onProviderConfigChange(newAgent.providerConfigId)"
              >
                <option value="" disabled>选择模型服务…</option>
                <option v-for="c in createServices" :key="c.id" :value="c.id">
                  {{ c.name }} · {{ c.partner }}{{ c.model ? ` · ${c.model}` : '' }}{{ c.is_default ? ' · 全司默认' : '' }}
                </option>
              </select>
              <p v-if="recommendedCreateService?.service && recommendedCreateService.service.id === newAgent.providerConfigId && recommendedCreateService.reason" class="text-[10px] text-success mt-1">
                ★ 推荐：{{ recommendedCreateService.reason }}
              </p>
              <p v-else-if="selectedCreateService" class="text-[10px] text-base-content/40 mt-1">
                partner: {{ selectedCreateService.partner }}（来自所选服务）
              </p>
            </div>
            <div>
              <label class="text-xs text-base-content/40 mb-1 block">模型（可选）</label>
              <!-- 留空 = 跟随服务默认；模板 default_model 仅作预填建议。 -->
              <input
                v-model="newAgent.model"
                type="text"
                list="create-model-candidates"
                class="input input-bordered input-sm w-full font-mono"
                :placeholder="selectedCreateService?.model || '跟随服务默认'"
              />
              <datalist id="create-model-candidates">
                <option v-for="m in PARTNER_MODEL_CANDIDATES[selectedCreateService?.partner ?? ''] ?? []" :key="m" :value="m" />
              </datalist>
            </div>
          </div>
        </div>
      </div>

      <div v-if="error" class="text-error text-sm mt-3">{{ error }}</div>

      <div class="modal-action">
        <button class="btn btn-ghost btn-sm" @click="closeCreate">取消</button>
        <button
          class="btn btn-primary btn-sm gap-2"
          :disabled="creating || !newAgent.name.trim() || !newAgent.role.trim() || configuredProviderConfigs.length === 0 || !newAgent.providerConfigId"
          @click="handleCreate"
        >
          <span v-if="creating" class="loading loading-spinner loading-xs"></span>
          {{ creating ? '创建中...' : '创建成员' }}
        </button>
      </div>
    </div>
    <form method="dialog" class="modal-backdrop" @click="closeCreate">
      <button>close</button>
    </form>
  </dialog>

  <!-- Delete confirmation modal -->
  <dialog class="modal" :class="{ 'modal-open': showDeleteConfirm }">
    <div class="modal-box max-w-sm">
      <h3 class="font-bold text-lg text-error">确认删除</h3>
      <p class="py-4 text-sm">
        确定要删除 <strong>{{ agent?.name }}</strong> 吗？此操作将移除该成员的所有运行时状态，且不可撤销。
      </p>
      <div v-if="error" class="text-error text-sm mb-3">{{ error }}</div>
      <div class="modal-action">
        <button class="btn btn-ghost btn-sm" @click="showDeleteConfirm = false">取消</button>
        <button class="btn btn-error btn-sm gap-2" :disabled="deleting" @click="handleDelete">
          <span v-if="deleting" class="loading loading-spinner loading-xs"></span>
          {{ deleting ? '删除中...' : '确认删除' }}
        </button>
      </div>
    </div>
    <form method="dialog" class="modal-backdrop" @click="showDeleteConfirm = false">
      <button>close</button>
    </form>
  </dialog>

  <!-- Batch delete confirmation modal -->
  <dialog class="modal" :class="{ 'modal-open': showBatchDeleteConfirm }">
    <div class="modal-box max-w-sm">
      <h3 class="font-bold text-lg text-error">批量删除确认</h3>
      <p class="py-4 text-sm">
        确定要删除选中的 <strong>{{ selectedForDelete.size }}</strong> 位成员吗？此操作不可撤销。
      </p>
      <div v-if="error" class="text-error text-sm mb-3">{{ error }}</div>
      <div class="modal-action">
        <button class="btn btn-ghost btn-sm" @click="showBatchDeleteConfirm = false">取消</button>
        <button class="btn btn-error btn-sm gap-2" :disabled="batchDeleting" @click="handleBatchDelete">
          <span v-if="batchDeleting" class="loading loading-spinner loading-xs"></span>
          {{ batchDeleting ? '删除中...' : '确认删除' }}
        </button>
      </div>
    </div>
    <form method="dialog" class="modal-backdrop" @click="showBatchDeleteConfirm = false">
      <button>close</button>
    </form>
  </dialog>
</template>

<style scoped>
.fade-enter-active,
.fade-leave-active {
  transition: opacity 0.3s ease;
}
.fade-enter-from,
.fade-leave-to {
  opacity: 0;
}
</style>
