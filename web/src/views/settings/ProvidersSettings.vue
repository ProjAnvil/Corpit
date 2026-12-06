<script setup lang="ts">
import { onMounted, ref, reactive, computed, watch } from 'vue'
import { useRouter } from 'vue-router'
import { Server, Plus, Pencil, Trash2, Eye, EyeOff, Wifi, Loader2, ShieldAlert } from 'lucide-vue-next'
import {
  listProviders,
  createProvider,
  updateProvider,
  deleteProvider,
  getProviderAPIKey,
  pingProvider,
  pingTestProvider,
  getEncryptionStatus,
  listAgents,
  updateAgentSettings,
} from '@/api/client'
import type { Agent, ProviderConfig } from '@/types'

const router = useRouter()

const providers = ref<ProviderConfig[]>([])
const availableTypes = ref<string[]>([])
const loading = ref(false)
// Agents for service usage counts ("使用中：N") and the delete-migration
// flow — loaded once with the providers.
const agents = ref<Agent[]>([])

// usageCount: how many agents bind this service by profile name.
function usageCount(p: ProviderConfig): number {
  return agents.value.filter((a) => a.provider_profile === p.name).length
}

// settingDefault guards the "设为默认" action.
const settingDefault = ref(false)
async function setDefault(p: ProviderConfig) {
  settingDefault.value = true
  try {
    await updateProvider(p.id, { is_default: true })
    await load()
  } finally {
    settingDefault.value = false
  }
}

// Encryption readiness: when the key pair has not been generated, saving a
// provider with an API key fails on the backend. We surface this proactively
// at the top of the page and route the user to Security settings.
const encryptionReady = ref(true)
const encryptionStatusLoading = ref(true)

// Revealed API keys cache: provider id -> decrypted key
const revealedKeys = ref<Record<string, string>>({})
const revealLoading = ref<Record<string, boolean>>({})

// Ping results
const pingResults = ref<Record<string, { ok: boolean; error?: string } | null>>({})
const pingLoading = ref<Record<string, boolean>>({})

// Dialog state
const showDialog = ref(false)
const editingId = ref<string | null>(null)
const form = reactive({
  name: '',
  type: '',
  api_key: '',
  base_url: '',
  partner: '',
  // Optional pinned model id (custom models on OpenAI-compatible endpoints).
  // '' = partner default. Sent bare on update ('' clears the backend key).
  model: '',
  // DSN_47: openai partner only. '' = auto (per BaseURL), 'responses' |
  // 'chat_completions' = explicit. Sent bare ('' clears the backend key);
  // never coerce to undefined or the key would be dropped by JSON.stringify.
  apiStyle: '',
  enabled: true,
})

// In-dialog ping test
const dialogPingLoading = ref(false)
const dialogPingResult = ref<{ ok: boolean; error?: string } | null>(null)

// Whether the selected type needs an API key. DSN_46: langchain is the only
// engine; ollama (local) and gemini (local proxy) partners are keyless.
const needsApiKey = computed(() => {
  if (form.type === 'langchain') return form.partner !== 'ollama' && form.partner !== 'gemini'
  return false
})

// Whether the selected type supports base_url. DSN_46: langchain is the only
// engine; every partner accepts a custom endpoint.
const supportsBaseUrl = computed(() => form.type === 'langchain')

// DSN_47: only the openai partner distinguishes Responses vs Chat
// Completions; other partners hide the API style dropdown.
const supportsApiStyle = computed(() => form.type === 'langchain' && form.partner === 'openai')

// Validation error surfaced inline in the dialog
const formError = ref('')

// Whether the currently selected langchain partner already has a config.
// Per DSN_25 design D: same partner should not have two langchain configs.
function partnerAlreadyExists(): boolean {
  if (form.type !== 'langchain' || !form.partner) return false
  return providers.value.some(
    (p) => p.type === 'langchain' && p.partner === form.partner && p.id !== editingId.value,
  )
}

async function load() {
  loading.value = true
  try {
    const res = await listProviders()
    providers.value = res.providers ?? []
    availableTypes.value = res.available_types ?? []
    try {
      const ag = await listAgents()
      agents.value = ag.items ?? []
    } catch {
      agents.value = [] // usage counts degrade to 0, never block the page
    }
  } finally {
    loading.value = false
  }
}

