<script setup lang="ts">
import { ref, computed, onMounted, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useCorpStore } from '@/stores/corp'
import { getAgentSettings, updateAgentSettings, listExternalSkills, listTools, listProviders } from '@/api/client'
import type { AgentSettings, Temperament, ToolMode, PermissionTier, PermissionMode, ExternalSkill, ToolInfo, ProviderConfig } from '@/types'
import { X, Save, Check, Bot, Wrench, Brain, Thermometer, FolderSearch, ShieldCheck, ShieldOff, ShieldAlert, Eye, EyeOff, Lock, Unlock } from 'lucide-vue-next'
import { agentColor, roleIcon } from '@/utils/agentColor'

const { t } = useI18n()

const props = defineProps<{
  agentId: string
}>()

const emit = defineEmits<{
  close: []
}>()

const corpStore = useCorpStore()
const agent = ref(corpStore.getAgent(props.agentId))
const settings = ref<AgentSettings | null>(null)
const loading = ref(true)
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
const temperament = ref<Temperament>('balanced')
const toolMode = ref<ToolMode>('restricted')
const disabledBuiltinTools = ref<string[]>([])
// permissionTier holds the canonical DSN_26 tier. The backend may return the
// legacy "default" alias; we normalize it to "restricted" on load so the radio
// group always reflects a real tier. New agents default to "restricted".
const permissionTier = ref<PermissionTier>('restricted')
// pendingOpenTier tracks whether the user is trying to switch to "open" and
// must first pass the risk-confirmation modal (DSN_26 R5).
const showOpenConfirm = ref(false)

// Provider dropdown state (populated from listProviders).
const availableTypes = ref<string[]>([])
const providerConfigs = ref<ProviderConfig[]>([])

// langchainPartners lists the partner values of already-configured langchain
// provider configs (deduped). These are the only meaningful partner options —
// selecting one without a config would leave the agent with no API key.
const langchainPartners = computed(() => {
  const set = providerConfigs.value
    .filter((p) => p.type === 'langchain' && p.partner)
    .map((p) => p.partner as string)
  return [...new Set(set)]
})

// isProviderConfigured reports whether the given type has at least one enabled
// config with an api key, used to flag unconfigured providers in the dropdown.
function isProviderConfigured(t: string): boolean {
  return providerConfigs.value.some((p) => p.type === t && p.has_api_key)
}

// isPartnerConfigured reports whether a langchain partner has a configured key.
function isPartnerConfigured(p: string): boolean {
  return providerConfigs.value.some((c) => c.type === 'langchain' && c.partner === p && c.has_api_key)
}

// configuredProviderConfigs lists only provider configs with an api key — the
// only valid choices when binding an agent to a provider instance (DSN_25
// provider-binding refactor).
const configuredProviderConfigs = computed(() =>
  providerConfigs.value.filter((c) => c.has_api_key),
)

// selectedProviderConfigId tracks which config instance matches the current
// provider+partner combo (for editing existing agents it is resolved after
// loadSettings; selecting a new config updates provider/model/partner).
const selectedProviderConfigId = ref('')

// providerConfigLabel renders "name (Type · partner)" for a config instance.
function providerConfigLabel(c: ProviderConfig): string {
  const typeLabel = providerLabel(c.type)
  return c.type === 'langchain' && c.partner
    ? `${c.name} (${typeLabel} · ${c.partner})`
    : `${c.name} (${typeLabel})`
}

// onProviderConfigChange inherits provider/model/partner from the selected
// config instance into the editable fields. model becomes read-only.
function onProviderConfigChange(configId: string) {
  const cfg = providerConfigs.value.find((c) => c.id === configId)
  if (!cfg) {
    provider.value = ''
    model.value = ''
    partner.value = ''
    return
  }
  provider.value = cfg.type
  model.value = cfg.model ?? ''
  partner.value = cfg.type === 'langchain' ? (cfg.partner ?? '') : ''
}

