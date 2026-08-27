<script setup lang="ts">
import { computed, onMounted, onUnmounted, reactive, ref } from 'vue'
import { Database, Loader2, Search, Sparkles, AlertTriangle, CheckCircle2, Brain } from 'lucide-vue-next'
import {
  listCorps,
  getCorpMemoryEngine,
  updateCorpMemoryEngine,
  probeEmbeddingModels,
  startReindex,
  getReindexStatus,
} from '@/api/client'
import type {
  Corp,
  EmbeddingProvider,
  LadyMLLMProvider,
  EmbeddingModelInfo,
  MemoryEngineConfig,
  ReindexJobStatus,
} from '@/types'

// ---------------------------------------------------------------------------
// Corp picker
// ---------------------------------------------------------------------------

const corps = ref<Corp[]>([])
const selectedCorpId = ref<string>('')
const corpsLoading = ref(false)

async function loadCorps() {
  corpsLoading.value = true
  try {
    const res = await listCorps()
    corps.value = res.corps ?? []
    if (corps.value.length > 0 && !selectedCorpId.value) {
      const first = corps.value[0]
      if (first) selectedCorpId.value = first.id
    }
  } catch (err: unknown) {
    console.error('listCorps failed:', err)
  } finally {
    corpsLoading.value = false
  }
}

// ---------------------------------------------------------------------------
// Config repopulation
//
// The backend always returns a concrete engine type (corps without a
// memory_engine segment → `{"type":"ladym"}`), so we can bind directly
// without special-casing "no config". Missing optional fields fall back to
// the form defaults.
// ---------------------------------------------------------------------------

const configLoading = ref(false)
const configError = ref('')

/** applyConfig populates the form from a fetched EngineConfig. */
function applyConfig(cfg: MemoryEngineConfig) {
  const lo = cfg.ladym_options
  if (!lo) return

  if (lo.embedding) {
    form.embeddingProvider = lo.embedding as EmbeddingProvider
  }
  if (typeof lo.embedding_base_url === 'string' && lo.embedding_base_url) {
    form.embeddingBaseURL = lo.embedding_base_url
  }
  if (typeof lo.embedding_model === 'string') {
    form.embeddingModel = lo.embedding_model
  }
  if (lo.llm_provider) {
    form.llmProvider = lo.llm_provider as LadyMLLMProvider
  }
  if (typeof lo.llm_model === 'string') {
    form.llmModel = lo.llm_model
  }
  if (typeof lo.llm_base_url === 'string' && lo.llm_base_url) {
    form.llmBaseURL = lo.llm_base_url
  }
}

async function loadCorpConfig(corpId: string) {
  if (!corpId) return
  configLoading.value = true
  configError.value = ''
  try {
    const cfg = await getCorpMemoryEngine(corpId)
    applyConfig(cfg)
  } catch (err: unknown) {
    // Repopulation failure is non-fatal — the user can still save a fresh
    // config. Surface the error so they know why the form looks default.
    configError.value = err instanceof Error ? err.message : String(err)
  } finally {
    configLoading.value = false
  }
}

// ---------------------------------------------------------------------------
// Form state
//
// LadyM is the sole engine (DSN_38): no engine-type picker, just its model
// parameters. Defaults match the factory: hashing embedding (offline,
// zero-config, CJK-aware) + llm=none (heuristic consolidation).
// ---------------------------------------------------------------------------

const form = reactive({
  // Embedding config
  embeddingProvider: 'hashing' as EmbeddingProvider,
  embeddingBaseURL: 'http://localhost:11434',
  embeddingModel: '',
  embeddingAPIKey: '',
  // LLM config (LadyM System-2 cognitive operations)
  llmProvider: 'none' as LadyMLLMProvider,
  llmModel: '',
  llmBaseURL: 'http://localhost:11434',
})

const isRemoteEmbedding = computed(
  () => form.embeddingProvider === 'openai' || form.embeddingProvider === 'ollama',
)
const needsAPIKey = computed(() => form.embeddingProvider === 'openai')

// ---------------------------------------------------------------------------
// Probe embedding models
// ---------------------------------------------------------------------------

