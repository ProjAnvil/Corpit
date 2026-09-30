<script setup lang="ts">
// Migrated verbatim from the pre-DSN_39 SkillsSettings.vue scan section,
// i18n-ized. Emits `scanned` so the parent can refresh the assembly library.
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { listExternalSkills, scanExternalSkills } from '@/api/client'
import type { ExternalSkill } from '@/types'
import { Check, FolderSearch, RefreshCw } from 'lucide-vue-next'

const emit = defineEmits<{ scanned: [] }>()

const { t } = useI18n()

const externalSkills = ref<ExternalSkill[]>([])
const loading = ref(false)
const scanning = ref(false)
const error = ref('')
const customPath = ref('')
const scanSuccess = ref(false)

async function loadSkills() {
  loading.value = true
  error.value = ''
  try {
    const res = await listExternalSkills()
    externalSkills.value = res.skills ?? []
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    loading.value = false
  }
}

async function handleScan() {
  scanning.value = true
  error.value = ''
  scanSuccess.value = false
  try {
    const res = await scanExternalSkills(customPath.value.trim() || undefined)
    externalSkills.value = res.skills ?? []
    scanSuccess.value = true
    emit('scanned')
    setTimeout(() => (scanSuccess.value = false), 2000)
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    scanning.value = false
  }
}

loadSkills()
</script>

<template>
  <div class="max-w-2xl flex flex-col gap-6">
    <section>
      <h3 class="text-xs font-semibold uppercase tracking-wider text-base-content/40 mb-3">
        {{ t('skills.scan.customPathLabel') }}
      </h3>
      <div class="bg-base-200 rounded-xl p-4 flex flex-col gap-3">
        <div class="text-xs text-base-content/50">{{ t('skills.scan.desc') }}</div>
        <div class="flex items-center gap-2">
          <input
            v-model="customPath"
            type="text"
            class="input input-bordered input-sm flex-1 text-xs"
            :placeholder="t('skills.scan.placeholder')"
          />
          <button
            class="btn btn-sm btn-primary gap-1.5"
            :disabled="scanning"
            data-testid="scan-button"
            @click="handleScan"
          >
            <RefreshCw v-if="!scanning" class="w-3.5 h-3.5" />
            <span v-if="scanning" class="loading loading-spinner loading-xs"></span>
            {{ t('skills.scan.button') }}
          </button>
        </div>
        <div v-if="scanSuccess" class="flex items-center gap-1.5 text-success text-xs">
          <Check class="w-3.5 h-3.5" />
          {{ t('skills.scan.done', { n: externalSkills.length }) }}
        </div>
        <div v-if="error" class="text-error text-xs">{{ error }}</div>
      </div>
    </section>

    <section>
      <h3 class="text-xs font-semibold uppercase tracking-wider text-base-content/40 mb-3">
        {{ t('skills.scan.title') }}
        <span v-if="externalSkills.length" class="text-base-content/20 ml-1">{{ externalSkills.length }}</span>
      </h3>
      <div v-if="loading" class="flex justify-center py-8">
        <span class="loading loading-spinner loading-md text-primary"></span>
      </div>
      <div v-else-if="externalSkills.length > 0" class="flex flex-col gap-2">
        <div
          v-for="sk in externalSkills"
          :key="sk.name"
          class="bg-base-200 rounded-xl p-4 flex items-start gap-3"
        >
          <div class="w-9 h-9 rounded-lg bg-secondary/15 text-secondary flex items-center justify-center shrink-0 mt-0.5">
            <FolderSearch class="w-4.5 h-4.5" />
          </div>
          <div class="flex-1 min-w-0">
            <div class="text-sm font-medium">{{ sk.name }}</div>
            <div class="text-xs text-base-content/40 mt-0.5">{{ sk.description || '—' }}</div>
          </div>
          <span class="badge badge-sm badge-outline shrink-0">{{ sk.source }}</span>
        </div>
      </div>
      <div v-else class="bg-base-200 rounded-xl p-6 text-center">
        <FolderSearch class="w-8 h-8 text-base-content/15 mx-auto mb-2" />
        <p class="text-sm text-base-content/30">{{ t('skills.scan.empty') }}</p>
        <p class="text-xs text-base-content/20 mt-1">{{ t('skills.scan.emptyHint') }}</p>
      </div>
    </section>
  </div>
</template>