// providerLabel renders a human-readable name for each engine type. langchain
// is the new second engine alongside the existing providers.
function providerLabel(t: string): string {
  const labels: Record<string, string> = {
    openai: 'OpenAI',
    'claude-api': 'Claude API',
    claude: 'Claude (Local)',
    gemini: 'Google Gemini',
    ollama: 'Ollama',
    langchain: 'LangChain',
  }
  return labels[t] ?? t
}

// modelPlaceholder hints at valid model names based on the selected partner
// (langchain) or provider type. Per DSN_25 design C: model stays a free text
// field because model catalogs drift quickly; the placeholder just guides.
const modelPlaceholder = computed(() => {
  if (provider.value === 'langchain') {
    switch (partner.value) {
      case 'anthropic': return 'claude-sonnet-4-5'
      case 'openai':    return 'gpt-4.1'
      case 'ollama':    return 'llama3'
      default:          return '先选择 partner'
    }
  }
  switch (provider.value) {
    case 'openai':      return 'gpt-4o'
    case 'claude-api':  return 'claude-sonnet-4-6'
    case 'gemini':      return 'gemini-2.5-flash'
    case 'ollama':      return 'llama3'
    default:            return 'claude-sonnet-4-20250514'
  }
})

// Claude CLI built-in tools available in restricted mode
const builtinTools: { name: string; label: string; desc: string }[] = [
  { name: 'Read', label: 'Read', desc: '读取文件内容' },
  { name: 'Write', label: 'Write', desc: '创建/写入文件' },
  { name: 'Edit', label: 'Edit', desc: '编辑已有文件' },
  { name: 'Bash', label: 'Bash', desc: '执行 Shell 命令' },
]

// External skills
const availableExternalSkills = ref<ExternalSkill[]>([])
const selectedExternalSkills = ref<string[]>([])

// Available tools
const availableTools = ref<ToolInfo[]>([])

const temperamentOptions: { value: Temperament; label: string; desc: string }[] = [
  { value: 'steady', label: '沉稳冷静', desc: '严谨理性，输出稳定可预测' },
  { value: 'balanced', label: '张弛有度', desc: '兼顾严谨与灵活' },
  { value: 'lively', label: '俏皮灵动', desc: '活泼有创意，表达更丰富' },
]

async function loadSettings() {
  loading.value = true
  error.value = ''
  try {
    const [settingsRes, skillsRes, toolsRes, providersRes] = await Promise.all([
      getAgentSettings(props.agentId),
      listExternalSkills(),
      listTools(),
      listProviders(),
    ])
    settings.value = settingsRes
    availableExternalSkills.value = skillsRes.skills ?? []
    availableTools.value = toolsRes.tools ?? []
    availableTypes.value = providersRes.available_types ?? []
    providerConfigs.value = providersRes.providers ?? []
    // Populate form
    persona.value = settingsRes.personality?.persona ?? ''
    allowedTools.value = settingsRes.allowed_tools ?? []
    maxTurns.value = settingsRes.max_turns || 10
    provider.value = settingsRes.provider ?? ''
    model.value = settingsRes.model ?? ''
    partner.value = settingsRes.partner ?? ''
    temperament.value = settingsRes.personality?.temperament || 'balanced'
    selectedExternalSkills.value = settingsRes.external_skills ?? []
    toolMode.value = settingsRes.tool_mode || 'restricted'
    disabledBuiltinTools.value = settingsRes.disabled_builtin_tools ?? []
    // Normalize the stored permission_mode to a canonical DSN_26 tier. The
    // legacy "default" value (and empty string) alias to "restricted"; any
    // other unknown value also falls back to "restricted" (safe default).
    const storedMode = settingsRes.permission_mode
    permissionTier.value =
      storedMode === 'open' ? 'open'
      : storedMode === 'supervised' ? 'supervised'
      : 'restricted'
    // Resolve the provider config instance that matches this agent's current
    // provider+partner so the selector shows the bound instance. For langchain
    // agents we match on both type and partner; otherwise just on type.
    selectedProviderConfigId.value = ''
    const matchCfg = providerConfigs.value.find((c) =>
      c.type === provider.value &&
      (provider.value !== 'langchain' || c.partner === partner.value),
    )
    if (matchCfg) selectedProviderConfigId.value = matchCfg.id
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    loading.value = false
  }
}

