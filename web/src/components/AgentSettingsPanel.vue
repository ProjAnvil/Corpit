<script setup lang="ts">
import { ref, computed, onMounted, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useCorpStore } from '@/stores/corp'
import AgentSkillsReadonly from '@/components/skills/AgentSkillsReadonly.vue'
import { getAgentSettings } from '@/api/client'
import type { AgentSettings, Temperament, ToolMode, PermissionTier } from '@/types'
import { X, Bot, Brain, ShieldCheck, ShieldOff, ShieldAlert, ExternalLink } from 'lucide-vue-next'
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
const error = ref('')

// DSN_47 T24 (AC-2): all editing converged into the team-page member detail
// (/agents/:id?tab=...). This panel is a read-only card now — data is loaded
// for display only, and every former editor block links to the member detail.

const persona = computed(() => settings.value?.personality?.persona ?? '')
const temperament = computed<Temperament>(() => settings.value?.personality?.temperament ?? 'balanced')
const toolMode = computed<ToolMode>(() => settings.value?.tool_mode ?? 'restricted')
const disabledBuiltinTools = computed<string[]>(() => settings.value?.disabled_builtin_tools ?? [])
// Normalize the stored permission_mode to a canonical DSN_26 tier for the
// read-only badge (legacy "default"/empty/unknown → "restricted").
const permissionTier = computed<PermissionTier>(() => {
  const stored = settings.value?.permission_mode
  return stored === 'open' ? 'open' : stored === 'supervised' ? 'supervised' : 'restricted'
})
const provider = computed(() => settings.value?.provider ?? '')
const partner = computed(() => settings.value?.partner ?? '')
const model = computed(() => settings.value?.model ?? '')
const providerProfile = computed(() => settings.value?.provider_profile ?? '')
const maxTurns = computed(() => settings.value?.max_turns ?? 10)

// Claude CLI built-in tools available in restricted mode (read-only summary).
const builtinTools: { name: string; label: string }[] = [
  { name: 'Read', label: 'Read' },
  { name: 'Write', label: 'Write' },
  { name: 'Edit', label: 'Edit' },
  { name: 'Bash', label: 'Bash' },
]

const enabledBuiltinTools = computed(() =>
  builtinTools
    .filter((bt) => !disabledBuiltinTools.value.includes(bt.name))
    .map((bt) => bt.label),
)

const temperamentLabels: Record<Temperament, string> = {
  steady: '沉稳冷静',
  balanced: '张弛有度',
  lively: '俏皮灵动',
}

const tierLabel = computed(() => {
  if (permissionTier.value === 'open') return t('permission.tierOpenName')
  if (permissionTier.value === 'supervised') return t('permission.tierSupervisedName')
  return t('permission.tierRestrictedName')
})

// detailLink builds the member-detail deep link for a former editor block
// (DSN_47 T22 ?tab= deep-link support).
function detailLink(tab: string): string {
  return `/agents/${props.agentId}?tab=${tab}`
}

