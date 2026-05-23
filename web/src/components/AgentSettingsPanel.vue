<script setup lang="ts">
import { ref, onMounted, watch } from 'vue'
import { useCorpStore } from '@/stores/corp'
import { getAgentSettings, updateAgentSettings, listExternalSkills, listTools } from '@/api/client'
import type { AgentSettings, Temperament, ToolMode, PermissionMode, ExternalSkill, ToolInfo } from '@/types'
import { X, Save, Check, Bot, Wrench, Brain, Thermometer, FolderSearch, ShieldCheck, ShieldOff, Eye, EyeOff } from 'lucide-vue-next'
import { agentColor, roleIcon } from '@/utils/agentColor'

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
const temperament = ref<Temperament>('balanced')
const toolMode = ref<ToolMode>('restricted')
const disabledBuiltinTools = ref<string[]>([])
const permissionMode = ref<PermissionMode>('default')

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
    const [settingsRes, skillsRes, toolsRes] = await Promise.all([
      getAgentSettings(props.agentId),
      listExternalSkills(),
      listTools(),
    ])
    settings.value = settingsRes
    availableExternalSkills.value = skillsRes.skills ?? []
    availableTools.value = toolsRes.tools ?? []
    // Populate form
    persona.value = settingsRes.personality?.persona ?? ''
    allowedTools.value = settingsRes.allowed_tools ?? []
    maxTurns.value = settingsRes.max_turns || 10
    provider.value = settingsRes.provider ?? ''
    model.value = settingsRes.model ?? ''
    temperament.value = settingsRes.personality?.temperament || 'balanced'
    selectedExternalSkills.value = settingsRes.external_skills ?? []
    toolMode.value = settingsRes.tool_mode || 'restricted'
    disabledBuiltinTools.value = settingsRes.disabled_builtin_tools ?? []
    permissionMode.value = settingsRes.permission_mode || 'default'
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
      external_skills: selectedExternalSkills.value,
      tool_mode: toolMode.value,
      disabled_builtin_tools: disabledBuiltinTools.value,
      permission_mode: permissionMode.value,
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

      <!-- Permission Mode section -->
      <div>
        <div class="flex items-center gap-1.5 mb-2">
          <Eye class="w-3.5 h-3.5 text-error" />
          <span class="text-xs font-semibold uppercase tracking-wider text-base-content/50">权限模式</span>
        </div>
        <div class="flex flex-col gap-1">
          <label
            class="flex items-center gap-2 px-2 py-1.5 rounded-lg cursor-pointer transition-colors"
            :class="permissionMode === 'default' ? 'bg-error/10' : 'hover:bg-base-300'"
          >
            <input
              v-model="permissionMode"
              type="radio"
              name="permissionMode"
              value="default"
              class="radio radio-error radio-xs"
            />
            <div>
              <div class="text-xs font-medium flex items-center gap-1">
                <EyeOff class="w-3 h-3" />
                自动模式
              </div>
              <div class="text-[10px] text-base-content/40">工具调用自动批准，无需人工确认</div>
            </div>
          </label>
          <label
            class="flex items-center gap-2 px-2 py-1.5 rounded-lg cursor-pointer transition-colors"
            :class="permissionMode === 'supervised' ? 'bg-error/10' : 'hover:bg-base-300'"
          >
            <input
              v-model="permissionMode"
              type="radio"
              name="permissionMode"
              value="supervised"
              class="radio radio-error radio-xs"
            />
            <div>
              <div class="text-xs font-medium flex items-center gap-1">
                <Eye class="w-3 h-3" />
                监督模式
              </div>
              <div class="text-[10px] text-base-content/40">Agent 执行工具前需要人工审批确认</div>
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
          <div>
            <label class="text-[11px] text-base-content/40 mb-0.5 block">Provider</label>
            <input
              v-model="provider"
              type="text"
              class="input input-bordered input-sm w-full text-xs"
              placeholder="claude"
            />
          </div>
          <div>
            <label class="text-[11px] text-base-content/40 mb-0.5 block">Model</label>
            <input
              v-model="model"
              type="text"
              class="input input-bordered input-sm w-full text-xs"
              placeholder="claude-sonnet-4-20250514"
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
