<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Scale, Loader2, CheckCircle2, AlertTriangle, Cpu, Zap, ChevronDown, Server, Cloud } from 'lucide-vue-next'
import {
  listCorps,
  getCorpDecisionEngine,
  updateCorpDecisionEngine,
  testCorpDecisionEngine,
} from '@/api/client'
import type { Corp, DecisionEngineConfig, DecisionEngineTestResp, SystemOneBackend } from '@/types'

const { t } = useI18n()

// ---------------------------------------------------------------------------
// Corp picker (mirrors MemorySettings)
// ---------------------------------------------------------------------------

const corps = ref<Corp[]>([])
const selectedCorpId = ref('')
const loading = ref(false)

// ---------------------------------------------------------------------------
// Form state
// ---------------------------------------------------------------------------

const form = reactive({
  engine: 'builtin' as 'builtin' | 'systemone',
  backend: 'ollama' as SystemOneBackend,
  baseURL: 'http://localhost:11434',
  model: 'tev1:0.8b',
  apiKey: '',
  mode: 'shadow' as 'active' | 'shadow',
  threshold: 0.6,
  timeoutSec: 8,
})

/** Whether the stored (encrypted) typesafe key exists — from the GET DTO. */
const apiKeyConfigured = ref(false)
const configError = ref('')
const saving = ref(false)
const savedFlash = ref(false)
const advancedOpen = ref(false)

// Test-connection state machine.
const testState = ref<'idle' | 'testing' | 'ok' | 'error'>('idle')
const testResult = ref<DecisionEngineTestResp | null>(null)

const isSystemOne = computed(() => form.engine === 'systemone')
const isTypesafe = computed(() => isSystemOne.value && form.backend === 'typesafe')

/** Save requires a usable typesafe key: inline-entered, or previously stored. */
const canSave = computed(() => {
  if (saving.value) return false
  if (!isTypesafe.value) return true
  return form.apiKey.trim() !== '' || apiKeyConfigured.value
})

// ---------------------------------------------------------------------------
// Load & save
// ---------------------------------------------------------------------------

function applyConfig(cfg: DecisionEngineConfig) {
  form.engine = cfg.type === 'systemone' ? 'systemone' : 'builtin'
  form.mode = cfg.mode === 'active' ? 'active' : 'shadow'
  if (typeof cfg.threshold === 'number' && cfg.threshold > 0) {
    form.threshold = cfg.threshold
  }
  apiKeyConfigured.value = false
  form.apiKey = ''
  if (cfg.systemone) {
    form.backend = cfg.systemone.backend === 'typesafe' ? 'typesafe' : 'ollama'
    form.baseURL = cfg.systemone.base_url
      || (form.backend === 'ollama' ? 'http://localhost:11434' : '')
    form.model = cfg.systemone.model || (form.backend === 'ollama' ? 'tev1:0.8b' : 'jev-latest')
    if (typeof cfg.systemone.timeout_sec === 'number' && cfg.systemone.timeout_sec > 0) {
      form.timeoutSec = cfg.systemone.timeout_sec
    }
    apiKeyConfigured.value = !!cfg.systemone.api_key_configured
  } else {
    form.backend = 'ollama'
    form.baseURL = 'http://localhost:11434'
    form.model = 'tev1:0.8b'
  }
}

async function loadCorpConfig(corpId: string) {
  if (!corpId) return
  configError.value = ''
  try {
    applyConfig(await getCorpDecisionEngine(corpId))
  } catch (err: unknown) {
    configError.value = err instanceof Error ? err.message : String(err)
  } finally {
    testState.value = 'idle'
    testResult.value = null
  }
}

function buildConfig(): DecisionEngineConfig {
  const cfg: DecisionEngineConfig = {
    type: form.engine,
    mode: form.mode,
    threshold: form.threshold,
  }
  if (form.engine === 'systemone') {
    cfg.systemone = {
      backend: form.backend,
      base_url: form.baseURL.trim(),
      model: form.model.trim(),
      timeout_sec: form.timeoutSec,
    }
    if (form.apiKey.trim() !== '') {
      cfg.systemone.api_key = form.apiKey.trim()
    }
  }
  return cfg
}

