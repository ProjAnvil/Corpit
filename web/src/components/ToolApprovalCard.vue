<script setup lang="ts">
import { ref, computed } from 'vue'
import type { ToolApproval, ApprovalDecision } from '@/types'
import { useCorpStore } from '@/stores/corp'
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

const corpStore = useCorpStore()
const submitting = ref(false)

const senderName = computed(() => props.approval.agent_name || corpStore.agentName(props.approval.agent_id))

const isResolved = computed(() => !!props.resolved)

const decisionLabels: Record<ApprovalDecision, string> = {
  allow: '允许',
  deny: '拒绝',
  always_allow: '始终允许',
  always_deny: '始终拒绝',
}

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
    // Silently fail — the SSE event will still arrive if backend resolved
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
          请求权限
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

        <!-- Input summary -->
        <div v-if="inputSummary" class="text-xs text-base-content/50 font-mono bg-base-300/50 rounded-lg px-2 py-1.5 mb-2 break-all whitespace-pre-wrap max-h-24 overflow-y-auto">
          {{ inputSummary }}
        </div>

        <!-- Decision buttons (when pending) -->
        <div v-if="!isResolved" class="flex flex-wrap gap-1.5">
          <button
            class="btn btn-success btn-xs gap-1"
            :disabled="submitting"
            @click="handleDecision('allow')"
          >
            <Check class="w-3 h-3" />
            允许
          </button>
          <button
            class="btn btn-error btn-xs gap-1"
            :disabled="submitting"
            @click="handleDecision('deny')"
          >
            <X class="w-3 h-3" />
            拒绝
          </button>
          <button
            class="btn btn-outline btn-success btn-xs gap-1"
            :disabled="submitting"
            @click="handleDecision('always_allow')"
          >
            <ShieldCheck class="w-3 h-3" />
            始终允许
          </button>
          <button
            class="btn btn-outline btn-error btn-xs gap-1"
            :disabled="submitting"
            @click="handleDecision('always_deny')"
          >
            <ShieldOff class="w-3 h-3" />
            始终拒绝
          </button>
        </div>

        <!-- Resolved indicator -->
        <div v-else class="flex items-center gap-1.5 text-xs text-base-content/40">
          <Check class="w-3.5 h-3.5" />
          <span>用户选择了 <strong class="text-base-content/60">{{ decisionLabels[resolved!] }}</strong></span>
        </div>
      </div>
    </div>
  </div>
</template>
