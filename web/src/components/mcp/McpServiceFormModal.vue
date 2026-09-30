<script setup lang="ts">
/**
 * Create/edit MCP service form modal (DSN_40 appendix §2/§3). Secrets are
 * write-only: configured env/headers render as chips with no value echo;
 * a new value replaces the stored one, empty keeps it (backend merge
 * semantics). Dirty forms confirm before discard.
 */
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { X } from 'lucide-vue-next'
import type { McpService, McpServicePayload, McpTransport } from '@/types'

const props = defineProps<{
  open: boolean
  initial?: McpService | null
  submitting: boolean
  serverError?: string
}>()

const emit = defineEmits<{
  submit: [payload: McpServicePayload]
  cancel: []
}>()

const { t } = useI18n()

const name = ref('')
const transport = ref<McpTransport>('stdio')
const command = ref('')
const argsText = ref('')
const url = ref('')
const envRows = ref<{ key: string; value: string }[]>([])
const headerRows = ref<{ key: string; value: string }[]>([])
const editing = computed(() => !!props.initial)

// Configured secret keys (edit mode) — value never leaves the backend.
const configuredEnvKeys = ref<string[]>([])
const configuredHeaderKeys = ref<string[]>([])
const removedEnv = ref<string[]>([])
const removedHeaders = ref<string[]>([])
const showDiscard = ref(false)
const touched = ref(false)

function resetForm() {
  name.value = props.initial?.name ?? ''
  transport.value = props.initial?.transport ?? 'stdio'
  command.value = props.initial?.command ?? ''
  argsText.value = (props.initial?.args ?? []).join('\n')
  url.value = props.initial?.url ?? ''
  envRows.value = []
  headerRows.value = []
  configuredEnvKeys.value = []
  configuredHeaderKeys.value = []
  removedEnv.value = []
  removedHeaders.value = []
  showDiscard.value = false
  touched.value = false
}

watch(() => props.open, (open) => {
  if (open) resetForm()
})

function markDirty() {
  touched.value = true
}

function removeConfigured(kind: 'env' | 'headers', key: string) {
  markDirty()
  if (kind === 'env') {
    configuredEnvKeys.value = configuredEnvKeys.value.filter((k) => k !== key)
    removedEnv.value.push(key)
  } else {
    configuredHeaderKeys.value = configuredHeaderKeys.value.filter((k) => k !== key)
    removedHeaders.value.push(key)
  }
}

function addRow(kind: 'env' | 'headers') {
  markDirty()
  const row = { key: '', value: '' }
  if (kind === 'env') envRows.value = [...envRows.value, row]
  else headerRows.value = [...headerRows.value, row]
}

const urlValid = computed(() => {
  if (transport.value === 'stdio') return true
  try {
    const u = new URL(url.value)
    return (u.protocol === 'http:' || u.protocol === 'https:') && u.host !== '' && u.username === ''
  } catch {
    return false
  }
})

const valid = computed(() => {
  if (!/^[a-z0-9][a-z0-9-]*$/.test(name.value) || name.value.length > 64) return false
  if (transport.value === 'stdio') return command.value.trim() !== ''
  return urlValid.value
})

function dupKey(kind: 'env' | 'headers', key: string): boolean {
  const rows = kind === 'env' ? envRows.value : headerRows.value
  const configured = kind === 'env' ? configuredEnvKeys.value : configuredHeaderKeys.value
  const seen = rows.filter((r) => r.key === key).length
  return key !== '' && (seen > 1 || (configured.includes(key) && seen > 0 && !rows.find(r => r.key === key)?.value))
}

function collectMap(rows: { key: string; value: string }[]): Record<string, string> | undefined {
  const out: Record<string, string> = {}
  let any = false
  for (const r of rows) {
    if (r.key.trim() && r.value) {
      out[r.key.trim()] = r.value
      any = true
    }
  }
  return any ? out : undefined
}

function submit() {
  if (!valid.value || props.submitting) return
  const payload: McpServicePayload = { transport: transport.value }
  if (!editing.value) payload.name = name.value
  if (transport.value === 'stdio') {
    payload.command = command.value.trim()
    payload.args = argsText.value.split('\n').map((s) => s.trim()).filter(Boolean)
    const env = collectMap(envRows.value)
    if (env) payload.env = env
  } else {
    payload.url = url.value.trim()
    const headers = collectMap(headerRows.value)
    if (headers) payload.headers = headers
  }
  if (removedEnv.value.length) payload.remove_env = removedEnv.value
  if (removedHeaders.value.length) payload.remove_headers = removedHeaders.value
  emit('submit', payload)
}

