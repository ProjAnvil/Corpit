<script setup lang="ts">
// TrustedZonesPanel — DSN_26 §10.2 L3 visualization.
//
// Displays the persistent, agent-scoped boundary directories (the L3 layer,
// stored in the sandbox_zones table). The component fetches its own data on
// mount via GET /agents/:id/trusted-zones and re-fetches after a successful
// remove (DELETE /agents/:id/trusted-zones/:zid), mirroring the SessionRulesPanel
// wiring pattern.
//
// agentID is required. When it is empty the panel shows a prompt to pick an
// agent (the parent PermissionBoundarySettings provides an agent selector).
import { ref, watch, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { listTrustedZones, removeTrustedZone } from '@/api/client'
import type { TrustedZone } from '@/types'
import { FolderLock, Trash2, Loader2 } from 'lucide-vue-next'

const props = defineProps<{
  /** Agent whose L3 zones to display. Empty = no agent selected yet. */
  agentId: string
}>()

const { t } = useI18n()

const zones = ref<TrustedZone[]>([])
const permLabels = ref<Record<string, string>>({})
const loading = ref(false)
const error = ref('')
const removingId = ref<string | null>(null)

async function load() {
  if (!props.agentId) {
    zones.value = []
    permLabels.value = {}
    return
  }
  loading.value = true
  error.value = ''
  try {
    const res = await listTrustedZones(props.agentId)
    zones.value = res.zones ?? []
    permLabels.value = res.permission_label ?? {}
  } catch (e) {
    error.value = e instanceof Error ? e.message : String(e)
    zones.value = []
    permLabels.value = {}
  } finally {
    loading.value = false
  }
}

async function removeZone(id: string) {
  if (!props.agentId) return
  removingId.value = id
  try {
    await removeTrustedZone(props.agentId, id)
    // Re-fetch so permissions_label and ordering stay consistent server-side.
    await load()
  } catch (e) {
    error.value = e instanceof Error ? e.message : String(e)
  } finally {
    removingId.value = null
  }
}

// Re-fetch whenever the selected agent changes (the parent drives the selector).
watch(() => props.agentId, () => { void load() })

onMounted(load)

defineExpose({ load })
</script>

<template>
  <section class="border border-base-300 rounded-xl p-4">
    <div class="flex items-center justify-between mb-1">
      <div class="flex items-center gap-2">
        <FolderLock class="w-4 h-4 text-success" />
        <h3 class="text-sm font-semibold">{{ t('permission.trustedZonesTitle') }}</h3>
      </div>
      <button
        v-if="!loading && agentId && zones.length > 0"
        class="btn btn-ghost btn-xs gap-1"
        :disabled="removingId !== null"
        @click="load"
      >
        <Loader2 v-if="removingId !== null" class="w-3 h-3 animate-spin" />
        {{ t('common.retry') }}
      </button>
    </div>
    <p class="text-xs text-base-content/50 mb-3">{{ t('permission.trustedZonesDesc') }}</p>

    <div v-if="!agentId" class="text-xs text-base-content/40 py-3 text-center">
      {{ t('permission.trustedZonesPickAgent') }}
    </div>

    <div v-else-if="loading" class="flex justify-center py-4">
      <Loader2 class="w-5 h-5 animate-spin text-base-content/30" />
    </div>

    <template v-else>
      <div v-if="error" class="text-xs text-error mb-2">{{ error }}</div>

      <div v-if="zones.length === 0 && !error" class="text-xs text-base-content/40 py-3 text-center">
        {{ t('permission.trustedZonesEmpty') }}
      </div>

      <ul v-else class="flex flex-col gap-1.5">
        <li
          v-for="z in zones"
          :key="z.id"
          class="flex items-center gap-2 px-2.5 py-1.5 rounded-lg bg-base-200/60"
        >
          <FolderLock class="w-3.5 h-3.5 shrink-0 text-success/70" />
          <div class="flex-1 min-w-0">
            <div class="font-mono text-xs truncate" :title="z.zone_path">{{ z.zone_path }}</div>
            <div v-if="z.description" class="text-[10px] text-base-content/40 truncate">{{ z.description }}</div>
          </div>
          <span class="badge badge-outline badge-xs font-mono">{{ permLabels[z.id] ?? '' }}</span>
          <span v-if="z.recursive" class="badge badge-ghost badge-xs">{{ t('permission.trustedZonesRecursive') }}</span>
          <button
            class="btn btn-ghost btn-xs btn-circle"
            :disabled="removingId === z.id"
            :title="t('permission.trustedZonesRemove')"
            @click="removeZone(z.id)"
          >
            <Loader2 v-if="removingId === z.id" class="w-3 h-3 animate-spin" />
            <Trash2 v-else class="w-3.5 h-3.5" />
          </button>
        </li>
      </ul>
    </template>
  </section>
</template>