const probeLoading = ref(false)
const probeError = ref('')
const probedModels = ref<EmbeddingModelInfo[]>([])

// Sort probed models so recommended ones surface first.
const sortedProbedModels = computed(() =>
  [...probedModels.value].sort((a, b) => {
    if (a.recommended !== b.recommended) return a.recommended ? -1 : 1
    return a.name.localeCompare(b.name)
  }),
)

async function handleProbe() {
  const baseURL =
    form.embeddingProvider === 'openai'
      ? 'https://api.openai.com'
      : form.embeddingBaseURL
  if (!baseURL) {
    probeError.value = '请填写 Base URL'
    return
  }
  probeLoading.value = true
  probeError.value = ''
  probedModels.value = []
  try {
    const res = await probeEmbeddingModels({
      provider: form.embeddingProvider as 'openai' | 'ollama',
      base_url: baseURL,
      api_key: form.embeddingAPIKey || undefined,
    })
    probedModels.value = res.models ?? []
    if (probedModels.value.length === 0) {
      probeError.value = '远端未返回任何模型'
    }
  } catch (err: unknown) {
    probeError.value = err instanceof Error ? err.message : String(err)
  } finally {
    probeLoading.value = false
  }
}

// Switching provider resets probe state and re-applies the provider default
// baseURL so the user does not have to clear stale values manually.
function onEmbeddingProviderChange() {
  probedModels.value = []
  probeError.value = ''
  form.embeddingModel = ''
  if (form.embeddingProvider === 'ollama') {
    form.embeddingBaseURL = 'http://localhost:11434'
  }
}

// ---------------------------------------------------------------------------
// Save → PATCH memory-engine
// ---------------------------------------------------------------------------

const saving = ref(false)
const saveError = ref('')
const saveOk = ref(false)

function buildEngineConfig(): MemoryEngineConfig {
  const config: MemoryEngineConfig = { type: 'ladym' }

  if (form.embeddingProvider !== 'hashing') {
    const lo: Record<string, unknown> = {
      embedding: form.embeddingProvider,
    }
    if (form.embeddingBaseURL && form.embeddingProvider === 'ollama') {
      lo.embedding_base_url = form.embeddingBaseURL
    }
    if (form.embeddingModel) {
      lo.embedding_model = form.embeddingModel
    }
    config.ladym_options = lo as MemoryEngineConfig['ladym_options']
  }

  if (form.llmProvider !== 'none') {
    const lo: Record<string, unknown> = (config.ladym_options ??= {}) as Record<string, unknown>
    lo.llm_provider = form.llmProvider
    if (form.llmModel) lo.llm_model = form.llmModel
    if (form.llmBaseURL) lo.llm_base_url = form.llmBaseURL
  }

  return config
}

async function handleSave() {
  if (!selectedCorpId.value) {
    saveError.value = '请先选择目标公司'
    return
  }
  saving.value = true
  saveError.value = ''
  saveOk.value = false
  try {
    await updateCorpMemoryEngine(selectedCorpId.value, buildEngineConfig())
    saveOk.value = true
    // LadyM supports reindex — offer to backfill historical memories after a
    // config change (e.g. switching embedding provider requires re-embedding).
    if (
      form.embeddingProvider !== 'hashing' &&
      confirm('配置已保存。是否立即索引历史记忆？后台异步执行，可在此页查看进度。')
    ) {
      await handleStartReindex()
    }
  } catch (err: unknown) {
    saveError.value = err instanceof Error ? err.message : String(err)
  } finally {
    saving.value = false
  }
}

// ---------------------------------------------------------------------------
// Reindex polling
// ---------------------------------------------------------------------------

const reindexStatus = ref<ReindexJobStatus | null>(null)
const reindexError = ref('')
let reindexTimer: ReturnType<typeof setInterval> | null = null

async function handleStartReindex() {
  if (!selectedCorpId.value) return
  reindexError.value = ''
  try {
    reindexStatus.value = await startReindex(selectedCorpId.value)
    // Only poll while running; completed/failed snapshots are terminal.
    if (reindexStatus.value.status === 'running') {
      startReindexPolling()
    }
  } catch (err: unknown) {
    reindexError.value = err instanceof Error ? err.message : String(err)
  }
}

