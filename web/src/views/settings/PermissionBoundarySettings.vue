<script setup lang="ts">
// PermissionBoundarySettings — DSN_26 §10.2 landing page for the boundary
// visualization. Composes the L2 (SessionRule) and L3 (TrustedZone) panels.
//
// The L2 panel is fully wired to /tool-approvals/rules. The L3 panel is
// prop-driven: as of I8 there is no dedicated TrustedZone HTTP endpoint, so
// the list is empty until that endpoint is added in a follow-up. The component
// is structured so adding the endpoint only requires fetching zones here.
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import SessionRulesPanel from '@/components/SessionRulesPanel.vue'
import TrustedZonesPanel from '@/components/TrustedZonesPanel.vue'
import type { TrustedZone } from '@/types'

const { t } = useI18n()

// TrustedZones: placeholder empty list. When a GET /agents/:id/trusted-zones
// (or global) endpoint lands, populate this via the API client. The panel
// already renders an empty state, so this is safe to ship.
const trustedZones = ref<TrustedZone[]>([])
const removingZoneId = ref<string | null>(null)

// handleRemoveTrustedZone is a no-op stub until the TrustedZone HTTP endpoint
// exists. It preserves the component contract so wiring is a one-liner later.
function handleRemoveTrustedZone(_zoneId: string) {
  // Intentionally empty: no endpoint yet (DSN_26 I8 scope).
}
</script>

<template>
  <div class="flex flex-col gap-6">
    <div>
      <h2 class="text-lg font-bold">{{ t('settings.permissionBoundary') }}</h2>
      <p class="text-sm text-base-content/50 mt-1">
        {{ t('permission.sectionDesc') }}
      </p>
    </div>

    <!-- L3: TrustedZone (persistent boundary directories) -->
    <TrustedZonesPanel
      :zones="trustedZones"
      :removing-id="removingZoneId"
      @remove="handleRemoveTrustedZone"
    />

    <!-- L2: SessionRule (in-memory auto rules) -->
    <SessionRulesPanel />

    <!-- Behavior matrix reference (DSN_26 §3.2) -->
    <section class="border border-base-300 rounded-xl p-4">
      <h3 class="text-sm font-semibold mb-2">{{ t('permission.sectionTitle') }}</h3>
      <div class="text-xs text-base-content/60 overflow-x-auto">
        <table class="table table-xs">
          <thead>
            <tr>
              <th>{{ t('permission.sectionDesc') }}</th>
              <th class="text-center">{{ t('permission.tierRestrictedName') }}</th>
              <th class="text-center">{{ t('permission.tierOpenName') }}</th>
              <th class="text-center">{{ t('permission.tierSupervisedName') }}</th>
            </tr>
          </thead>
          <tbody>
            <tr>
              <td>rm -rf (in-zone)</td>
              <td class="text-center"><span class="badge badge-warning badge-xs">Ask</span></td>
              <td class="text-center"><span class="badge badge-warning badge-xs">Ask</span></td>
              <td class="text-center"><span class="badge badge-warning badge-xs">Ask</span></td>
            </tr>
            <tr>
              <td>out-of-zone read</td>
              <td class="text-center"><span class="badge badge-warning badge-xs">Ask</span></td>
              <td class="text-center"><span class="badge badge-ghost badge-xs">Audit</span></td>
              <td class="text-center"><span class="badge badge-warning badge-xs">Ask</span></td>
            </tr>
            <tr>
              <td>out-of-zone write</td>
              <td class="text-center"><span class="badge badge-warning badge-xs">Ask</span></td>
              <td class="text-center"><span class="badge badge-warning badge-xs">Ask</span></td>
              <td class="text-center"><span class="badge badge-warning badge-xs">Ask</span></td>
            </tr>
            <tr>
              <td>sudo / rm -rf /</td>
              <td class="text-center"><span class="badge badge-error badge-xs">Deny</span></td>
              <td class="text-center"><span class="badge badge-error badge-xs">Deny</span></td>
              <td class="text-center"><span class="badge badge-error badge-xs">Deny</span></td>
            </tr>
          </tbody>
        </table>
      </div>
    </section>
  </div>
</template>
