<script setup lang="ts">
// TrustedZonesPanel — DSN_26 §10.2 L3 visualization.
//
// Displays the persistent, agent-scoped boundary directories (the L3 layer,
// stored in the sandbox_zones table). As of I8 there is no dedicated HTTP
// endpoint for TrustedZones, so this component is prop-driven: the parent
// supplies the zone list and handles the remove action. When a TrustedZone
// endpoint lands, the parent can wire it to fetch/remove directly.
//
// The component gracefully shows an empty state when no zones are supplied.
import { useI18n } from 'vue-i18n'
import type { TrustedZone } from '@/types'
import { FolderLock, Trash2, Loader2 } from 'lucide-vue-next'

const props = defineProps<{
  zones: TrustedZone[]
  /** Set to true while a remove request is in-flight (disables buttons). */
  removingId?: string | null
}>()

const emit = defineEmits<{
  remove: [zoneId: string]
}>()

const { t } = useI18n()
</script>

<template>
  <section class="border border-base-300 rounded-xl p-4">
    <div class="flex items-center gap-2 mb-1">
      <FolderLock class="w-4 h-4 text-success" />
      <h3 class="text-sm font-semibold">{{ t('permission.trustedZonesTitle') }}</h3>
    </div>
    <p class="text-xs text-base-content/50 mb-3">{{ t('permission.trustedZonesDesc') }}</p>

    <div v-if="zones.length === 0" class="text-xs text-base-content/40 py-3 text-center">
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
        <button
          class="btn btn-ghost btn-xs btn-circle"
          :disabled="removingId === z.id"
          :title="t('permission.trustedZonesRemove')"
          @click="emit('remove', z.id)"
        >
          <Loader2 v-if="removingId === z.id" class="w-3 h-3 animate-spin" />
          <Trash2 v-else class="w-3.5 h-3.5" />
        </button>
      </li>
    </ul>
  </section>
</template>
