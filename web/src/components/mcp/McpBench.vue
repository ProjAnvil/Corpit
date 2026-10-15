<script setup lang="ts">
/**
 * MCP bench (DSN_40 appendix §3): three columns — agent roster / per-agent
 * assign panel (allow-all switch) / service library with management actions.
 * Shares the `?agent=` deep link with the skills bench.
 */
import { computed, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import {
  createMcpService, deleteMcpService, getAgentSettings, listAgents, listMcpServices,
  testMcpService, updateMcpService,
} from '@/api/client'
import type { Agent, McpService, McpServicePayload } from '@/types'
import { useMcpAssembly } from '@/composables/useMcpAssembly'
import { useToastStore } from '@/stores/toast'
import AgentPickList from '@/components/skills/AgentPickList.vue'
import McpAssignPanel from './McpAssignPanel.vue'
import McpServiceFormModal from './McpServiceFormModal.vue'
import McpServicePanel from './McpServicePanel.vue'
import ConfirmDialog from '@/components/ConfirmDialog.vue'

const props = defineProps<{ preselectAgentId?: string }>()

const { t } = useI18n()
const route = useRoute()
const router = useRouter()
const toast = useToastStore()

// --- agents ---
const agents = ref<Agent[]>([])
const agentsLoading = ref(false)
const agentsError = ref('')

// --- services ---
const services = ref<McpService[]>([])
const servicesLoading = ref(false)
const servicesError = ref('')

// --- selected agent settings ---
const selectedId = ref<string | null>(null)
const selectedAgent = computed(() => agents.value.find((a) => a.id === selectedId.value) ?? null)
const mcpServices = ref<string[]>([]) // whitelist by service NAME
const allowAll = ref(true)
const settingsLoading = ref(false)
const settingsError = ref('')

// Engines that mount external MCP (DSN_45): langchain only, via partners/mcp
// (partners/mcp adapter, DSN_42 W1). Others cannot mount.
// DSN_45: langchain is the only engine that mounts external MCP.
const mcpCapableProvider = (provider?: string) => provider === 'langchain'
const providerBlocked = computed(() => selectedAgent.value?.provider !== undefined && !mcpCapableProvider(selectedAgent.value.provider))
const lockedIds = computed(() =>
  agents.value.filter((a) => a.provider && !mcpCapableProvider(a.provider)).map((a) => a.id),
)

const serviceByName = computed(() => {
  const m: Record<string, McpService> = {}
  for (const s of services.value) m[s.name] = s
  return m
})
const assignedServices = computed(() =>
  mcpServices.value
    .map((name) => serviceByName.value[name])
    .filter((s): s is McpService => !!s),
)
const danglingNames = computed(() =>
  mcpServices.value.filter((name) => !serviceByName.value[name]),
)
const allEnabledCount = computed(() => services.value.filter((s) => s.enabled).length)

const assembly = useMcpAssembly(
  computed(() => (selectedAgent.value ? { id: selectedAgent.value.id, name: selectedAgent.value.name } : null)),
  mcpServices,
  allowAll,
  (key, params) => t(key, params ?? {}),
)
const pendingIds = assembly.pendingIds
const attachDisabledReason = computed<'allow-all' | 'provider' | null>(() => {
  if (providerBlocked.value) return 'provider'
  if (allowAll.value) return 'allow-all'
  return null
})

// --- service management state ---
const formOpen = ref(false)
const editingService = ref<McpService | null>(null)
const formSubmitting = ref(false)
const formError = ref('')
const deleteTarget = ref<McpService | null>(null)
const deleting = ref(false)
const testingId = ref<string | null>(null)
const testResults = ref<Record<string, { result: 'ok' | 'error'; message?: string }>>({})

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
    if (!selectedId.value && first) selectedId.value = first.id
  } catch {
    agentsError.value = t('skills.error.loadAgents')
    agents.value = []
  } finally {
    agentsLoading.value = false
  }
}

async function refreshServices() {
  servicesLoading.value = true
  servicesError.value = ''
  try {
    const res = await listMcpServices()
    services.value = res.services ?? []
  } catch {
    servicesError.value = t('mcp.error.loadServices')
    services.value = []
  } finally {
    servicesLoading.value = false
  }
}

async function loadSettings(agentId: string) {
  settingsLoading.value = true
  settingsError.value = ''
  try {
    const s = await getAgentSettings(agentId)
    mcpServices.value = s.mcp_services ?? []
    allowAll.value = s.allow_all_mcp ?? true
  } catch {
    settingsError.value = t('skills.error.loadInstalled')
  } finally {
    settingsLoading.value = false
  }
}

function selectAgent(id: string) {
  if (selectedId.value === id) return
  selectedId.value = id
  void router.replace({ query: { ...route.query, agent: id } })
}

watch(selectedId, (id) => {
  if (id) void loadSettings(id)
})

// --- service CRUD ---
function openCreate() {
  editingService.value = null
  formError.value = ''
  formOpen.value = true
}

function openEdit(svc: McpService) {
  editingService.value = svc
  formError.value = ''
  formOpen.value = true
}

async function submitForm(payload: McpServicePayload) {
  formSubmitting.value = true
  formError.value = ''
  try {
    if (editingService.value) {
      await updateMcpService(editingService.value.id, payload)
      toast.push(t('mcp.toast.updated', { name: editingService.value.name }), 'success')
    } else {
      await createMcpService(payload)
      toast.push(t('mcp.toast.created', { name: payload.name ?? '' }), 'success')
    }
    formOpen.value = false
    await refreshServices()
  } catch (e) {
    formError.value = (e as Error).message
  } finally {
    formSubmitting.value = false
  }
}

