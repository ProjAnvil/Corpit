<script setup lang="ts">
import { onMounted, ref, reactive, computed } from 'vue'
import { Server, Plus, Pencil, Trash2, Eye, EyeOff, Wifi, Loader2 } from 'lucide-vue-next'
import {
  listProviders,
  createProvider,
  updateProvider,
  deleteProvider,
  getProviderAPIKey,
  pingProvider,
  pingTestProvider,
} from '@/api/client'
import type { ProviderConfig } from '@/types'

const providers = ref<ProviderConfig[]>([])
const availableTypes = ref<string[]>([])
const loading = ref(false)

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
  model: '',
  base_url: '',
  enabled: true,
})

// In-dialog ping test
const dialogPingLoading = ref(false)
const dialogPingResult = ref<{ ok: boolean; error?: string } | null>(null)

// Whether the selected type needs an API key
const needsApiKey = computed(() => {
  return form.type !== 'claude' && form.type !== 'ollama'
})

// Whether the selected type supports base_url
const supportsBaseUrl = computed(() => {
  return ['ollama', 'openai', 'claude-api'].includes(form.type)
})

async function load() {
  loading.value = true
  try {
    const res = await listProviders()
    providers.value = res.providers ?? []
    availableTypes.value = res.available_types ?? []
  } finally {
    loading.value = false
  }
}

onMounted(load)

function openAdd() {
  editingId.value = null
  form.name = ''
  form.type = availableTypes.value[0] ?? ''
  form.api_key = ''
  form.model = ''
  form.base_url = ''
  form.enabled = true
  dialogPingResult.value = null
  showDialog.value = true
}

function openEdit(p: ProviderConfig) {
  editingId.value = p.id
  form.name = p.name
  form.type = p.type
  form.api_key = ''
  form.model = p.model ?? ''
  form.base_url = p.base_url ?? ''
  form.enabled = p.enabled
  dialogPingResult.value = null
  showDialog.value = true
}

async function save() {
  if (editingId.value) {
    await updateProvider(editingId.value, {
      api_key: form.api_key || undefined,
      model: form.model || undefined,
      base_url: form.base_url || undefined,
      enabled: form.enabled,
    })
  } else {
    await createProvider({
      name: form.name,
      type: form.type,
      api_key: form.api_key || undefined,
      model: form.model || undefined,
      base_url: form.base_url || undefined,
      enabled: form.enabled,
    })
  }
  showDialog.value = false
  await load()
}

async function remove(id: string) {
  if (!confirm('确定删除此供应商配置？')) return
  await deleteProvider(id)
  await load()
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
      model: form.model || undefined,
      base_url: form.base_url || undefined,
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
    'claude-api': 'Claude API',
    claude: 'Claude (Local)',
    gemini: 'Google Gemini',
    ollama: 'Ollama',
  }
  return labels[t] ?? t
}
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
              </div>
              <div class="text-xs text-base-content/40 mt-0.5">
                {{ typeLabel(p.type) }}
                <span v-if="p.model" class="font-mono ml-1">· {{ p.model }}</span>
                <span v-if="p.base_url" class="font-mono ml-1">· {{ p.base_url }}</span>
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
              <button class="btn btn-ghost btn-xs btn-square" title="编辑" @click="openEdit(p)">
                <Pencil class="w-3.5 h-3.5" />
              </button>
              <button class="btn btn-ghost btn-xs btn-square text-error" title="删除" @click="remove(p.id)">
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

          <label class="form-control w-full">
            <div class="label"><span class="label-text">模型</span></div>
            <input
              v-model="form.model"
              type="text"
              class="input input-bordered w-full input-sm font-mono"
              placeholder="默认模型，可选"
            />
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
  </div>
</template>