function toggleExternalSkill(name: string) {
  const idx = selectedExternalSkills.value.indexOf(name)
  if (idx >= 0) {
    selectedExternalSkills.value.splice(idx, 1)
  } else {
    selectedExternalSkills.value.push(name)
  }
}

function toggleTool(name: string) {
  const idx = allowedTools.value.indexOf(name)
  if (idx >= 0) {
    allowedTools.value.splice(idx, 1)
  } else {
    allowedTools.value.push(name)
  }
}

function toggleBuiltinTool(name: string) {
  const idx = disabledBuiltinTools.value.indexOf(name)
  if (idx >= 0) {
    disabledBuiltinTools.value.splice(idx, 1)
  } else {
    disabledBuiltinTools.value.push(name)
  }
}

function isBuiltinEnabled(name: string): boolean {
  return !disabledBuiltinTools.value.includes(name)
}

// Tier metadata for the three-way selector (DSN_26 §3.1). Icons and colors
// match the existing visual language of the panel.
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
  saving.value = true
  error.value = ''
  success.value = ''
  try {
    const updated = await updateAgentSettings(props.agentId, {
      personality: {
        persona: persona.value,
        temperament: temperament.value,
      },
      allowed_tools: allowedTools.value,
      max_turns: maxTurns.value,
      provider: provider.value,
      model: model.value,
      // partner is only meaningful for langchain; clear it otherwise so the
      // backend never sees a stale partner on a non-langchain provider.
      partner: provider.value === 'langchain' ? partner.value : '',
      external_skills: selectedExternalSkills.value,
      tool_mode: toolMode.value,
      disabled_builtin_tools: disabledBuiltinTools.value,
      // Always send the canonical tier. Even if the stored value was the
      // legacy "default", we persist "restricted" so the config migrates.
      permission_mode: permissionTier.value,
    })
    settings.value = updated
    success.value = '保存成功'
    setTimeout(() => (success.value = ''), 2000)
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    saving.value = false
  }
}

onMounted(loadSettings)

watch(() => props.agentId, () => {
  agent.value = corpStore.getAgent(props.agentId)
  loadSettings()
})
</script>