async function confirmDelete() {
  if (!deleteTarget.value) return
  deleting.value = true
  try {
    await deleteMcpService(deleteTarget.value.id)
    toast.push(t('mcp.toast.deleted', { name: deleteTarget.value.name }), 'success')
    deleteTarget.value = null
    await refreshServices()
    // Whitelist references are pruned server-side; refresh local view.
    if (selectedId.value) await loadSettings(selectedId.value)
  } catch (e) {
    toast.push(t('mcp.toast.deleteFailed', { reason: (e as Error).message }), 'error')
  } finally {
    deleting.value = false
  }
}

async function runTest(id: string) {
  testingId.value = id
  try {
    const res = await testMcpService(id)
    testResults.value = { ...testResults.value, [id]: res.ok ? { result: 'ok' } : { result: 'error', message: res.message } }
    toast.push(
      res.ok ? t('mcp.toast.testOk', { name: services.value.find((s) => s.id === id)?.name ?? '' })
             : t('mcp.toast.testFailed', { name: services.value.find((s) => s.id === id)?.name ?? '', reason: res.message }),
      res.ok ? 'success' : 'error',
    )
  } catch (e) {
    testResults.value = { ...testResults.value, [id]: { result: 'error', message: (e as Error).message } }
  } finally {
    testingId.value = null
  }
}

async function toggleEnabled(svc: McpService, enabled: boolean) {
  try {
    await updateMcpService(svc.id, { enabled })
    toast.push(t('mcp.toast.enabledToggled', { name: svc.name }), 'success')
    await refreshServices()
  } catch (e) {
    toast.push(t('mcp.toast.saveFailed', { reason: (e as Error).message }), 'error')
  }
}

// Attach/detach by service id → name.
const nameById = computed(() => {
  const m: Record<string, string> = {}
  for (const s of services.value) m[s.id] = s.name
  return m
})
function attachById(id: string) {
  const name = nameById.value[id]
  if (name) void assembly.attachService(name)
}
function detachById(idOrDangling: string) {
  if (idOrDangling.startsWith('__dangling__:')) {
    const name = idOrDangling.slice('__dangling__:'.length)
    mcpServices.value = mcpServices.value.filter((n) => n !== name)
    void assembly.detachService(name)
    return
  }
  const name = nameById.value[idOrDangling]
  if (name) void assembly.detachService(name)
}

onMounted(() => {
  void loadAgents()
  void refreshServices()
  const fromQuery = props.preselectAgentId || (typeof route.query.agent === 'string' ? route.query.agent : null)
  if (fromQuery) selectedId.value = fromQuery
})

defineExpose({ refreshServices })
</script>

<template>
  <div class="grid grid-cols-1 lg:grid-cols-[220px_1fr_360px] gap-4 h-full min-h-0" data-testid="mcp-bench">
    <div class="bg-base-100 rounded-2xl border border-base-300/50 overflow-hidden lg:h-full">
      <AgentPickList
        :agents="agents"
        :selected-id="selectedId"
        :loading="agentsLoading"
        :error="agentsError"
        :locked-ids="lockedIds"
        :locked-reason="t('mcp.assembly.providerLock')"
        @select="selectAgent"
        @retry="loadAgents"
        @goto-agents="router.push('/agents')"
      />
    </div>

    <div class="bg-base-100 rounded-2xl border border-base-300/50 overflow-hidden min-h-[320px]">
      <McpAssignPanel
        :agent="selectedAgent"
        :allow-all="allowAll"
        :allow-all-pending="assembly.allowAllPending.value"
        :assigned="assignedServices"
        :pending-ids="pendingIds"
        :provider-blocked="providerBlocked"
        :all-enabled-count="allEnabledCount"
        :loading="settingsLoading"
        :error="settingsError"
        :dangling-names="danglingNames"
        @toggle-allow-all="(v) => void assembly.setAllowAll(v)"
        @detach="detachById"
        @create-request="openCreate"
        @retry="selectedId && loadSettings(selectedId)"
      />
    </div>

    <div class="bg-base-100 rounded-2xl border border-base-300/50 overflow-hidden lg:h-full">
      <McpServicePanel
        :services="services"
        :installed-ids="assignedServices.map((s) => s.id)"
        :pending-ids="pendingIds"
        :attach-disabled-reason="attachDisabledReason"
        :testing-id="testingId"
        :test-results="testResults"
        :loading="servicesLoading"
        :error="servicesError"
        @attach="attachById"
        @test="(id) => void runTest(id)"
        @edit="openEdit"
        @request-delete="deleteTarget = $event"
        @toggle-enabled="(s, en) => void toggleEnabled(s, en)"
        @create="openCreate"
        @retry="refreshServices"
      />
    </div>

    <McpServiceFormModal
      :open="formOpen"
      :initial="editingService"
      :submitting="formSubmitting"
      :server-error="formError"
      @submit="submitForm"
      @cancel="formOpen = false"
    />

    <ConfirmDialog
      v-if="deleteTarget"
      :title="t('mcp.service.deleteTitle', { name: deleteTarget?.name ?? '' })"
      :message="t('mcp.service.deleteBody')"
      :confirm-text="t('mcp.service.deleteConfirm')"
      :cancel-text="t('mcp.service.cancel')"
      @confirm="confirmDelete"
      @cancel="deleteTarget = null"
    />
  </div>
</template>
