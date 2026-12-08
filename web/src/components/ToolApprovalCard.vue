<script setup lang="ts">
import { ref, computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { ToolApproval, ApprovalDecision } from '@/types'
import { useCorpStore } from '@/stores/corp'
import { useToastStore } from '@/stores/toast'
import { agentColor, senderIcon } from '@/utils/agentColor'
import { resolveToolApproval } from '@/api/client'
import { ShieldAlert, Check, X, ShieldCheck, ShieldOff } from 'lucide-vue-next'

const props = defineProps<{
  approval: ToolApproval
  resolved?: ApprovalDecision | null
}>()

const emit = defineEmits<{
  resolved: [id: string, decision: ApprovalDecision]
}>()

const { t } = useI18n()
const corpStore = useCorpStore()
const toastStore = useToastStore()
const submitting = ref(false)

const senderName = computed(() => props.approval.agent_name || corpStore.agentName(props.approval.agent_id))

const isResolved = computed(() => !!props.resolved)

// Invite requests carry the requester, the target and a mandatory reason.
// Show them as labelled fields instead of the generic first-value summary.
const isInvite = computed(() => props.approval.tool_name === 'corpit_invite_agent')
const inviteRows = computed(() => {
  const input = props.approval.input ?? {}
  const str = (key: string) => (input[key] == null ? '' : String(input[key]))
  const batch = Array.isArray(input.targets) ? (input.targets as Record<string, unknown>[]) : []
  const target = batch.length > 1
    ? `${batch.length} agents: ${batch.map((row) => String(row.name ?? row.target ?? '')).filter(Boolean).join(', ')}`
    : [str('target'), str('target_role'), str('target_level')].filter(Boolean).join(' · ')
  return [
    { label: t('permission.inviteRequester'), value: str('requested_by') || senderName.value },
    { label: t('permission.inviteTarget'), value: target },
    { label: t('permission.inviteRoom'), value: str('room_name') },
    { label: t('permission.inviteReason'), value: str('reason') },
  ].filter((row) => row.value)
})

// Resolved-state label lookup keyed by the raw decision value. Maps to the
// i18n strings so the resolved indicator stays in sync with the button labels.
const resolvedLabel = computed<Record<ApprovalDecision, string>>(() => ({
  allow: t('permission.approvalResolvedAllow'),
  deny: t('permission.approvalResolvedDeny'),
  always_allow: t('permission.approvalResolvedAlwaysAllow'),
  always_deny: t('permission.approvalResolvedAlwaysDeny'),
}))

const inputSummary = computed(() => {
  const input = props.approval.input
  if (!input || Object.keys(input).length === 0) return ''
  // Show command for Bash, or first key's value
  if (input.command) return String(input.command)
  if (input.file_path) return String(input.file_path)
  if (input.path) return String(input.path)
  const first = Object.entries(input)[0]
  if (first) {
    const val = String(first[1])
    return val.length > 120 ? val.slice(0, 120) + '…' : val
  }
  return ''
})

async function handleDecision(decision: ApprovalDecision) {
  if (submitting.value || isResolved.value) return
  submitting.value = true
  try {
    await resolveToolApproval(props.approval.id, decision)
    emit('resolved', props.approval.id, decision)
  } catch {
    // Resolution submit failed: surface it to the user (P0). The card stays
    // pending; after submitting is reset in finally, the buttons can be clicked
    // again to retry. If the backend actually accepted the request, the
    // subsequent tool.approval_resolved SSE event still marks the card resolved.
    toastStore.push('审批提交失败，请重试', 'error')
  } finally {
    submitting.value = false
  }
}
</script>

<template>
  <div class="flex gap-2 group">
    <!-- Avatar -->
    <div class="avatar placeholder flex-shrink-0 self-start mt-1">
      <div class="w-8 rounded-full flex items-center justify-center" :class="agentColor(approval.agent_id)">
        <component :is="senderIcon(approval.agent_id, corpStore.getAgent)" class="w-4 h-4" />
      </div>
    </div>

    <div class="flex flex-col max-w-[75%]">
      <!-- Agent name -->
      <div class="flex items-center gap-2 mb-0.5">
        <span class="text-xs font-medium text-base-content/50">{{ senderName }}</span>
        <span class="inline-flex items-center gap-1 text-[10px] font-semibold px-2 py-0.5 rounded-full bg-warning/15 text-warning">
          <ShieldAlert class="w-3 h-3" />
          {{ isInvite ? t('permission.inviteRequestTitle') : t('permission.approvalRequestBadge') }}
        </span>
      </div>

      <!-- Card body -->
      <div
        class="rounded-2xl rounded-tl-md px-4 py-3 text-sm border transition-colors"
        :class="isResolved
          ? 'bg-base-200/50 border-base-300'
          : 'bg-warning/5 border-warning/30'"
      >
        <!-- Tool info -->
        <div class="flex items-center gap-2 mb-1">
          <span class="font-mono text-xs font-semibold text-warning">{{ approval.tool_name }}</span>
        </div>

        <!-- Boundary key (DSN_26): shows the out-of-zone path / command base -->
        <div v-if="approval.boundary_key" class="text-[10px] text-base-content/40 mb-1 font-mono break-all">
          <span class="opacity-60">boundary:</span> {{ approval.boundary_key }}
        </div>

        <!-- Invite request details: who requested, who is invited, why -->
        <div v-if="isInvite" class="mb-2 rounded-lg bg-base-300/50 px-2.5 py-2 text-xs">
          <div v-for="row in inviteRows" :key="row.label" class="flex gap-2 py-0.5">
            <span class="w-16 flex-shrink-0 text-base-content/40">{{ row.label }}</span>
            <span class="text-base-content/80 break-all whitespace-pre-wrap">{{ row.value }}</span>
          </div>
        </div>

        <!-- Input summary (non-invite tools) -->
        <div v-else-if="inputSummary" class="text-xs text-base-content/50 font-mono bg-base-300/50 rounded-lg px-2 py-1.5 mb-2 break-all whitespace-pre-wrap max-h-24 overflow-y-auto">
          {{ inputSummary }}
        </div>

        <!-- Decision buttons (when pending) — DSN_26 §10.2 four-button layout -->
        <div v-if="!isResolved" class="flex flex-wrap gap-1.5">
          <button
            class="btn btn-success btn-xs gap-1"
            :disabled="submitting"
            @click="handleDecision('allow')"
          >
            <Check class="w-3 h-3" />
            {{ t('permission.approvalAllowOnce') }}
          </button>
          <!-- "Allow & remember" is the recommended primary action (DSN_26 §10.2) -->
          <button
            class="btn btn-primary btn-xs gap-1"
            :disabled="submitting"
            @click="handleDecision('always_allow')"
          >
            <ShieldCheck class="w-3 h-3" />
            {{ t('permission.approvalAlwaysAllow') }}
          </button>
          <button
            class="btn btn-error btn-xs gap-1"
            :disabled="submitting"
            @click="handleDecision('deny')"
          >
            <X class="w-3 h-3" />
            {{ t('permission.approvalDenyOnce') }}
          </button>
          <button
            class="btn btn-outline btn-error btn-xs gap-1"
            :disabled="submitting"
            @click="handleDecision('always_deny')"
          >
            <ShieldOff class="w-3 h-3" />
            {{ t('permission.approvalAlwaysDeny') }}
          </button>
        </div>

        <!-- Resolved indicator -->
        <div v-else class="flex items-center gap-1.5 text-xs text-base-content/40">
          <Check class="w-3.5 h-3.5" />
          <span>{{ t('permission.approvalResolvedPrefix') }} <strong class="text-base-content/60">{{ resolvedLabel[resolved!] }}</strong></span>
        </div>
      </div>
    </div>
  </div>
</template>