<template>
  <aside class="w-72 min-w-72 bg-base-200 border-l border-base-300 flex flex-col h-full">
    <!-- Header -->
    <div class="flex items-center justify-between px-4 py-3 border-b border-base-300">
      <span class="text-xs font-semibold uppercase tracking-wider text-base-content/50">Agent 设置</span>
      <button class="btn btn-ghost btn-xs btn-circle" @click="emit('close')">
        <X class="w-3.5 h-3.5" />
      </button>
    </div>

    <!-- Loading -->
    <div v-if="loading" class="flex items-center justify-center py-10">
      <span class="loading loading-spinner loading-md text-primary"></span>
    </div>

    <!-- Content -->
    <div v-else class="flex-1 overflow-y-auto px-4 py-3 space-y-4">
      <!-- Agent info -->
      <div v-if="agent" class="flex items-center gap-3 p-3 bg-base-300/50 rounded-xl">
        <div class="avatar placeholder">
          <div class="w-10 rounded-full flex items-center justify-center" :class="agentColor(agent.id)">
            <component :is="roleIcon(agent.role)" class="w-5 h-5" />
          </div>
        </div>
        <div>
          <div class="font-semibold text-sm">{{ agent.name }}</div>
          <div class="text-xs text-base-content/40">{{ agent.role }}</div>
        </div>
      </div>

      <!-- Personality section -->
      <div>
        <div class="flex items-center gap-1.5 mb-2">
          <Brain class="w-3.5 h-3.5 text-primary" />
          <span class="text-xs font-semibold uppercase tracking-wider text-base-content/50">性格特征</span>
        </div>
        <div class="space-y-2">
          <div>
            <label class="text-[11px] text-base-content/40 mb-0.5 block">角色人设</label>
            <textarea
              v-model="persona"
              class="textarea textarea-bordered w-full text-xs"
              rows="5"
              placeholder="例如：严谨细致的代码审查者，注重数据驱动决策，沟通简洁高效"
            ></textarea>
          </div>
          <div>
            <label class="text-[11px] text-base-content/40 mb-1 block">
              <span class="inline-flex items-center gap-1">
                <Thermometer class="w-3 h-3" />
                性格气质
              </span>
            </label>
            <div class="flex flex-col gap-1">
              <label
                v-for="opt in temperamentOptions"
                :key="opt.value"
                class="flex items-center gap-2 px-2 py-1.5 rounded-lg cursor-pointer transition-colors"
                :class="temperament === opt.value ? 'bg-primary/10' : 'hover:bg-base-300'"
              >
                <input
                  v-model="temperament"
                  type="radio"
                  name="temperament"
                  :value="opt.value"
                  class="radio radio-primary radio-xs"
                />
                <div>
                  <div class="text-xs font-medium">{{ opt.label }}</div>
                  <div class="text-[10px] text-base-content/40">{{ opt.desc }}</div>
                </div>
              </label>
            </div>
          </div>
        </div>
      </div>

      <!-- Tool Mode section -->
      <div>
        <div class="flex items-center gap-1.5 mb-2">
          <ShieldCheck class="w-3.5 h-3.5 text-warning" />
          <span class="text-xs font-semibold uppercase tracking-wider text-base-content/50">工具模式</span>
        </div>
        <div class="flex flex-col gap-1 mb-2">
          <label
            class="flex items-center gap-2 px-2 py-1.5 rounded-lg cursor-pointer transition-colors"
            :class="toolMode === 'restricted' ? 'bg-warning/10' : 'hover:bg-base-300'"
          >
            <input
              v-model="toolMode"
              type="radio"
              name="toolMode"
              value="restricted"
              class="radio radio-warning radio-xs"
            />
            <div>
              <div class="text-xs font-medium flex items-center gap-1">
                <ShieldCheck class="w-3 h-3" />
                限制模式
              </div>
              <div class="text-[10px] text-base-content/40">仅开放勾选的内置工具 + 协作工具</div>
            </div>
          </label>
          <label
            class="flex items-center gap-2 px-2 py-1.5 rounded-lg cursor-pointer transition-colors"
            :class="toolMode === 'open' ? 'bg-warning/10' : 'hover:bg-base-300'"
          >
            <input
              v-model="toolMode"
              type="radio"
              name="toolMode"
              value="open"
              class="radio radio-warning radio-xs"
            />
            <div>
              <div class="text-xs font-medium flex items-center gap-1">
                <ShieldOff class="w-3 h-3" />
                开放模式
              </div>
              <div class="text-[10px] text-base-content/40">不限制工具，Provider 所有能力全部可用</div>
            </div>
          </label>
        </div>

        <!-- Built-in tools checkboxes (restricted mode only) -->
        <div v-if="toolMode === 'restricted'" class="mt-2">
          <div class="text-[10px] text-base-content/40 mb-1.5">Claude CLI 内置工具</div>
          <div class="flex flex-col gap-0.5">
            <div
              v-for="bt in builtinTools"
              :key="bt.name"
              class="flex items-center gap-2 px-2 py-1.5 rounded-lg cursor-pointer transition-colors"
              :class="isBuiltinEnabled(bt.name) ? 'bg-warning/10' : 'hover:bg-base-300'"
              @click="toggleBuiltinTool(bt.name)"
            >
              <input
                type="checkbox"
                class="checkbox checkbox-warning checkbox-xs"
                :checked="isBuiltinEnabled(bt.name)"
                @click.stop
                @change="toggleBuiltinTool(bt.name)"
              />
              <div class="flex-1 min-w-0">
                <div class="text-xs font-medium truncate">{{ bt.label }}</div>
                <div class="text-[10px] text-base-content/40 truncate">{{ bt.desc }}</div>
              </div>
            </div>
          </div>
        </div>
      </div>

      <!-- Permission Tier section (DSN_26 three-tier selector) -->
      <div>
        <div class="flex items-center gap-1.5 mb-2">
          <ShieldAlert class="w-3.5 h-3.5 text-error" />
          <span class="text-xs font-semibold uppercase tracking-wider text-base-content/50">{{ t('permission.sectionTitle') }}</span>
        </div>
        <p class="text-[10px] text-base-content/40 mb-2">{{ t('permission.sectionDesc') }}</p>
        <div class="flex flex-col gap-1">
          <label
            v-for="opt in tierOptions"
            :key="opt.value"
            class="flex items-center gap-2 px-2 py-1.5 rounded-lg cursor-pointer transition-colors"
            :class="permissionTier === opt.value ? 'bg-error/10' : 'hover:bg-base-300'"
            @click.prevent="selectTier(opt.value)"
          >
            <input
              type="radio"
              name="permissionTier"
              :value="opt.value"
              :checked="permissionTier === opt.value"
              class="radio radio-error radio-xs"
              @click.prevent="selectTier(opt.value)"
            />
            <div>
              <div class="text-xs font-medium flex items-center gap-1">
                <component :is="opt.icon" class="w-3 h-3" />
                {{ opt.label }}
              </div>
              <div class="text-[10px] text-base-content/40">{{ opt.desc }}</div>
            </div>
          </label>
        </div>
      </div>

      <!-- Tools section -->
      <div>
        <div class="flex items-center gap-1.5 mb-2">
          <Wrench class="w-3.5 h-3.5 text-accent" />
          <span class="text-xs font-semibold uppercase tracking-wider text-base-content/50">协作工具</span>
        </div>
        <div v-if="availableTools.length > 0" class="flex flex-col gap-0.5 max-h-[200px] overflow-y-auto">
          <div
            v-for="tool in availableTools"
            :key="tool.name"
            class="flex items-center gap-2 px-2 py-1.5 rounded-lg cursor-pointer transition-colors"
            :class="allowedTools.includes(tool.name) ? 'bg-accent/10' : 'hover:bg-base-300'"
            @click="toggleTool(tool.name)"
          >
            <input
              type="checkbox"
              class="checkbox checkbox-accent checkbox-xs"
              :checked="allowedTools.includes(tool.name)"
              @click.stop
              @change="toggleTool(tool.name)"
            />
            <div class="flex-1 min-w-0">
              <div class="text-xs font-medium truncate">{{ tool.name.replace('corpit_', '') }}</div>
              <div class="text-[10px] text-base-content/40 truncate">{{ tool.description }}</div>
            </div>
          </div>
        </div>
        <div v-else class="text-xs text-base-content/30 py-2">暂无可用工具</div>
      </div>

      <!-- External Skills section -->
      <div v-if="availableExternalSkills.length > 0">
        <div class="flex items-center gap-1.5 mb-2">
          <FolderSearch class="w-3.5 h-3.5 text-secondary" />
          <span class="text-xs font-semibold uppercase tracking-wider text-base-content/50">外部技能</span>
        </div>
        <div class="text-[10px] text-base-content/40 mb-1.5">
          勾选要加载的 Claude Code 技能（需先在设置中扫描）
        </div>
        <div class="flex flex-col gap-0.5 max-h-[180px] overflow-y-auto">
          <div
            v-for="sk in availableExternalSkills"
            :key="sk.name"
            class="flex items-center gap-2 px-2 py-1.5 rounded-lg cursor-pointer transition-colors"
            :class="selectedExternalSkills.includes(sk.name) ? 'bg-primary/10' : 'hover:bg-base-300'"
            @click="toggleExternalSkill(sk.name)"
          >
            <input
              type="checkbox"
              class="checkbox checkbox-primary checkbox-xs"
              :checked="selectedExternalSkills.includes(sk.name)"
              @click.stop
              @change="toggleExternalSkill(sk.name)"
            />
            <div class="flex-1 min-w-0">
              <div class="text-xs font-medium truncate">{{ sk.name }}</div>
              <div class="text-[10px] text-base-content/40 truncate">{{ sk.description || '无描述' }}</div>
            </div>
          </div>
        </div>
      </div>

      <!-- Model section -->
      <div>
        <div class="flex items-center gap-1.5 mb-2">
          <Bot class="w-3.5 h-3.5 text-info" />
          <span class="text-xs font-semibold uppercase tracking-wider text-base-content/50">模型</span>
        </div>
        <div class="space-y-2">
          <!-- Provider config selector: bind to a pre-configured instance.
               provider/model/partner are inherited from the chosen config;
               model is read-only (DSN_25 provider-binding refactor). -->
          <div v-if="configuredProviderConfigs.length === 0" class="p-2 rounded-lg bg-warning/10 border border-warning/30">
            <p class="text-[10px] text-warning">
              尚未配置任何可用的 Provider（带 API key）。请先到
              <router-link to="/settings/providers" class="link link-hover">Provider 设置页</router-link>
              配置一个 provider。
            </p>
          </div>
          <div>
            <label class="text-[11px] text-base-content/40 mb-0.5 block">Provider 配置</label>
            <select
              v-model="selectedProviderConfigId"
              class="select select-bordered select-sm w-full text-xs"
              :disabled="configuredProviderConfigs.length === 0"
              @change="onProviderConfigChange(selectedProviderConfigId)"
            >
              <option value="" disabled>选择已配置的 provider…</option>
              <option
                v-for="c in configuredProviderConfigs"
                :key="c.id"
                :value="c.id"
              >
                {{ providerConfigLabel(c) }}
              </option>
            </select>
            <p v-if="provider === 'langchain' && partner" class="text-[10px] text-base-content/40 mt-1">
              partner: {{ partner }}（来自 provider 配置）
            </p>
          </div>

          <div>
            <label class="text-[11px] text-base-content/40 mb-0.5 block">Model</label>
            <input
              :value="model"
              type="text"
              class="input input-bordered input-sm w-full text-xs opacity-70"
              placeholder="选择 provider 配置后自动填入"
              readonly
            />
          </div>
          <div>
            <label class="text-[11px] text-base-content/40 mb-0.5 block">最大回合数</label>
            <input
              v-model.number="maxTurns"
              type="number"
              min="1"
              max="100"
              class="input input-bordered input-sm w-full text-xs"
            />
          </div>
        </div>
      </div>

      <!-- Error -->
      <div v-if="error" class="text-error text-xs">{{ error }}</div>
    </div>

    <!-- Save button -->
    <div class="px-4 py-3 border-t border-base-300 space-y-2">
      <Transition name="fade">
        <div v-if="success" class="flex items-center gap-1.5 justify-center text-success text-xs">
          <Check class="w-3.5 h-3.5" />
          <span>{{ success }}</span>
        </div>
      </Transition>
      <button class="btn btn-primary btn-sm w-full" :disabled="saving || loading" @click="handleSave">
        <Save v-if="!saving" class="w-3.5 h-3.5" />
        <span v-if="saving" class="loading loading-spinner loading-xs"></span>
        {{ saving ? '保存中...' : '保存设置' }}
      </button>
    </div>

    <!-- open-tier confirmation modal (DSN_26 R5: misuse risk) -->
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
  </aside>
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