function startReindexPolling() {
  stopReindexPolling()
  reindexTimer = setInterval(async () => {
    if (!selectedCorpId.value) return
    try {
      const s = await getReindexStatus(selectedCorpId.value)
      reindexStatus.value = s
      if (s.status !== 'running') {
        stopReindexPolling()
      }
    } catch (err: unknown) {
      reindexError.value = err instanceof Error ? err.message : String(err)
      stopReindexPolling()
    }
  }, 1500)
}

function stopReindexPolling() {
  if (reindexTimer !== null) {
    clearInterval(reindexTimer)
    reindexTimer = null
  }
}

async function refreshReindexStatus() {
  if (!selectedCorpId.value) return
  reindexError.value = ''
  try {
    reindexStatus.value = await getReindexStatus(selectedCorpId.value)
  } catch (err: unknown) {
    reindexError.value = err instanceof Error ? err.message : String(err)
  }
}

// When the user picks a different corp, refresh its reindex status so a
// running job is visible immediately, and repopulate the form from the
// corp's persisted config so the user sees what is currently saved.
async function onCorpChange() {
  reindexStatus.value = null
  reindexError.value = ''
  saveOk.value = false
  saveError.value = ''
  if (selectedCorpId.value) {
    await Promise.all([refreshReindexStatus(), loadCorpConfig(selectedCorpId.value)])
  }
}

onMounted(async () => {
  await loadCorps()
  if (selectedCorpId.value) {
    // Load config + reindex status in parallel — the form fields do not
    // depend on reindex status, so the two calls cannot race.
    await Promise.all([
      loadCorpConfig(selectedCorpId.value),
      refreshReindexStatus(),
    ])
  }
})

onUnmounted(() => {
  stopReindexPolling()
})
</script>