async function loadEncryptionStatus() {
  encryptionStatusLoading.value = true
  try {
    const s = await getEncryptionStatus()
    encryptionReady.value = s.initialized
  } catch {
    // If the status endpoint itself fails, assume ready so we don't block the
    // UI; the backend save() path will still surface the real error.
    encryptionReady.value = true
  } finally {
    encryptionStatusLoading.value = false
  }
}

onMounted(() => {
  void load()
  void loadEncryptionStatus()
})

function goToSecurity() {
  router.push('/settings/security')
}

function openAdd() {
  editingId.value = null
  form.name = ''
  form.type = availableTypes.value[0] ?? ''
  form.api_key = ''
  form.base_url = ''
  form.partner = ''
  form.model = ''
  form.apiStyle = ''
  form.enabled = true
  formError.value = ''
  dialogPingResult.value = null
  showDialog.value = true
}

function openEdit(p: ProviderConfig) {
  editingId.value = p.id
  form.name = p.name
  form.type = p.type
  form.api_key = ''
  form.base_url = p.base_url ?? ''
  form.partner = p.partner ?? ''
  form.model = p.model ?? ''
  form.apiStyle = p.api_style ?? ''
  form.enabled = p.enabled
  formError.value = ''
  dialogPingResult.value = null
  showDialog.value = true
}

async function save() {
  // langchain requires a partner, and the same partner must not be configured twice.
  if (form.type === 'langchain') {
    if (!form.partner) {
      formError.value = 'langchain 必须选择一个 partner'
      return
    }
    if (partnerAlreadyExists()) {
      formError.value = `partner "${form.partner}" 已有 langchain 配置，请编辑那条记录而非新建`
      return
    }
  }
  formError.value = ''
  try {
    if (editingId.value) {
      await updateProvider(editingId.value, {
        api_key: form.api_key || undefined,
        base_url: form.base_url || undefined,
        // Bare pass on purpose: '' must reach the backend so it clears the
        // model key back to the partner default (undefined would drop the
        // key and make "default" unreachable once a model was ever saved).
        model: form.model.trim(),
        // Bare pass on purpose: '' must reach the backend so it clears the
        // api_style key back to "auto" (undefined would drop the key and
        // make "default" unreachable once a style was ever saved).
        api_style: form.apiStyle,
        enabled: form.enabled,
      })
    } else {
      await createProvider({
        name: form.name,
        type: form.type,
        api_key: form.api_key || undefined,
        base_url: form.base_url || undefined,
        // Only send partner for langchain; backend stores it in the config JSON.
        partner: form.type === 'langchain' ? form.partner : undefined,
        model: form.model.trim() || undefined,
        api_style: form.apiStyle,
        enabled: form.enabled,
      })
    }
  } catch (err: unknown) {
    // Keep the dialog open so the user can see why it failed and retry.
    formError.value = extractErrorMessage(err)
    return
  }
  showDialog.value = false
  await load()
}

// extractErrorMessage coerces an unknown thrown value into a human-readable
// string. The API client throws `new Error(body?.error?.message ?? 'HTTP x')`,
// so `err.message` already carries the backend message when available.
function extractErrorMessage(err: unknown): string {
  if (err instanceof Error) return err.message
  if (typeof err === 'string') return err
  return '操作失败，请重试'
}

// ── Delete-migration flow ─────────────────────────────────────────
// Deleting a referenced service strands its bound agents on the legacy
// partner fallback; the flow lists the affected members and offers a
// one-shot rebind to another service (or leave-unassigned with a warning).
const deleteFlow = ref<{
  provider: ProviderConfig
  affected: Agent[]
  target: string // '' = leave unassigned
} | null>(null)
const deleteFlowBusy = ref(false)

function openDeleteFlow(p: ProviderConfig) {
  const affected = agents.value.filter((a) => a.provider_profile === p.name)
  deleteFlow.value = { provider: p, affected, target: '' }
}

