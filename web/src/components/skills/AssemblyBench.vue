<script setup lang="ts">
/**
 * Assembly bench (DSN_39 appendix §3): three columns — agent roster / installed
 * skills (drop target) / skill library. Owns all data loading, the
 * `?agent=:id` deep link, and the drag state shared between the library and
 * the drop target. Attach/detach go through useSkillAssembly (optimistic).
 */
import { computed, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { listAgentSkills, listAgents, listSkillLibrary } from '@/api/client'
import type { Agent, AgentSkillAttachment, SkillLibraryItem } from '@/types'
import { useSkillAssembly } from '@/composables/useSkillAssembly'
import AgentPickList from './AgentPickList.vue'
import InstalledSkillPanel from './InstalledSkillPanel.vue'
import SkillLibraryPanel from './SkillLibraryPanel.vue'

const props = defineProps<{ preselectAgentId?: string }>()
const emit = defineEmits<{ 'scan-request': [] }>()

const { t } = useI18n()
const route = useRoute()
const router = useRouter()

// --- agents ---
const agents = ref<Agent[]>([])
const agentsLoading = ref(false)
const agentsError = ref('')

// --- library ---
const library = ref<SkillLibraryItem[]>([])
const libraryLoading = ref(false)
const libraryError = ref('')

// --- installed (for the selected agent) ---
const installed = ref<AgentSkillAttachment[]>([])
const installedLoading = ref(false)
const installedError = ref('')

const selectedId = ref<string | null>(null)
const selectedAgent = computed(() => agents.value.find((a) => a.id === selectedId.value) ?? null)
const agentNameById = computed(() => {
  const map: Record<string, string> = {}
  for (const a of agents.value) map[a.id] = a.name
  return map
})

// --- drag state (shared: library is the source, installed panel the target) ---
const draggingName = ref<string | null>(null)

const installedNames = computed(() => installed.value.map((s) => s.name))
const libraryByName = computed(() => {
  const map: Record<string, SkillLibraryItem> = {}
  for (const s of library.value) map[s.name] = s
  return map
})

const toast = useSkillAssembly(
  computed(() => (selectedAgent.value ? { id: selectedAgent.value.id, name: selectedAgent.value.name } : null)),
  installed,
  (key, params) => t(key, params ?? {}),
)
const pendingNames = toast.pendingNames
const attach = toast.attach
const detach = toast.detach

// --- loading ---
async function loadAgents() {
  agentsLoading.value = true
  agentsError.value = ''
  try {
    let cursor: string | undefined
    const all: Agent[] = []
    do {
      const page = await listAgents(cursor, 100)
      all.push(...(page.items ?? []))
      cursor = page.next_cursor || undefined
    } while (cursor)
    agents.value = all
    const first = all[0]
    if (!selectedId.value && first) {
      selectedId.value = first.id
    }
  } catch (e) {
    agentsError.value = t('skills.error.loadAgents')
    agents.value = []
  } finally {
    agentsLoading.value = false
  }
}

async function loadLibrary() {
  libraryLoading.value = true
  libraryError.value = ''
  try {
    const res = await listSkillLibrary()
    library.value = res.skills ?? []
  } catch {
    libraryError.value = t('skills.error.loadLibrary')
    library.value = []
  } finally {
    libraryLoading.value = false
  }
}

async function loadInstalled(agentId: string) {
  installedLoading.value = true
  installedError.value = ''
  try {
    const res = await listAgentSkills(agentId)
    installed.value = res.skills ?? []
  } catch {
    installedError.value = t('skills.error.loadInstalled')
    installed.value = []
  } finally {
    installedLoading.value = false
  }
}

function selectAgent(id: string) {
  if (selectedId.value === id) return
  selectedId.value = id
  void router.replace({ query: { ...route.query, agent: id } })
}

watch(selectedId, (id) => {
  if (id) void loadInstalled(id)
})

function attachByName(name: string) {
  const skill = libraryByName.value[name]
  if (skill) void attach(skill)
}

onMounted(() => {
  void loadAgents()
  void loadLibrary()
  const fromQuery = props.preselectAgentId || (typeof route.query.agent === 'string' ? route.query.agent : null)
  if (fromQuery) selectedId.value = fromQuery
})

defineExpose({ refreshLibrary: loadLibrary })
</script>

<template>
  <div class="grid grid-cols-1 lg:grid-cols-[220px_1fr_360px] gap-4 h-full min-h-0" data-testid="assembly-bench">
    <div class="bg-base-100 rounded-2xl border border-base-300/50 overflow-hidden lg:h-full">
      <AgentPickList
        :agents="agents"
        :selected-id="selectedId"
        :loading="agentsLoading"
        :error="agentsError"
        @select="selectAgent"
        @retry="loadAgents"
        @goto-agents="router.push('/agents')"
      />
    </div>

    <div class="bg-base-100 rounded-2xl border border-base-300/50 overflow-hidden min-h-[320px]">
      <InstalledSkillPanel
        :agent="selectedAgent"
        :skills="installed"
        :pending-names="pendingNames"
        :dragging-name="draggingName"
        :loading="installedLoading"
        :error="installedError"
        :agent-name-by-id="agentNameById"
        @detach="(name) => void detach(name)"
        @drop="attachByName"
        @retry="selectedId && loadInstalled(selectedId)"
      />
    </div>

    <div class="bg-base-100 rounded-2xl border border-base-300/50 overflow-hidden lg:h-full">
      <SkillLibraryPanel
        :skills="library"
        :installed-names="installedNames"
        :pending-names="pendingNames"
        :dragging-name="draggingName"
        :loading="libraryLoading"
        :error="libraryError"
        @attach="attachByName"
        @drag-start="draggingName = $event"
        @drag-end="draggingName = null"
        @retry="loadLibrary"
        @scan-request="emit('scan-request')"
      />
    </div>
  </div>
</template>