async function save() {
  if (!selectedCorpId.value) return
  saving.value = true
  savedFlash.value = false
  try {
    const cfg = await updateCorpDecisionEngine(selectedCorpId.value, buildConfig())
    applyConfig(cfg)
    savedFlash.value = true
    setTimeout(() => { savedFlash.value = false }, 3000)
  } catch (err: unknown) {
    configError.value = err instanceof Error ? err.message : String(err)
  } finally {
    saving.value = false
  }
}

async function runTest() {
  if (!selectedCorpId.value || form.engine !== 'systemone') return
  testState.value = 'testing'
  testResult.value = null
  try {
    const res = await testCorpDecisionEngine(selectedCorpId.value, buildConfig())
    testResult.value = res
    testState.value = res.ok ? 'ok' : 'error'
  } catch (err: unknown) {
    testResult.value = { ok: false, engine: 'systemone', error: err instanceof Error ? err.message : String(err) }
    testState.value = 'error'
  }
}

// ---------------------------------------------------------------------------
// Boot
// ---------------------------------------------------------------------------

onMounted(async () => {
  loading.value = true
  try {
    const res = await listCorps()
    corps.value = res.corps ?? []
    if (corps.value.length > 0) {
      selectedCorpId.value = corps.value[0]!.id
    }
  } catch (err: unknown) {
    configError.value = err instanceof Error ? err.message : String(err)
  } finally {
    loading.value = false
  }
})

watch(selectedCorpId, (id) => { if (id) loadCorpConfig(id) })
</script>

