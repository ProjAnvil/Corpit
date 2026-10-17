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
import { Trash2 } from 'lucide-vue-next'
import { deleteSkill, listAgentSkills, listAgents, listSkillLibrary } from '@/api/client'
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

// --- skill deletion (DSN_47: user request via the skills page) ---
const deleteTarget = ref<SkillLibraryItem | null>(null)
const deleting = ref(false)
const deleteError = ref('')

function requestDelete(skill: SkillLibraryItem) {
  deleteError.value = ''
  deleteTarget.value = skill
}

function cancelDelete() {
  if (deleting.value) return
  deleteTarget.value = null
  deleteError.value = ''
}

async function confirmDelete() {
  const skill = deleteTarget.value
  if (!skill || deleting.value) return
  deleting.value = true
  deleteError.value = ''
  try {
    await deleteSkill(skill.id)
    deleteTarget.value = null
    // Refresh both lists: the deletion cascades grants, so the installed
    // panel of the selected agent may change too.
    await Promise.all([loadLibrary(), selectedId.value ? loadInstalled(selectedId.value) : null])
  } catch (e) {
    deleteError.value = t('skills.assembly.deleteFailed', { reason: (e as Error).message })
  } finally {
    deleting.value = false
  }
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
        @delete="requestDelete"
        @drag-start="draggingName = $event"
        @drag-end="draggingName = null"
        @retry="loadLibrary"
        @scan-request="emit('scan-request')"
      />
    </div>

    <!-- skill deletion confirmation (DSN_47): Teleport modal, repo pattern -->
    <Teleport to="body">
      <Transition name="fade">
        <div
          v-if="deleteTarget"
          class="fixed inset-0 z-50 flex items-center justify-center bg-black/40 p-4"
          data-testid="skill-delete-modal"
          @click.self="cancelDelete"
        >
          <div class="bg-base-100 rounded-2xl shadow-xl max-w-sm w-full p-5 border border-error/30">
            <div class="flex items-start gap-3 mb-3">
              <div class="w-9 h-9 rounded-lg bg-error/15 text-error flex items-center justify-center shrink-0">
                <Trash2 class="w-5 h-5" />
              </div>
              <div>
                <div class="text-sm font-semibold">
                  {{ t('skills.assembly.deleteConfirmTitle', { name: deleteTarget.name }) }}
                </div>
              </div>
            </div>
            <p class="text-xs text-base-content/60 leading-relaxed mb-4">
              {{ t('skills.assembly.deleteConfirmBody') }}
            </p>
            <p v-if="deleteError" class="text-xs text-error mb-3">{{ deleteError }}</p>
            <div class="flex justify-end gap-2">
              <button class="btn btn-ghost btn-sm" :disabled="deleting" @click="cancelDelete">
                {{ t('common.cancel') }}
              </button>
              <button
                class="btn btn-error btn-sm gap-1"
                :disabled="deleting"
                data-testid="skill-delete-confirm"
                @click="confirmDelete"
              >
                <span v-if="deleting" class="loading loading-spinner loading-xs" />
                <Trash2 v-else class="w-3.5 h-3.5" />
                {{ t('skills.assembly.deleteConfirmAck') }}
              </button>
            </div>
          </div>
        </div>
      </Transition>
    </Teleport>
  </div>
</template>

<style scoped>
.fade-enter-active,
.fade-leave-active {
  transition: opacity 0.15s ease;
}

.fade-enter-from,
.fade-leave-to {
  opacity: 0;
}
</style>
