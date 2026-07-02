<script setup lang="ts">
// PermissionBoundarySettings — DSN_26 §10.2 landing page for the boundary
// visualization. Composes the L2 (SessionRule) and L3 (TrustedZone) panels.
//
// L2 is a global in-memory list (one ToolApprovalManager per engine), so
// SessionRulesPanel fetches /tool-approvals/rules without an agent context.
// L3 (TrustedZone) is per-agent (sandbox_zones is keyed by agent_id), so this
// page provides an agent selector and forwards the selected id to
// TrustedZonesPanel, which then fetches /agents/:id/trusted-zones.
import { ref, watch, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { storeToRefs } from 'pinia'
import SessionRulesPanel from '@/components/SessionRulesPanel.vue'
import TrustedZonesPanel from '@/components/TrustedZonesPanel.vue'
import { useCorpStore } from '@/stores/corp'

const { t } = useI18n()
const corpStore = useCorpStore()
const { agents } = storeToRefs(corpStore)

// Persist the selection across re-mounts via sessionStorage so navigating away
// and back does not reset it. Defaults to the first agent once loaded.
const selectedAgentId = ref<string>('')

function loadAgents() {
  void corpStore.fetchAgents()
}

watch(agents, (list) => {
  // Auto-select the first agent if nothing is chosen yet.
  if (!selectedAgentId.value && list.length > 0) {
    selectedAgentId.value = list[0]?.id ?? ''
  }
}, { immediate: true })

onMounted(loadAgents)
</script>

<template>
  <div class="flex flex-col gap-6">
    <div>
      <h2 class="text-lg font-bold">{{ t('settings.permissionBoundary') }}</h2>
      <p class="text-sm text-base-content/50 mt-1">
        {{ t('permission.sectionDesc') }}
      </p>
    </div>

    <!-- Agent selector (L3 is per-agent) -->
    <div class="flex items-center gap-2">
      <label class="text-xs text-base-content/60" for="perm-agent-select">
        {{ t('permission.trustedZonesAgentLabel') }}
      </label>
      <select
        id="perm-agent-select"
        v-model="selectedAgentId"
        class="select select-bordered select-xs"
      >
        <option value="" disabled>{{ t('permission.trustedZonesPickAgent') }}</option>
        <option v-for="a in agents" :key="a.id" :value="a.id">{{ a.name }}</option>
      </select>
    </div>

    <!-- L3: TrustedZone (persistent boundary directories) -->
    <TrustedZonesPanel :agent-id="selectedAgentId" />

    <!-- L2: SessionRule (in-memory auto rules, global) -->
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