const deleteFlowTargets = computed(() =>
  providers.value.filter((c) => c.id !== deleteFlow.value?.provider.id && c.enabled),
)

async function confirmDeleteFlow() {
  const flow = deleteFlow.value
  if (!flow) return
  deleteFlowBusy.value = true
  try {
    if (flow.target) {
      const target = providers.value.find((c) => c.id === flow.target)
      for (const a of flow.affected) {
        await updateAgentSettings(a.id, {
          provider: 'langchain',
          partner: target?.partner ?? '',
          provider_profile: target?.name ?? '',
        })
      }
    }
    await deleteProvider(flow.provider.id)
    deleteFlow.value = null
    await load()
  } catch (err: unknown) {
    alert(`删除失败：${extractErrorMessage(err)}`)
  } finally {
    deleteFlowBusy.value = false
  }
}

async function toggleReveal(id: string) {
  if (revealedKeys.value[id]) {
    delete revealedKeys.value[id]
    return
  }
  revealLoading.value[id] = true
  try {
    const res = await getProviderAPIKey(id, true)
    revealedKeys.value[id] = res.api_key
  } catch (err: unknown) {
    // Key reveal is a best-effort UX feature; surface the failure rather
    // than silently leaving the spinner resolved with no key shown.
    console.error('reveal API key failed:', err)
    alert(`查看密钥失败：${extractErrorMessage(err)}`)
  } finally {
    revealLoading.value[id] = false
  }
}

async function doPing(id: string) {
  pingLoading.value[id] = true
  pingResults.value[id] = null
  try {
    pingResults.value[id] = await pingProvider(id)
  } catch (err: unknown) {
    pingResults.value[id] = { ok: false, error: String(err) }
  } finally {
    pingLoading.value[id] = false
  }
}

async function doDialogPingTest() {
  dialogPingLoading.value = true
  dialogPingResult.value = null
  try {
    dialogPingResult.value = await pingTestProvider({
    type: form.type,
    api_key: form.api_key || undefined,
    base_url: form.base_url || undefined,
      // Ping with the pinned model when present; the backend falls back to
      // the partner default otherwise.
      model: form.model.trim() || undefined,
      partner: form.type === 'langchain' ? form.partner : undefined,
      // Test with the selected style, or the dialog can claim "connection
      // failed" for a style the user just picked while save() succeeds.
      api_style: form.partner === 'openai' ? form.apiStyle : undefined,
    })
  } catch (err: unknown) {
    dialogPingResult.value = { ok: false, error: String(err) }
  } finally {
    dialogPingLoading.value = false
  }
}

function typeLabel(t: string) {
  const labels: Record<string, string> = {
    openai: 'OpenAI',
    gemini: 'Google Gemini',
    ollama: 'Ollama',
    langchain: 'LangChain',
  }
  return labels[t] ?? t
}

// Auto-fill name as "langchain-<partner>" when adding a new langchain config,
// to reduce accidental name collisions (the DB name column is UNIQUE).
// Only auto-fill when the user hasn't customized the name away from the
// langchain-prefix pattern.
watch(
  () => form.partner,
  (newPartner) => {
    if (editingId.value) return
    if (form.type !== 'langchain' || !newPartner) return
    const suggested = `langchain-${newPartner}`
    // Either empty, or still matching a previous langchain-* suggestion.
    if (form.name === '' || /^langchain-/.test(form.name)) {
      form.name = suggested
    }
  },
)
</script>