<template>
  <div class="flex flex-col gap-6">
    <!-- Header -->
    <div>
      <h2 class="text-lg font-bold">记忆引擎</h2>
      <p class="text-sm text-base-content/50 mt-1">
        LadyM 脑启发多层记忆框架 —— Corpit 的标准记忆引擎（唯一，不可切换）
      </p>
    </div>

    <!-- Engine info banner (no picker — LadyM is the only engine, DSN_38) -->
    <section>
      <div class="bg-primary/5 border border-primary/30 rounded-xl p-4 flex items-start gap-3">
        <Brain class="w-5 h-5 text-primary shrink-0 mt-0.5" />
        <div class="text-sm">
          <div class="font-semibold flex items-center gap-2">
            LadyM
            <span class="badge badge-xs badge-primary">标准引擎</span>
          </div>
          <p class="text-xs text-base-content/60 mt-1">
            六层记忆模型（工作/情景/语义/程序/联想 + System 2），ACT-R 激活排序，认知固化管线。
            关系元数据仍以 SQLite 为权威；召回质量与认知演化归 LadyM。
          </p>
        </div>
      </div>
    </section>

    <!-- Corp picker -->
    <section>
      <h3 class="text-xs font-semibold uppercase tracking-wider text-base-content/40 mb-3">目标公司</h3>
      <div class="bg-base-200 rounded-xl p-4 flex flex-col gap-2">
        <div class="flex items-center gap-3">
          <Database class="w-5 h-5 text-base-content/40 shrink-0" />
          <Loader2 v-if="corpsLoading" class="w-4 h-4 animate-spin text-base-content/40" />
          <select
            v-else
            v-model="selectedCorpId"
            class="select select-bordered select-sm flex-1"
            @change="onCorpChange"
          >
            <option value="" disabled>选择公司…</option>
            <option v-for="c in corps" :key="c.id" :value="c.id">{{ c.name }}</option>
          </select>
          <span v-if="configLoading" class="text-xs text-base-content/40 flex items-center gap-1">
            <Loader2 class="w-3 h-3 animate-spin" />
            读取配置…
          </span>
        </div>
        <div v-if="configError" class="text-xs text-warning flex items-center gap-1">
          <AlertTriangle class="w-3 h-3" />
          读取已保存配置失败（{{ configError }}）；以下表单为默认值，保存即覆盖。
        </div>
      </div>
    </section>

    <!-- Embedding config -->
    <section>
      <h3 class="text-xs font-semibold uppercase tracking-wider text-base-content/40 mb-3">Embedding 配置</h3>
      <div class="bg-base-200 rounded-xl p-4 flex flex-col gap-4">
        <!-- Provider radio -->
        <div class="flex flex-col gap-2">
          <label
            class="flex items-center gap-3 p-3 rounded-lg cursor-pointer border"
            :class="form.embeddingProvider === 'hashing'
              ? 'bg-primary/5 border-primary/30'
              : 'bg-base-100 border-base-300 hover:bg-base-300'"
          >
            <input
              v-model="form.embeddingProvider"
              type="radio"
              name="embed-provider"
              class="radio radio-primary radio-sm"
              value="hashing"
              @change="onEmbeddingProviderChange"
            />
            <div class="flex-1">
              <div class="text-sm font-medium">Hashing <span class="badge badge-xs badge-primary ml-1">默认</span></div>
              <div class="text-xs text-base-content/50">离线确定性哈希向量，零配置，内置中文（CJK）支持</div>
            </div>
          </label>
          <label
            class="flex items-center gap-3 p-3 rounded-lg cursor-pointer border"
            :class="form.embeddingProvider === 'ollama'
              ? 'bg-primary/5 border-primary/30'
              : 'bg-base-100 border-base-300 hover:bg-base-300'"
          >
            <input
              v-model="form.embeddingProvider"
              type="radio"
              name="embed-provider"
              class="radio radio-primary radio-sm"
              value="ollama"
              @change="onEmbeddingProviderChange"
            />
            <div class="flex-1">
              <div class="text-sm font-medium">Ollama <span class="badge badge-xs badge-secondary ml-1">本地</span></div>
              <div class="text-xs text-base-content/50">本地 Embedding 服务，无需 API Key</div>
            </div>
          </label>
          <label
            class="flex items-center gap-3 p-3 rounded-lg cursor-pointer border"
            :class="form.embeddingProvider === 'openai'
              ? 'bg-primary/5 border-primary/30'
              : 'bg-base-100 border-base-300 hover:bg-base-300'"
          >
            <input
              v-model="form.embeddingProvider"
              type="radio"
              name="embed-provider"
              class="radio radio-primary radio-sm"
              value="openai"
              @change="onEmbeddingProviderChange"
            />
            <div class="flex-1">
              <div class="text-sm font-medium">OpenAI</div>
              <div class="text-xs text-base-content/50">云端 Embedding，复用 OpenAI provider 配置的 API Key</div>
            </div>
          </label>
        </div>

        <template v-if="isRemoteEmbedding">
          <!-- Base URL -->
          <label class="form-control w-full">
            <div class="label">
              <span class="label-text text-xs">Base URL</span>
              <span v-if="form.embeddingProvider === 'openai'" class="label-text-alt text-xs text-base-content/40">
                暂仅支持官方端点
              </span>
            </div>
            <input
              v-model="form.embeddingBaseURL"
              type="url"
              class="input input-bordered input-sm w-full font-mono"
              :placeholder="form.embeddingProvider === 'ollama' ? 'http://localhost:11434' : 'https://api.openai.com'"
              :disabled="form.embeddingProvider === 'openai'"
            />
          </label>

          <!-- Model + probe -->
          <div>
            <div class="label">
              <span class="label-text text-xs">Embedding 模型</span>
              <span class="label-text-alt text-xs text-base-content/40">可手动输入或探测后选择</span>
            </div>
            <div class="flex gap-2">
              <input
                v-model="form.embeddingModel"
                list="probe-models-list"
                type="text"
                class="input input-bordered input-sm flex-1 font-mono"
                :placeholder="form.embeddingProvider === 'ollama' ? 'nomic-embed-text' : 'text-embedding-3-small'"
              />
              <button
                type="button"
                class="btn btn-outline btn-sm gap-1"
                :disabled="probeLoading || (form.embeddingProvider === 'ollama' && !form.embeddingBaseURL)"
                @click="handleProbe"
              >
                <Loader2 v-if="probeLoading" class="w-3.5 h-3.5 animate-spin" />
                <Search v-else class="w-3.5 h-3.5" />
                探测模型
              </button>
              <datalist id="probe-models-list">
                <option v-for="m in sortedProbedModels" :key="m.name" :value="m.name">
                  {{ m.recommended ? '★ 推荐' : '' }}
                </option>
              </datalist>
            </div>
            <!-- Probe results -->
            <div v-if="probedModels.length > 0" class="mt-2 flex flex-wrap gap-1.5">
              <button
                v-for="m in sortedProbedModels"
                :key="m.name"
                type="button"
                class="badge badge-sm cursor-pointer gap-1"
                :class="form.embeddingModel === m.name
                  ? 'badge-primary'
                  : m.recommended
                    ? 'badge-secondary'
                    : 'badge-outline'"
                @click="form.embeddingModel = m.name"
              >
                <Sparkles v-if="m.recommended" class="w-3 h-3" />
                {{ m.name }}
              </button>
            </div>
            <div v-if="probeError" class="text-xs text-error mt-2 flex items-center gap-1">
              <AlertTriangle class="w-3 h-3" />
              {{ probeError }}
            </div>
          </div>

          <!-- API key (OpenAI only) -->
          <label v-if="needsAPIKey" class="form-control w-full">
            <div class="label">
              <span class="label-text text-xs">API Key</span>
              <span class="label-text-alt text-xs text-base-content/40">留空则复用 provider_configs 已存 key</span>
            </div>
            <input
              v-model="form.embeddingAPIKey"
              type="password"
              class="input input-bordered input-sm w-full font-mono"
              placeholder="sk-..."
            />
            <div class="label-text-alt text-xs text-base-content/40 mt-1">
              apiKey 不写入 corp 配置；仅用于本次探测，保存时由后端从加密的 provider_configs 解析。
            </div>
          </label>
        </template>
      </div>
    </section>

    <!-- LadyM LLM (System-2) config -->
    <section>
      <h3 class="text-xs font-semibold uppercase tracking-wider text-base-content/40 mb-3">认知固化 LLM（System 2）</h3>
      <div class="bg-base-200 rounded-xl p-4 flex flex-col gap-4">
        <div class="flex flex-col gap-2">
          <label
            class="flex items-center gap-3 p-3 rounded-lg cursor-pointer border"
            :class="form.llmProvider === 'none'
              ? 'bg-base-100 border-base-300'
              : 'bg-base-100 border-base-300 hover:bg-base-300'"
          >
            <input
              v-model="form.llmProvider"
              type="radio"
              name="llm-provider"
              class="radio radio-primary radio-sm"
              value="none"
            />
            <div class="flex-1">
              <div class="text-sm font-medium">None <span class="badge badge-xs badge-primary ml-1">默认</span></div>
              <div class="text-xs text-base-content/50">启发式固化（离线零配置），Corpit 自带 Distiller 不受影响</div>
            </div>
          </label>
          <label
            class="flex items-center gap-3 p-3 rounded-lg cursor-pointer border"
            :class="form.llmProvider === 'ollama'
              ? 'bg-primary/5 border-primary/30'
              : 'bg-base-100 border-base-300 hover:bg-base-300'"
          >
            <input
              v-model="form.llmProvider"
              type="radio"
              name="llm-provider"
              class="radio radio-primary radio-sm"
              value="ollama"
            />
            <div class="flex-1">
              <div class="text-sm font-medium">Ollama</div>
              <div class="text-xs text-base-content/50">本地 LLM 驱动 consolidate / playbook / L5 / L6 提取</div>
            </div>
          </label>
          <label
            class="flex items-center gap-3 p-3 rounded-lg cursor-pointer border"
            :class="form.llmProvider === 'openai'
              ? 'bg-primary/5 border-primary/30'
              : 'bg-base-100 border-base-300 hover:bg-base-300'"
          >
            <input
              v-model="form.llmProvider"
              type="radio"
              name="llm-provider"
              class="radio radio-primary radio-sm"
              value="openai"
            />
            <div class="flex-1">
              <div class="text-sm font-medium">OpenAI</div>
              <div class="text-xs text-base-content/50">
                云端 LLM 驱动 consolidate / playbook / L5 / L6 提取（key 从加密 provider_configs 解析）
              </div>
            </div>
          </label>
        </div>

        <template v-if="form.llmProvider === 'ollama' || form.llmProvider === 'openai'">
          <label v-if="form.llmProvider === 'openai'" class="form-control w-full">
            <div class="label"><span class="label-text text-xs">Base URL（可选，兼容网关）</span></div>
            <input
              v-model="form.llmBaseURL"
              type="url"
              class="input input-bordered input-sm w-full font-mono"
              placeholder="https://api.openai.com"
            />
          </label>
          <label v-if="form.llmProvider === 'ollama'" class="form-control w-full">
            <div class="label"><span class="label-text text-xs">Base URL</span></div>
            <input
              v-model="form.llmBaseURL"
              type="url"
              class="input input-bordered input-sm w-full font-mono"
              placeholder="http://localhost:11434"
            />
          </label>
          <label class="form-control w-full">
            <div class="label"><span class="label-text text-xs">模型</span></div>
            <input
              v-model="form.llmModel"
              type="text"
              class="input input-bordered input-sm w-full font-mono"
              placeholder="qwen3:8b"
            />
          </label>
        </template>
      </div>
    </section>

    <!-- Save action -->
    <section>
      <div class="flex items-center gap-3">
        <button
          type="button"
          class="btn btn-primary btn-sm gap-1.5"
          :disabled="saving || !selectedCorpId"
          @click="handleSave"
        >
          <Loader2 v-if="saving" class="w-4 h-4 animate-spin" />
          <Database v-else class="w-4 h-4" />
          保存配置
        </button>
        <div v-if="saveOk" class="text-xs text-success flex items-center gap-1">
          <CheckCircle2 class="w-3.5 h-3.5" />
          LadyM 配置已保存并热切换
        </div>
        <div v-if="saveError" class="text-xs text-error flex items-center gap-1">
          <AlertTriangle class="w-3.5 h-3.5" />
          {{ saveError }}
        </div>
      </div>
      <div class="text-xs text-base-content/40 mt-2">
        保存即覆盖 corp 当前 memory_engine 配置并触发运行时引擎重建（热切换）。初始化失败会直接报错（fail-fast，不降级）。
      </div>
    </section>

    <!-- Reindex status -->
    <section v-if="reindexStatus || reindexError">
      <h3 class="text-xs font-semibold uppercase tracking-wider text-base-content/40 mb-3">索引历史记忆</h3>
      <div class="bg-base-200 rounded-xl p-4 flex flex-col gap-2">
        <template v-if="reindexStatus">
          <div class="flex items-center gap-2">
            <Loader2
              v-if="reindexStatus.status === 'running'"
              class="w-4 h-4 animate-spin text-primary"
            />
            <CheckCircle2
              v-else-if="reindexStatus.status === 'completed'"
              class="w-4 h-4 text-success"
            />
            <AlertTriangle
              v-else-if="reindexStatus.status === 'failed'"
              class="w-4 h-4 text-error"
            />
            <span class="text-sm font-medium">
              {{ reindexStatus.status }}
              <span class="text-base-content/50 ml-2">已索引 {{ reindexStatus.added }} 条</span>
            </span>
          </div>
          <div v-if="reindexStatus.status === 'running'" class="text-xs text-base-content/50">
            后台异步执行，每 1.5s 自动刷新进度…
          </div>
          <div v-if="reindexStatus.error" class="text-xs text-error">
            {{ reindexStatus.error }}
          </div>
        </template>
        <div v-if="reindexError" class="text-xs text-error">{{ reindexError }}</div>
      </div>
    </section>
  </div>
</template>
