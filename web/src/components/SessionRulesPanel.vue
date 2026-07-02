<script setup lang="ts">
// SessionRulesPanel — DSN_26 §10.2 L2 visualization.
//
// Displays the session-scoped auto-approval/denial rules currently held in
// memory by the ToolApprovalManager (the L2 layer). Each rule is either
// tool-scoped (legacy supervised flow, boundary_key empty) or boundary-scoped
// (DSN_26, boundary_key = normalized path / command base). The user can remove
// individual rules or clear all of them; removal calls the existing
// DELETE /tool-approvals/rules/:id endpoint.
import { ref, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { listApprovalRules, removeApprovalRule } from '@/api/client'
import type { SessionRule, ApprovalDecision } from '@/types'
import { ShieldCheck, ShieldOff, Trash2, Loader2, ListChecks } from 'lucide-vue-next'

const { t } = useI18n()

const rules = ref<SessionRule[]>([])
const loading = ref(true)
const error = ref('')
const removingId = ref<string | null>(null)

async function load() {
  loading.value = true
  error.value = ''
  try {
    const res = await listApprovalRules()
    rules.value = res.rules ?? []
  } catch (e) {
    error.value = e instanceof Error ? e.message : String(e)
  } finally {
    loading.value = false
  }
}

async function removeRule(id: string) {
  removingId.value = id
  try {
    await removeApprovalRule(id)
    rules.value = rules.value.filter((r) => r.id !== id)
  } catch (e) {
    error.value = e instanceof Error ? e.message : String(e)
  } finally {
    removingId.value = null
  }
}

function decisionBadgeClass(d: ApprovalDecision): string {
  return d === 'always_allow'
    ? 'badge-success'
    : d === 'always_deny'
      ? 'badge-error'
      : 'badge-ghost'
}

function decisionLabel(d: ApprovalDecision): string {
  switch (d) {
    case 'always_allow': return t('permission.approvalResolvedAlwaysAllow')
    case 'always_deny': return t('permission.approvalResolvedAlwaysDeny')
    case 'allow': return t('permission.approvalResolvedAllow')
    case 'deny': return t('permission.approvalResolvedDeny')
    default: return d
  }
}

onMounted(load)

defineExpose({ load })
</script>

<template>
  <section class="border border-base-300 rounded-xl p-4">
    <div class="flex items-center justify-between mb-1">
      <div class="flex items-center gap-2">
        <ListChecks class="w-4 h-4 text-info" />
        <h3 class="text-sm font-semibold">{{ t('permission.sessionRulesTitle') }}</h3>
      </div>
      <button
        v-if="!loading && rules.length > 0"
        class="btn btn-ghost btn-xs gap-1"
        :disabled="removingId !== null"
        @click="load"
      >
        <Loader2 v-if="removingId !== null" class="w-3 h-3 animate-spin" />
        {{ t('common.retry') }}
      </button>
    </div>
    <p class="text-xs text-base-content/50 mb-3">{{ t('permission.sessionRulesDesc') }}</p>

    <div v-if="loading" class="flex justify-center py-4">
      <Loader2 class="w-5 h-5 animate-spin text-base-content/30" />
    </div>

    <template v-else>
      <div v-if="error" class="text-xs text-error mb-2">{{ error }}</div>

      <div v-if="rules.length === 0 && !error" class="text-xs text-base-content/40 py-3 text-center">
        {{ t('permission.sessionRulesEmpty') }}
      </div>

      <ul v-else class="flex flex-col gap-1.5">
        <li
          v-for="r in rules"
          :key="r.id"
          class="flex items-center gap-2 px-2.5 py-1.5 rounded-lg bg-base-200/60"
        >
          <component
            :is="r.decision === 'always_allow' ? ShieldCheck : ShieldOff"
            class="w-3.5 h-3.5 shrink-0"
            :class="r.decision === 'always_allow' ? 'text-success' : 'text-error'"
          />
          <div class="flex-1 min-w-0">
            <div class="flex items-center gap-1.5 flex-wrap">
              <span class="font-mono text-xs font-medium truncate">{{ r.tool_name }}</span>
              <span
                v-if="r.boundary_key"
                class="badge badge-outline badge-xs gap-0.5 font-mono"
              >
                {{ t('permission.ruleScopeBoundary') }}: {{ r.boundary_key }}
              </span>
              <span v-else class="badge badge-ghost badge-xs">{{ t('permission.ruleScopeTool') }}</span>
            </div>
          </div>
          <span class="badge badge-sm" :class="decisionBadgeClass(r.decision)">
            {{ decisionLabel(r.decision) }}
          </span>
          <button
            class="btn btn-ghost btn-xs btn-circle"
            :disabled="removingId === r.id"
            :title="t('permission.sessionRulesClear')"
            @click="removeRule(r.id)"
          >
            <Loader2 v-if="removingId === r.id" class="w-3 h-3 animate-spin" />
            <Trash2 v-else class="w-3.5 h-3.5" />
          </button>
        </li>
      </ul>
    </template>
  </section>
</template>