<template>
  <div class="max-w-2xl mx-auto px-4 py-6 space-y-6">
    <!-- Header -->
    <div class="flex items-start justify-between gap-4">
      <div>
        <h2 class="text-lg font-bold flex items-center gap-2">
          <Scale class="w-5 h-5" />
          {{ t('settings.decision') }}
        </h2>
        <p class="text-sm text-base-content/60 mt-1">{{ t('settings.decisionDesc') }}</p>
      </div>
      <span class="badge badge-ghost badge-sm whitespace-nowrap shrink-0 mt-1">
        {{ t('settings.decisionStage') }}
      </span>
    </div>

    <div v-if="loading" class="flex items-center gap-2 text-sm text-base-content/60">
      <Loader2 class="w-4 h-4 animate-spin" /> …
    </div>

    <template v-else>
      <div v-if="configError" class="alert alert-warning text-sm py-2">
        <AlertTriangle class="w-4 h-4 shrink-0" />
        <span>{{ configError }}</span>
      </div>

      <!-- Corp picker -->
      <div class="form-control">
        <label class="label py-1"><span class="label-text text-xs uppercase tracking-wider text-base-content/50">Corp</span></label>
        <select v-model="selectedCorpId" class="select select-bordered select-sm w-full">
          <option v-for="c in corps" :key="c.id" :value="c.id">{{ c.name }}</option>
        </select>
      </div>

      <!-- Status bar -->
      <div class="rounded-xl bg-base-200 border border-base-300 px-4 py-3 flex items-center gap-3" aria-live="polite">
        <component
          :is="isSystemOne ? Zap : Cpu"
          class="w-4 h-4"
          :class="isSystemOne ? 'text-warning' : 'text-success'"
        />
        <div class="text-sm">
          <span class="text-base-content/60">{{ t('settings.decisionCurrentEngine') }}:</span>
          <span class="font-semibold ml-1">
            {{ isSystemOne ? t('settings.decisionEngineSystemOne') : t('settings.decisionEngineBuiltin') }}
          </span>
          <span v-if="isSystemOne && form.mode === 'shadow'" class="badge badge-warning badge-xs ml-2">shadow</span>
        </div>
      </div>

      <!-- Engine cards -->
      <fieldset class="space-y-2">
        <legend class="text-xs uppercase tracking-wider text-base-content/50 mb-2">{{ t('settings.decision') }}</legend>

        <label
          class="flex items-start gap-3 rounded-xl border p-4 cursor-pointer transition-colors duration-150 focus-visible:outline focus-visible:outline-2 focus-visible:outline-primary"
          :class="form.engine === 'builtin'
            ? 'border-primary/30 bg-primary/5'
            : 'border-base-300 bg-base-100 hover:bg-base-200'"
        >
          <input v-model="form.engine" type="radio" value="builtin" class="radio radio-sm radio-primary mt-0.5" />
          <div class="min-w-0">
            <div class="flex items-center gap-2 flex-wrap">
              <span class="font-medium text-sm">{{ t('settings.decisionEngineBuiltin') }}</span>
              <span class="badge badge-primary badge-xs">{{ t('settings.decisionEngineBuiltinBadge') }}</span>
            </div>
            <p class="text-xs text-base-content/60 mt-0.5">{{ t('settings.decisionEngineBuiltinDesc') }}</p>
          </div>
        </label>

        <label
          class="flex items-start gap-3 rounded-xl border p-4 cursor-pointer transition-colors duration-150 focus-visible:outline focus-visible:outline-2 focus-visible:outline-primary"
          :class="isSystemOne
            ? 'border-primary/30 bg-primary/5'
            : 'border-base-300 bg-base-100 hover:bg-base-200'"
        >
          <input v-model="form.engine" type="radio" value="systemone" class="radio radio-sm radio-primary mt-0.5" />
          <div class="min-w-0 flex-1">
            <div class="flex items-center gap-2 flex-wrap">
              <span class="font-medium text-sm">{{ t('settings.decisionEngineSystemOne') }}</span>
              <span class="badge badge-secondary badge-xs">systemone</span>
              <span class="badge badge-warning badge-xs">{{ t('settings.decisionEngineCloudBadge') }}</span>
            </div>
            <p class="text-xs text-base-content/60 mt-0.5">{{ t('settings.decisionEngineSystemOneDesc') }}</p>

            <!-- SystemOne config (revealed on selection; values survive a
                 temporary switch back to builtin within the session). -->
            <div v-if="isSystemOne" class="mt-4 space-y-4" @click.stop>
              <!-- Backend -->
              <div class="space-y-2">
                <div class="text-xs uppercase tracking-wider text-base-content/50">{{ t('settings.decisionBackend') }}</div>
                <div class="grid grid-cols-2 gap-2">
                  <label class="flex items-center gap-2 rounded-lg border border-base-300 bg-base-100 px-3 py-2 cursor-pointer text-sm"
                    :class="form.backend === 'ollama' ? 'border-primary/30 bg-primary/5' : ''">
                    <input v-model="form.backend" type="radio" value="ollama" class="radio radio-xs radio-primary" />
                    <Server class="w-3.5 h-3.5 shrink-0" />
                    {{ t('settings.decisionBackendOllama') }}
                  </label>
                  <label class="flex items-center gap-2 rounded-lg border border-base-300 bg-base-100 px-3 py-2 cursor-pointer text-sm"
                    :class="form.backend === 'typesafe' ? 'border-primary/30 bg-primary/5' : ''">
                    <input v-model="form.backend" type="radio" value="typesafe" class="radio radio-xs radio-primary" />
                    <Cloud class="w-3.5 h-3.5 shrink-0" />
                    {{ t('settings.decisionBackendTypesafe') }}
                  </label>
                </div>
              </div>

              <!-- Connection fields -->
              <div class="space-y-3">
                <div class="form-control">
                  <label class="label py-1"><span class="label-text text-sm">{{ t('settings.decisionBaseUrl') }}</span></label>
                  <input v-model="form.baseURL" type="url" class="input input-bordered input-sm w-full"
                    :placeholder="form.backend === 'ollama' ? 'http://localhost:11434' : 'https://api.typesafe…'" />
                  <div v-if="form.backend === 'ollama'" class="label">
                    <span class="label-text-alt text-base-content/50">{{ t('settings.decisionOllamaHint') }}</span>
                  </div>
                </div>
                <div class="form-control">
                  <label class="label py-1"><span class="label-text text-sm">{{ t('settings.decisionModel') }}</span></label>
                  <input v-model="form.model" type="text" class="input input-bordered input-sm w-full"
                    :placeholder="form.backend === 'ollama' ? 'tev1:0.8b' : 'jev-latest'" />
                </div>
                <div v-if="form.backend === 'typesafe'" class="form-control">
                  <label class="label py-1"><span class="label-text text-sm">{{ t('settings.decisionApiKey') }}</span></label>
                  <input v-model="form.apiKey" type="password" autocomplete="new-password"
                    class="input input-bordered input-sm w-full" />
                  <div class="label">
                    <span class="label-text-alt text-base-content/50">
                      {{ apiKeyConfigured ? t('settings.decisionApiKeyKeep') : '' }}
                    </span>
                  </div>
                </div>
              </div>

              <!-- Run mode -->
              <div class="space-y-2">
                <div class="text-xs uppercase tracking-wider text-base-content/50">{{ t('settings.decisionMode') }}</div>
                <div class="grid grid-cols-2 gap-2">
                  <label class="flex items-center gap-2 rounded-lg border border-base-300 bg-base-100 px-3 py-2 cursor-pointer text-sm"
                    :class="form.mode === 'shadow' ? 'border-primary/30 bg-primary/5' : ''">
                    <input v-model="form.mode" type="radio" value="shadow" class="radio radio-xs radio-primary" />
                    {{ t('settings.decisionModeShadow') }}
                  </label>
                  <label class="flex items-center gap-2 rounded-lg border border-base-300 bg-base-100 px-3 py-2 cursor-pointer text-sm"
                    :class="form.mode === 'active' ? 'border-primary/30 bg-primary/5' : ''">
                    <input v-model="form.mode" type="radio" value="active" class="radio radio-xs radio-primary" />
                    {{ t('settings.decisionModeActive') }}
                  </label>
                </div>
              </div>

              <!-- Advanced -->
              <div class="rounded-lg border border-base-300">
                <button type="button"
                  class="flex w-full items-center justify-between px-3 py-2 text-sm text-base-content/70"
                  @click="advancedOpen = !advancedOpen">
                  <span>{{ t('settings.decisionAdvanced') }}</span>
                  <ChevronDown class="w-4 h-4 transition-transform" :class="advancedOpen ? 'rotate-180' : ''" />
                </button>
                <div v-if="advancedOpen" class="px-3 pb-3 space-y-3">
                  <div class="form-control">
                    <label class="label py-1">
                      <span class="label-text text-sm">{{ t('settings.decisionThreshold') }}</span>
                      <span class="label-text-alt font-mono">{{ form.threshold.toFixed(2) }}</span>
                    </label>
                    <input v-model.number="form.threshold" type="range" min="0.1" max="0.9" step="0.05"
                      class="range range-primary range-xs" />
                    <div class="label">
                      <span class="label-text-alt text-base-content/50">{{ t('settings.decisionThresholdHint') }}</span>
                    </div>
                  </div>
                  <div class="form-control">
                    <label class="label py-1"><span class="label-text text-sm">{{ t('settings.decisionTimeout') }}</span></label>
                    <input v-model.number="form.timeoutSec" type="number" min="1" max="60"
                      class="input input-bordered input-sm w-24" />
                  </div>
                </div>
              </div>
            </div>
          </div>
        </label>
      </fieldset>

      <!-- Test connection -->
      <div v-if="isSystemOne" class="flex items-center gap-3 flex-wrap">
        <button type="button" class="btn btn-outline btn-sm" :disabled="testState === 'testing'" @click="runTest">
          <Loader2 v-if="testState === 'testing'" class="w-4 h-4 animate-spin" />
          {{ testState === 'testing' ? t('settings.decisionTesting') : t('settings.decisionTest') }}
        </button>
        <div v-if="testState === 'ok' && testResult" class="flex items-center gap-1 text-sm text-success" aria-live="polite">
          <CheckCircle2 class="w-4 h-4" />
          {{ t('settings.decisionTestOk') }} · {{ testResult.latency_ms }}ms · p={{ testResult.probability?.toFixed(2) }}
        </div>
        <div v-else-if="testState === 'error' && testResult" class="flex items-center gap-1 text-sm text-error" aria-live="polite">
          <AlertTriangle class="w-4 h-4" />
          {{ t('settings.decisionTestFailed') }}: {{ testResult.error }}
        </div>
      </div>

      <!-- Save -->
      <div class="flex items-center gap-3">
        <button type="button" class="btn btn-primary btn-sm" :disabled="!canSave" @click="save">
          <Loader2 v-if="saving" class="w-4 h-4 animate-spin" />
          {{ t('settings.decisionSave') }}
        </button>
        <div v-if="savedFlash" class="text-sm text-success flex items-center gap-1">
          <CheckCircle2 class="w-4 h-4" /> {{ t('settings.decisionSaved') }}
        </div>
        <div v-else-if="!canSave && isTypesafe" class="text-xs text-base-content/50">
          {{ t('settings.decisionSaveNeedKey') }}
        </div>
      </div>
    </template>
  </div>
</template>
