<script setup lang="ts">
import { computed, onMounted, onUnmounted, reactive, ref } from 'vue'
import { Database, Loader2, Search, Sparkles, AlertTriangle, CheckCircle2 } from 'lucide-vue-next'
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
  MemoryEngineType,
  EmbeddingProvider,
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
// The backend always returns a concrete engine type (legacy corps →
// `{"type":"fts5"}`), so we can bind directly without special-casing "no
// config". Missing optional fields fall back to the form defaults.
// ---------------------------------------------------------------------------

const configLoading = ref(false)
const configError = ref('')

/** applyConfig populates the form from a fetched EngineConfig. */
function applyConfig(cfg: MemoryEngineConfig) {
  // Engine type — fall back to FTS5 when missing (defensive; backend already
  // guarantees a concrete type but this keeps the form robust to malformed
  // payloads).
  form.engineType = (cfg.type || 'fts5') as MemoryEngineType

  // Chromem options — only the fields the user previously saved are present.
  // For fields the user never set (empty in the persisted config), we leave
  // the form's current default so the UI shows a sensible value rather than
  // a blank input.
  const co = cfg.chromem_options
  if (co) {
    if (co.embedding_provider) {
      form.embeddingProvider = co.embedding_provider as EmbeddingProvider
    }
    if (typeof co.embedding_base_url === 'string' && co.embedding_base_url) {
      form.embeddingBaseURL = co.embedding_base_url
    }
    if (typeof co.embedding_model === 'string') {
      form.embeddingModel = co.embedding_model
    }
    if (co.distance_func) {
      form.distanceFunc = co.distance_func
    }
    if (typeof co.collection_name === 'string') {
      form.collectionName = co.collection_name
    }
  }

  // Hybrid weights — only override when both are present (RRF uses both
  // together). A single missing weight would produce an unbalanced fusion,
  // so we keep the form default rather than partially applying.
  const ho = cfg.hybrid_options
  if (ho && typeof ho.fts5_weight === 'number' && typeof ho.vector_weight === 'number') {
    form.fts5Weight = ho.fts5_weight
    form.vectorWeight = ho.vector_weight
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
// Default to FTS5 + Ollama so the UI matches the "local-first" deployment
// shape. Backend semantics are "empty = default", so we only transmit fields
// when they diverge from the factory fallback.
// ---------------------------------------------------------------------------

const form = reactive({
  engineType: 'fts5' as MemoryEngineType,
  // Embedding config (chromem/hybrid only)
  embeddingProvider: 'ollama' as EmbeddingProvider,
  embeddingBaseURL: 'http://localhost:11434',
  embeddingModel: '',
  embeddingAPIKey: '',
  // Advanced (optional)
  collectionName: '',
  distanceFunc: '' as '' | 'cosine' | 'euclidean' | 'dot',
  // Hybrid weights
  fts5Weight: 0.3,
  vectorWeight: 0.7,
})

const showEmbeddingConfig = computed(
  () => form.engineType === 'chromem' || form.engineType === 'hybrid',
)
const showHybridWeights = computed(() => form.engineType === 'hybrid')
// OpenAI baseURL is intentionally disabled — see factory.go:265
// (`_ = resolvedBaseURL`); until that ships we surface the limitation
// instead of silently accepting a value the backend will ignore.
const openAIBaseURLDisabled = computed(() => form.embeddingProvider === 'openai')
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
  // OpenAI baseURL is intentionally disabled in the UI (factory.go does not
  // wire a custom baseURL for OpenAI yet). For probing we still need a
  // value, so fall back to the official endpoint.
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
      provider: form.embeddingProvider,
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
function onProviderChange() {
  probedModels.value = []
  probeError.value = ''
  form.embeddingModel = ''
  if (form.embeddingProvider === 'ollama') {
    // Ollama: default to the local daemon if the user has not customized.
    if (
      form.embeddingBaseURL === '' ||
      form.embeddingBaseURL === 'https://api.openai.com'
    ) {
      form.embeddingBaseURL = 'http://localhost:11434'
    }
  }
  // OpenAI: leave the field as-is — it is disabled and the value is only
  // used to populate the placeholder display.
}

// ---------------------------------------------------------------------------
// Save → PATCH memory-engine
// ---------------------------------------------------------------------------

const saving = ref(false)
const saveError = ref('')
const saveOk = ref(false)
const lastEngineType = ref<string>('')

function buildEngineConfig() {
  // Always include `type` so the PATCH is unambiguous; omit empty optional
  // fields so the backend falls back to factory defaults.
  const config: Record<string, unknown> = { type: form.engineType }

  if (showEmbeddingConfig.value) {
    const chromem: Record<string, unknown> = {
      embedding_provider: form.embeddingProvider,
    }
    if (form.embeddingBaseURL && form.embeddingProvider === 'ollama') {
      chromem.embedding_base_url = form.embeddingBaseURL
    }
    if (form.embeddingModel) {
      chromem.embedding_model = form.embeddingModel
    }
    if (form.distanceFunc) {
      chromem.distance_func = form.distanceFunc
    }
    if (form.collectionName) {
      chromem.collection_name = form.collectionName
    }
    config.chromem_options = chromem
  }

  if (showHybridWeights.value) {
    config.hybrid_options = {
      fts5_weight: form.fts5Weight,
      vector_weight: form.vectorWeight,
    }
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
    const res = await updateCorpMemoryEngine(
      selectedCorpId.value,
      buildEngineConfig(),
    )
    lastEngineType.value = res.engine_type
    saveOk.value = true
    // After switching to chromem/hybrid, prompt for reindex so historical
    // memories can be retroactively embedded.
    if (
      (res.engine_type === 'chromem' || res.engine_type === 'hybrid') &&
      confirm('引擎已切换。是否立即索引历史记忆？后台异步执行，可在此页查看进度。')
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
  lastEngineType.value = ''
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
        选择公司的记忆存储引擎，支持 FTS5 关键词检索 / Chromem 语义检索 / Hybrid 混合检索
      </p>
    </div>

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

    <!-- Engine type -->
    <section>
      <h3 class="text-xs font-semibold uppercase tracking-wider text-base-content/40 mb-3">引擎类型</h3>
      <div class="flex flex-col gap-2">
        <!-- FTS5 -->
        <label
          class="flex items-start gap-4 p-4 rounded-xl cursor-pointer transition-colors border"
          :class="form.engineType === 'fts5'
            ? 'bg-primary/5 border-primary/30'
            : 'bg-base-200 border-base-300 hover:bg-base-300'"
        >
          <input
            v-model="form.engineType"
            type="radio"
            name="engine-type"
            class="radio radio-primary mt-0.5"
            value="fts5"
          />
          <div class="flex-1">
            <div class="flex items-center gap-2">
              <Search class="w-4 h-4 text-primary" />
              <span class="text-sm font-semibold">FTS5</span>
              <span class="badge badge-xs badge-primary">默认</span>
            </div>
            <p class="text-xs text-base-content/50 mt-1">
              SQLite 全文检索，关键词匹配，零依赖，速度最快。适合不需要语义理解的小型 corp。
            </p>
          </div>
        </label>

        <!-- Chromem -->
        <label
          class="flex items-start gap-4 p-4 rounded-xl cursor-pointer transition-colors border"
          :class="form.engineType === 'chromem'
            ? 'bg-primary/5 border-primary/30'
            : 'bg-base-200 border-base-300 hover:bg-base-300'"
        >
          <input
            v-model="form.engineType"
            type="radio"
            name="engine-type"
            class="radio radio-primary mt-0.5"
            value="chromem"
          />
          <div class="flex-1">
            <div class="flex items-center gap-2">
              <Sparkles class="w-4 h-4 text-primary" />
              <span class="text-sm font-semibold">Chromem</span>
              <span class="badge badge-xs badge-secondary">语义检索</span>
            </div>
            <p class="text-xs text-base-content/50 mt-1">
              基于 chromem-go 的向量检索，按语义相似度召回。需配置 Embedding provider。
            </p>
          </div>
        </label>

        <!-- Hybrid -->
        <label
          class="flex items-start gap-4 p-4 rounded-xl cursor-pointer transition-colors border"
          :class="form.engineType === 'hybrid'
            ? 'bg-primary/5 border-primary/30'
            : 'bg-base-200 border-base-300 hover:bg-base-300'"
        >
          <input
            v-model="form.engineType"
            type="radio"
            name="engine-type"
            class="radio radio-primary mt-0.5"
            value="hybrid"
          />
          <div class="flex-1">
            <div class="flex items-center gap-2">
              <Sparkles class="w-4 h-4 text-primary" />
              <span class="text-sm font-semibold">Hybrid</span>
              <span class="badge badge-xs badge-accent">混合</span>
            </div>
            <p class="text-xs text-base-content/50 mt-1">
              FTS5 + Chromem 通过 Reciprocal Rank Fusion 融合，兼顾关键词命中与语义召回。
            </p>
          </div>
        </label>
      </div>
    </section>

    <!-- Embedding config -->
    <section v-if="showEmbeddingConfig">
      <h3 class="text-xs font-semibold uppercase tracking-wider text-base-content/40 mb-3">Embedding 配置</h3>
      <div class="bg-base-200 rounded-xl p-4 flex flex-col gap-4">
        <!-- Provider radio -->
        <div class="flex flex-col gap-2">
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
              @change="onProviderChange"
            />
            <div class="flex-1">
              <div class="text-sm font-medium">Ollama <span class="badge badge-xs badge-primary ml-1">推荐</span></div>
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
              @change="onProviderChange"
            />
            <div class="flex-1">
              <div class="text-sm font-medium">OpenAI</div>
              <div class="text-xs text-base-content/50">云端 Embedding，复用 OpenAI provider 配置的 API Key</div>
            </div>
          </label>
        </div>

        <!-- Base URL -->
        <label class="form-control w-full">
          <div class="label">
            <span class="label-text text-xs">Base URL</span>
            <span v-if="openAIBaseURLDisabled" class="label-text-alt text-xs text-base-content/40">
              暂仅支持官方端点
            </span>
          </div>
          <input
            v-model="form.embeddingBaseURL"
            type="url"
            class="input input-bordered input-sm w-full font-mono"
            :placeholder="form.embeddingProvider === 'ollama' ? 'http://localhost:11434' : 'https://api.openai.com'"
            :disabled="openAIBaseURLDisabled"
          />
          <div v-if="openAIBaseURLDisabled" class="label-text-alt text-xs text-warning mt-1 flex items-center gap-1">
            <AlertTriangle class="w-3 h-3" />
            后端 OpenAI 自定义 baseURL 尚未接线，固定走官方端点
          </div>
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

        <!-- Advanced options -->
        <details class="collapse collapse-arrow bg-base-100 rounded-lg">
          <summary class="collapse-title text-xs font-medium py-2 min-h-0">高级选项</summary>
          <div class="collapse-content flex flex-col gap-3">
            <label class="form-control w-full">
              <div class="label">
                <span class="label-text text-xs">Collection 名称</span>
                <span class="label-text-alt text-xs text-base-content/40">留空 = 自动管理</span>
              </div>
              <input
                v-model="form.collectionName"
                type="text"
                class="input input-bordered input-sm w-full font-mono"
                placeholder="memories"
              />
              <div class="label-text-alt text-xs text-warning mt-1 flex items-center gap-1">
                <AlertTriangle class="w-3 h-3" />
                填了固定名称后切换 model 会导致维度不兼容，自负责任
              </div>
            </label>
            <label class="form-control w-full">
              <div class="label"><span class="label-text text-xs">距离函数</span></div>
              <select v-model="form.distanceFunc" class="select select-bordered select-sm w-full">
                <option value="">默认 (cosine)</option>
                <option value="cosine">cosine</option>
                <option value="euclidean">euclidean</option>
                <option value="dot">dot</option>
              </select>
            </label>
          </div>
        </details>
      </div>
    </section>

    <!-- Hybrid weights -->
    <section v-if="showHybridWeights">
      <h3 class="text-xs font-semibold uppercase tracking-wider text-base-content/40 mb-3">Hybrid 权重</h3>
      <div class="bg-base-200 rounded-xl p-4 flex flex-col gap-4">
        <label class="form-control w-full">
          <div class="label flex items-center justify-between">
            <span class="label-text text-xs">FTS5 权重</span>
            <span class="label-text-alt text-xs font-mono">{{ form.fts5Weight.toFixed(2) }}</span>
          </div>
          <input
            v-model.number="form.fts5Weight"
            type="range"
            min="0"
            max="1"
            step="0.05"
            class="range range-primary range-xs"
          />
        </label>
        <label class="form-control w-full">
          <div class="label flex items-center justify-between">
            <span class="label-text text-xs">Vector 权重</span>
            <span class="label-text-alt text-xs font-mono">{{ form.vectorWeight.toFixed(2) }}</span>
          </div>
          <input
            v-model.number="form.vectorWeight"
            type="range"
            min="0"
            max="1"
            step="0.05"
            class="range range-secondary range-xs"
          />
        </label>
        <div class="text-xs text-base-content/50">
          Reciprocal Rank Fusion 融合权重。默认 0.3 / 0.7 偏向语义召回。
        </div>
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
        <div v-if="saveOk && lastEngineType" class="text-xs text-success flex items-center gap-1">
          <CheckCircle2 class="w-3.5 h-3.5" />
          引擎已切换为 {{ lastEngineType }}
        </div>
        <div v-if="saveError" class="text-xs text-error flex items-center gap-1">
          <AlertTriangle class="w-3.5 h-3.5" />
          {{ saveError }}
        </div>
      </div>
      <div class="text-xs text-base-content/40 mt-2">
        保存即覆盖 corp 当前 memory_engine 配置并触发运行时引擎重建（热切换）。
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