async function loadSettings() {
  loading.value = true
  error.value = ''
  try {
    settings.value = await getAgentSettings(props.agentId)
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    loading.value = false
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

    <!-- Content (read-only card, DSN_47 T24 / AC-2: edit in member detail) -->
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

      <!-- Personality section (read-only) -->
      <div>
        <div class="flex items-center justify-between mb-2">
          <div class="flex items-center gap-1.5">
            <Brain class="w-3.5 h-3.5 text-primary" />
            <span class="text-xs font-semibold uppercase tracking-wider text-base-content/50">性格特征</span>
          </div>
          <router-link :to="detailLink('personality')" class="link link-hover text-[10px] inline-flex items-center gap-0.5 shrink-0">
            {{ t('agents.goToMemberDetail') }}
            <ExternalLink class="w-3 h-3" />
          </router-link>
        </div>
        <div class="space-y-2">
          <div>
            <label class="text-[11px] text-base-content/40 mb-0.5 block">角色人设</label>
            <p class="text-xs leading-relaxed whitespace-pre-wrap bg-base-300/40 rounded-lg p-2">{{ persona || '—' }}</p>
          </div>
          <div>
            <label class="text-[11px] text-base-content/40 mb-0.5 block">性格气质</label>
            <p class="text-xs">{{ temperamentLabels[temperament] }}</p>
          </div>
        </div>
      </div>

      <!-- Tool Mode section (read-only badge) -->
      <div>
        <div class="flex items-center justify-between mb-2">
          <div class="flex items-center gap-1.5">
            <component :is="toolMode === 'restricted' ? ShieldCheck : ShieldOff" class="w-3.5 h-3.5 text-warning" />
            <span class="text-xs font-semibold uppercase tracking-wider text-base-content/50">工具模式</span>
          </div>
          <router-link :to="detailLink('tools')" class="link link-hover text-[10px] inline-flex items-center gap-0.5 shrink-0">
            {{ t('agents.goToMemberDetail') }}
            <ExternalLink class="w-3 h-3" />
          </router-link>
        </div>
        <div class="flex items-center gap-2">
          <span class="badge badge-sm" :class="toolMode === 'restricted' ? 'badge-warning badge-outline' : 'badge-success badge-outline'">
            {{ toolMode === 'restricted' ? '限制模式' : '开放模式' }}
          </span>
          <span class="text-[10px] text-base-content/40">
            {{ toolMode === 'restricted' ? '仅开放勾选的内置工具 + 协作工具' : '不限制工具，Provider 所有能力全部可用' }}
          </span>
        </div>
        <div v-if="toolMode === 'restricted'" class="text-[10px] text-base-content/40 mt-1">
          启用内置工具：{{ enabledBuiltinTools.length > 0 ? enabledBuiltinTools.join(' / ') : '无' }}
        </div>
      </div>

      <!-- Permission Tier section (read-only badge, DSN_26) -->
      <div>
        <div class="flex items-center justify-between mb-2">
          <div class="flex items-center gap-1.5">
            <ShieldAlert class="w-3.5 h-3.5 text-error" />
            <span class="text-xs font-semibold uppercase tracking-wider text-base-content/50">{{ t('permission.sectionTitle') }}</span>
          </div>
          <router-link :to="detailLink('tools')" class="link link-hover text-[10px] inline-flex items-center gap-0.5 shrink-0">
            {{ t('agents.goToMemberDetail') }}
            <ExternalLink class="w-3 h-3" />
          </router-link>
        </div>
        <span class="badge badge-sm badge-error badge-outline">{{ tierLabel }}</span>
      </div>

      <!-- Skills (read-only; editing converged into the skills center, DSN_39) -->
      <AgentSkillsReadonly :agent-id="agentId" />

      <!-- Model section (read-only) -->
      <div>
        <div class="flex items-center justify-between mb-2">
          <div class="flex items-center gap-1.5">
            <Bot class="w-3.5 h-3.5 text-info" />
            <span class="text-xs font-semibold uppercase tracking-wider text-base-content/50">模型</span>
          </div>
          <router-link :to="detailLink('model')" class="link link-hover text-[10px] inline-flex items-center gap-0.5 shrink-0">
            {{ t('agents.goToMemberDetail') }}
            <ExternalLink class="w-3 h-3" />
          </router-link>
        </div>
        <div class="space-y-1.5">
          <div class="flex justify-between gap-2">
            <span class="text-[11px] text-base-content/40 shrink-0">Provider</span>
            <span class="text-xs font-medium text-right">{{ provider || 'langchain' }}</span>
          </div>
          <div class="flex justify-between gap-2">
            <span class="text-[11px] text-base-content/40 shrink-0">Profile</span>
            <span class="text-xs font-medium text-right truncate">{{ providerProfile || '—' }}</span>
          </div>
          <div class="flex justify-between gap-2">
            <span class="text-[11px] text-base-content/40 shrink-0">Partner</span>
            <span class="text-xs font-medium text-right">{{ partner || '—' }}</span>
          </div>
          <div class="flex justify-between gap-2">
            <span class="text-[11px] text-base-content/40 shrink-0">Model</span>
            <span class="text-xs font-mono text-right truncate">{{ model || '—' }}</span>
          </div>
          <div class="flex justify-between gap-2">
            <span class="text-[11px] text-base-content/40 shrink-0">最大回合数</span>
            <span class="text-xs font-medium text-right">{{ maxTurns }}</span>
          </div>
        </div>
      </div>

      <!-- Error -->
      <div v-if="error" class="text-error text-xs">{{ error }}</div>
    </div>
  </aside>
</template>