function requestClose() {
  if (touched.value) {
    showDiscard.value = true
    return
  }
  emit('cancel')
}
</script>

<template>
  <div v-if="open" class="modal modal-open" @keydown.esc="requestClose">
    <div class="modal-box max-w-lg bg-base-100" @click.stop>
      <div class="flex items-center justify-between mb-4">
        <h3 class="font-bold">
          {{ editing ? t('mcp.service.formTitleEdit') : t('mcp.service.formTitleNew') }}
        </h3>
        <button class="btn btn-ghost btn-xs btn-square" :aria-label="t('mcp.service.cancel')" @click="requestClose">
          <X class="w-4 h-4" />
        </button>
      </div>

      <div v-if="serverError" class="alert alert-error text-xs mb-3">{{ serverError }}</div>

      <div class="space-y-4">
        <div>
          <label class="text-xs text-base-content/50 mb-1 block">{{ t('mcp.service.nameLabel') }}</label>
          <input
            v-model="name"
            type="text"
            class="input input-bordered input-sm w-full font-mono text-xs"
            :placeholder="t('mcp.service.namePlaceholder')"
            :disabled="editing"
            data-testid="mcp-form-name"
            @input="markDirty"
          />
        </div>

        <fieldset>
          <legend class="text-xs text-base-content/50 mb-1.5">{{ t('mcp.service.transportLabel') }}</legend>
          <div class="grid grid-cols-3 gap-2">
            <label
              v-for="opt in (['stdio', 'http', 'sse'] as McpTransport[])"
              :key="opt"
              class="flex flex-col items-center gap-0.5 px-2 py-2 rounded-lg border cursor-pointer transition-colors"
              :class="transport === opt ? 'border-primary bg-primary/10' : 'border-base-300 hover:bg-base-300'"
            >
              <input v-model="transport" type="radio" :value="opt" class="radio radio-primary radio-xs" @change="markDirty" />
              <span class="text-xs font-medium">{{ t(`mcp.service.transport${opt === 'stdio' ? 'Stdio' : opt === 'http' ? 'Http' : 'Sse'}`) }}</span>
              <span class="text-[10px] text-base-content/40">{{ t(`mcp.service.transport${opt === 'stdio' ? 'Stdio' : opt === 'http' ? 'Http' : 'Sse'}Hint`) }}</span>
            </label>
          </div>
        </fieldset>

        <template v-if="transport === 'stdio'">
          <div>
            <label class="text-xs text-base-content/50 mb-1 block">{{ t('mcp.service.commandLabel') }}</label>
            <input
              v-model="command"
              type="text"
              class="input input-bordered input-sm w-full font-mono text-xs"
              :placeholder="t('mcp.service.commandPlaceholder')"
              data-testid="mcp-form-command"
              @input="markDirty"
            />
          </div>
          <div>
            <label class="text-xs text-base-content/50 mb-1 block">{{ t('mcp.service.argsLabel') }}</label>
            <textarea
              v-model="argsText"
              class="textarea textarea-bordered w-full font-mono text-xs"
              rows="2"
              :placeholder="'--read-only'"
              data-testid="mcp-form-args"
              @input="markDirty"
            ></textarea>
            <div class="text-[10px] text-base-content/30 mt-0.5">{{ t('mcp.service.argsHint') }}</div>
          </div>
          <div>
            <label class="text-xs text-base-content/50 mb-1 block">{{ t('mcp.service.envLabel') }}</label>
            <div v-if="configuredEnvKeys.length" class="flex flex-wrap gap-1 mb-1.5">
              <span
                v-for="k in configuredEnvKeys"
                :key="k"
                class="badge badge-sm badge-outline gap-1"
              >
                {{ k }}
                <button
                  class="text-base-content/40 hover:text-error"
                  :aria-label="`${t('mcp.service.envLabel')} ${k}`"
                  @click="removeConfigured('env', k)"
                >✕</button>
              </span>
              <span class="text-[10px] text-base-content/30 self-center">{{ t('mcp.service.headerKeepHint') }}</span>
            </div>
            <div v-for="(row, i) in envRows" :key="'env'+i" class="flex gap-1.5 mb-1.5">
              <input v-model="row.key" type="text" class="input input-bordered input-xs font-mono w-1/3" :placeholder="t('mcp.service.envKeyPlaceholder')" @input="markDirty" />
              <input v-model="row.value" type="password" class="input input-bordered input-xs font-mono flex-1" :placeholder="t('mcp.service.envValuePlaceholder')" @input="markDirty" />
              <span v-if="dupKey('env', row.key)" class="text-error text-[10px] self-center">{{ t('mcp.service.headerDupKey') }}</span>
              <button class="btn btn-ghost btn-xs btn-square" :aria-label="t('mcp.service.envLabel')" @click="envRows.splice(i, 1); markDirty()">✕</button>
            </div>
            <button class="btn btn-ghost btn-xs text-secondary" @click="addRow('env')">+ {{ t('mcp.service.envAdd') }}</button>
          </div>
        </template>

        <template v-else>
          <div>
            <label class="text-xs text-base-content/50 mb-1 block">{{ t('mcp.service.urlLabel') }}</label>
            <input
              v-model="url"
              type="text"
              class="input input-bordered input-sm w-full font-mono text-xs"
              :placeholder="'https://mcp.example.com/mcp'"
              data-testid="mcp-form-url"
              @input="markDirty"
            />
            <div v-if="url && !urlValid" class="text-[10px] text-error mt-0.5">{{ t('mcp.service.urlInvalid') }}</div>
          </div>
          <div>
            <label class="text-xs text-base-content/50 mb-1 block">{{ t('mcp.service.headersLabel') }}</label>
            <div v-if="configuredHeaderKeys.length" class="flex flex-wrap gap-1 mb-1.5">
              <span
                v-for="k in configuredHeaderKeys"
                :key="k"
                class="badge badge-sm badge-outline gap-1"
              >
                {{ k }}
                <button
                  class="text-base-content/40 hover:text-error"
                  :aria-label="`${t('mcp.service.headersLabel')} ${k}`"
                  @click="removeConfigured('headers', k)"
                >✕</button>
              </span>
              <span class="text-[10px] text-base-content/30 self-center">{{ t('mcp.service.headerKeepHint') }}</span>
            </div>
            <div v-for="(row, i) in headerRows" :key="'h'+i" class="flex gap-1.5 mb-1.5">
              <input v-model="row.key" type="text" class="input input-bordered input-xs font-mono w-1/3" :placeholder="t('mcp.service.headerKeyPlaceholder')" @input="markDirty" />
              <input v-model="row.value" type="password" class="input input-bordered input-xs font-mono flex-1" :placeholder="t('mcp.service.headerValuePlaceholder')" @input="markDirty" />
              <span v-if="dupKey('headers', row.key)" class="text-error text-[10px] self-center">{{ t('mcp.service.headerDupKey') }}</span>
              <button class="btn btn-ghost btn-xs btn-square" :aria-label="t('mcp.service.headersLabel')" @click="headerRows.splice(i, 1); markDirty()">✕</button>
            </div>
            <button class="btn btn-ghost btn-xs text-secondary" @click="addRow('headers')">+ {{ t('mcp.service.headersAdd') }}</button>
          </div>
        </template>

        <p class="text-[10px] text-base-content/30">{{ t('mcp.service.testNote') }}</p>
      </div>

      <div class="modal-action">
        <button class="btn btn-ghost btn-sm" @click="requestClose">{{ t('mcp.service.cancel') }}</button>
        <button
          class="btn btn-primary btn-sm"
          :disabled="!valid || submitting"
          data-testid="mcp-form-save"
          @click="submit"
        >
          <span v-if="submitting" class="loading loading-spinner loading-xs" />
          {{ t('mcp.service.save') }}
        </button>
      </div>

      <!-- Discard confirmation (dirty close) -->
      <div v-if="showDiscard" class="modal modal-open" style="background: rgba(0,0,0,0.3)" @click.self="showDiscard = false">
        <div class="modal-box max-w-sm bg-base-100" @click.stop>
          <h4 class="font-bold text-sm mb-2">{{ t('mcp.service.discardTitle') }}</h4>
          <p class="text-xs text-base-content/60">{{ t('mcp.service.discardBody') }}</p>
          <div class="modal-action">
            <button class="btn btn-ghost btn-sm" @click="showDiscard = false">继续编辑</button>
            <button class="btn btn-error btn-sm" data-testid="mcp-form-discard" @click="emit('cancel')">{{ t('mcp.service.discardTitle') }}</button>
          </div>
        </div>
      </div>
    </div>
  </div>
</template>