<template>
  <div class="flex flex-col gap-6">
    <div class="flex items-center justify-between">
      <div>
        <h2 class="text-lg font-bold">模型服务</h2>
        <p class="text-sm text-base-content/50 mt-1">管理 AI 模型供应商和 API 密钥，支持同一类型添加多个配置</p>
      </div>
      <button class="btn btn-primary btn-sm gap-1.5" @click="openAdd">
        <Plus class="w-4 h-4" />
        添加供应商
      </button>
    </div>

    <!-- Encryption not initialized warning -->
    <div
      v-if="!encryptionStatusLoading && !encryptionReady"
      class="border border-warning/40 bg-warning/5 rounded-xl p-4 flex items-start gap-3"
    >
      <ShieldAlert class="w-5 h-5 text-warning shrink-0 mt-0.5" />
      <div class="flex-1">
        <div class="text-sm font-semibold text-warning">加密未初始化</div>
        <p class="text-xs text-base-content/60 mt-1">
          尚未生成加密密钥，保存带 API Key 的供应商配置会失败。请先前往安全设置生成密钥。
        </p>
      </div>
      <button class="btn btn-warning btn-xs gap-1" @click="goToSecurity">
        前往安全设置
      </button>
    </div>

    <!-- Provider list -->
    <section>
      <div v-if="loading" class="flex justify-center py-8">
        <Loader2 class="w-6 h-6 animate-spin text-base-content/30" />
      </div>

      <div v-else-if="providers.length > 0" class="flex flex-col gap-2">
        <div
          v-for="p in providers"
          :key="p.id"
          class="bg-base-200 rounded-xl p-4"
        >
          <div class="flex items-center gap-4">
            <div
              class="w-10 h-10 rounded-lg flex items-center justify-center flex-shrink-0"
              :class="p.enabled ? 'bg-primary/15 text-primary' : 'bg-base-300 text-base-content/30'"
            >
              <Server class="w-5 h-5" />
            </div>
            <div class="flex-1 min-w-0">
              <div class="text-sm font-semibold flex items-center gap-2">
                {{ p.name }}
                <span class="badge badge-xs" :class="p.enabled ? 'badge-success' : 'badge-ghost'">
                  {{ p.enabled ? '启用' : '禁用' }}
                </span>
                <span v-if="p.is_default" class="badge badge-xs badge-primary badge-outline">全司默认</span>
                <span v-else-if="p.enabled" class="text-[10px] text-base-content/30">非默认</span>
              </div>
              <div class="text-xs text-base-content/40 mt-0.5">
                {{ typeLabel(p.type) }}
                <span v-if="p.partner" class="badge badge-xs badge-outline ml-1">partner: {{ p.partner }}</span>
                <span v-if="p.model" class="badge badge-xs badge-accent badge-outline ml-1 font-mono">model: {{ p.model }}</span>
                <span v-if="p.base_url" class="font-mono ml-1">· {{ p.base_url }}</span>
                <span class="ml-1">· 使用中 {{ usageCount(p) }}</span>
              </div>
            </div>

            <!-- API Key reveal toggle -->
            <div v-if="p.has_api_key" class="flex items-center gap-1">
              <span class="text-xs font-mono text-base-content/40">
                {{ revealedKeys[p.id] ?? '••••••••' }}
              </span>
              <button
                class="btn btn-ghost btn-xs btn-square"
                :disabled="revealLoading[p.id]"
                @click="toggleReveal(p.id)"
                :title="revealedKeys[p.id] ? '隐藏' : '显示'"
              >
                <Loader2 v-if="revealLoading[p.id]" class="w-3.5 h-3.5 animate-spin" />
                <EyeOff v-else-if="revealedKeys[p.id]" class="w-3.5 h-3.5" />
                <Eye v-else class="w-3.5 h-3.5" />
              </button>
            </div>

            <!-- Actions -->
            <div class="flex items-center gap-1">
              <button class="btn btn-ghost btn-xs btn-square" title="测试连接" :disabled="pingLoading[p.id]" @click="doPing(p.id)">
                <Loader2 v-if="pingLoading[p.id]" class="w-3.5 h-3.5 animate-spin" />
                <Wifi v-else class="w-3.5 h-3.5" />
              </button>
              <button
                v-if="p.enabled && !p.is_default"
                class="btn btn-ghost btn-xs"
                :disabled="settingDefault"
                title="设为全司默认服务"
                @click="setDefault(p)"
              >
                {{ settingDefault ? '…' : '设为默认' }}
              </button>
              <button class="btn btn-ghost btn-xs btn-square" title="编辑" @click="openEdit(p)">
                <Pencil class="w-3.5 h-3.5" />
              </button>
              <button class="btn btn-ghost btn-xs btn-square text-error" title="删除" @click="openDeleteFlow(p)">
                <Trash2 class="w-3.5 h-3.5" />
              </button>
            </div>
          </div>

          <!-- Ping result -->
          <div v-if="pingResults[p.id]" class="mt-2 text-xs pl-14">
            <span v-if="pingResults[p.id]?.ok" class="text-success">✓ 连接成功</span>
            <span v-else class="text-error">✗ {{ pingResults[p.id]?.error ?? '连接失败' }}</span>
          </div>
        </div>
      </div>

      <div v-else class="bg-base-200 rounded-xl p-6 text-center">
        <p class="text-sm text-base-content/30">暂无配置的模型供应商</p>
        <p class="text-xs text-base-content/20 mt-1">点击"添加供应商"开始配置</p>
      </div>
    </section>

    <!-- Add / Edit dialog -->
    <dialog class="modal" :class="{ 'modal-open': showDialog }">
      <div class="modal-box max-w-sm">
        <h3 class="font-bold text-lg mb-4">
          {{ editingId ? '编辑供应商' : '添加供应商' }}
        </h3>
        <form @submit.prevent="save" class="flex flex-col gap-3">
          <label class="form-control w-full">
            <div class="label"><span class="label-text">名称</span></div>
            <input
              v-model="form.name"
              type="text"
              class="input input-bordered w-full input-sm"
              placeholder="e.g. my-openai"
              :disabled="!!editingId"
              required
            />
          </label>

          <label class="form-control w-full">
            <div class="label"><span class="label-text">类型</span></div>
            <select
              v-model="form.type"
              class="select select-bordered w-full select-sm"
              :disabled="!!editingId"
              required
            >
              <option v-for="t in availableTypes" :key="t" :value="t">{{ typeLabel(t) }}</option>
            </select>
          </label>

          <label v-if="needsApiKey" class="form-control w-full">
            <div class="label"><span class="label-text">API Key</span></div>
            <input
              v-model="form.api_key"
              type="password"
              class="input input-bordered w-full input-sm font-mono"
              :placeholder="editingId ? '留空则不修改' : 'sk-...'"
            />
          </label>

          <label v-if="supportsBaseUrl" class="form-control w-full">
            <div class="label"><span class="label-text">Base URL</span></div>
            <input
              v-model="form.base_url"
              type="url"
              class="input input-bordered w-full input-sm font-mono"
              :placeholder="form.type === 'ollama' ? 'http://localhost:11434' : '自定义 API 端点，可选'"
            />
          </label>

          <!-- langchain-only: partner selection (DSN_25 design D). Each
               langchain config corresponds to exactly one partner. -->
          <label v-if="form.type === 'langchain'" class="form-control w-full">
            <div class="label"><span class="label-text">Partner</span></div>
            <select
              v-model="form.partner"
              class="select select-bordered w-full select-sm"
              :required="form.type === 'langchain'"
            >
              <option value="" disabled>选择 partner…</option>
              <option value="anthropic">Anthropic (Claude)</option>
              <option value="openai">OpenAI (GPT)</option>
              <option value="ollama">Ollama (本地)</option>
              <option value="gemini">Google Gemini</option>
            </select>
            <div class="label-text-alt text-xs text-base-content/50">
              每条 langchain config 对应一个 partner；为不同 partner 创建不同 config（如 langchain-anthropic）。
            </div>
          </label>

          <!-- langchain-only: optional pinned model id. Free text — any
               custom model served by the endpoint (deepseek / glm / qwen on
               an OpenAI-compatible base_url, local ollama tags, …). Empty
               keeps the partner default. -->
          <label v-if="form.type === 'langchain'" class="form-control w-full">
            <div class="label"><span class="label-text">模型（可选）</span></div>
            <input
              v-model="form.model"
              type="text"
              class="input input-bordered w-full input-sm font-mono"
              :placeholder="form.partner ? `自定义模型 ID，留空使用 ${form.partner} 默认` : '自定义模型 ID，可选'"
            />
            <div class="label-text-alt text-xs text-base-content/50">
              自由填写：兼容端点上的任意模型 ID（如 deepseek-chat、glm-4.7、qwen3-max、本地 ollama tag）。未单独指定模型的 Agent 会使用这里固定的模型。
            </div>
          </label>

          <!-- openai partner only: explicit API style (DSN_47). '' = auto. -->
          <label v-if="supportsApiStyle" class="form-control w-full">
            <div class="label"><span class="label-text">API 风格</span></div>
            <select v-model="form.apiStyle" class="select select-bordered w-full select-sm">
              <option value="">默认（按 BaseURL 自动）</option>
              <option value="responses">Responses API</option>
              <option value="chat_completions">Chat Completions</option>
            </select>
            <div class="label-text-alt text-xs text-base-content/50">
              默认时：设置了 BaseURL 走 Chat Completions，官方端点走 Responses API。
            </div>
          </label>

          <label class="flex items-center gap-2 cursor-pointer">
            <input v-model="form.enabled" type="checkbox" class="toggle toggle-sm toggle-primary" />
            <span class="text-sm">启用</span>
          </label>

          <!-- Ping test result in dialog -->
          <div v-if="dialogPingResult" class="text-xs mt-1">
            <span v-if="dialogPingResult.ok" class="text-success">✓ 连接成功</span>
            <span v-else class="text-error">✗ {{ dialogPingResult.error ?? '连接失败' }}</span>
          </div>

          <!-- Inline validation error -->
          <div v-if="formError" class="text-xs text-error mt-1">{{ formError }}</div>

          <div class="modal-action mt-2">
            <button type="button" class="btn btn-ghost btn-sm" @click="showDialog = false">
              取消
            </button>
            <button
              type="button"
              class="btn btn-outline btn-sm gap-1"
              :disabled="dialogPingLoading || !form.type"
              @click="doDialogPingTest"
            >
              <Loader2 v-if="dialogPingLoading" class="w-3.5 h-3.5 animate-spin" />
              <Wifi v-else class="w-3.5 h-3.5" />
              测试连接
            </button>
            <button type="submit" class="btn btn-primary btn-sm">
              {{ editingId ? '保存' : '添加' }}
            </button>
          </div>
        </form>
      </div>
      <form method="dialog" class="modal-backdrop" @click="showDialog = false">
        <button>close</button>
      </form>
    </dialog>

    <!-- Delete-migration flow -->
    <dialog class="modal" :class="{ 'modal-open': !!deleteFlow }">
      <div class="modal-box max-w-md">
        <h3 class="font-bold text-lg mb-2">删除模型服务</h3>
        <p class="text-sm text-base-content/60">
          确定删除 <span class="font-mono">{{ deleteFlow?.provider.name }}</span>？
        </p>
        <div v-if="deleteFlow && deleteFlow.affected.length > 0" class="mt-3">
          <p class="text-xs text-warning mb-2">
            ⚠ 以下 {{ deleteFlow.affected.length }} 位成员绑定在此服务上，删除后他们将回退到引擎默认：
          </p>
          <div class="flex flex-wrap gap-1 max-h-28 overflow-y-auto">
            <span v-for="a in deleteFlow.affected" :key="a.id" class="badge badge-sm badge-outline">
              {{ a.name }}
            </span>
          </div>
          <div class="mt-3">
            <label class="text-xs text-base-content/40 mb-1 block">将他们迁移到</label>
            <select v-model="deleteFlow.target" class="select select-bordered select-sm w-full">
              <option value="">不迁移（回退引擎默认）</option>
              <option v-for="c in deleteFlowTargets" :key="c.id" :value="c.id">
                {{ c.name }} · {{ c.partner }}{{ c.model ? ` · ${c.model}` : '' }}
              </option>
            </select>
          </div>
        </div>
        <div class="modal-action mt-2">
          <button class="btn btn-ghost btn-sm" @click="deleteFlow = null">取消</button>
          <button class="btn btn-error btn-sm" :disabled="deleteFlowBusy" @click="confirmDeleteFlow">
            <span v-if="deleteFlowBusy" class="loading loading-spinner loading-xs"></span>
            删除{{ deleteFlow?.target ? '并迁移' : '' }}
          </button>
        </div>
      </div>
    </dialog>
  </div>
</template>
