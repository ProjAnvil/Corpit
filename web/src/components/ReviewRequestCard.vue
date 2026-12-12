<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { ClipboardCheck, Check, X } from 'lucide-vue-next'
import { getTask, reviewTask } from '@/api/client'
import { useToastStore } from '@/stores/toast'

/**
 * Renders the approval card for a `review_requested` chat message.
 *
 * ReviewWaker posts the request as a system message whose metadata carries
 * `{task_id, action: "review_requested"}`. The task board already has
 * approve/reject controls, but the chat message itself was a read-only pill —
 * the human could not settle the review from the conversation where the
 * request arrived. Action buttons live at the BOTTOM of this card so the
 * message content stays readable above them.
 */
const { content, taskId } = defineProps<{
  content: string
  taskId: string
}>()

const { t } = useI18n()
const toastStore = useToastStore()

const taskStatus = ref('')
const loading = ref(true)
const busy = ref(false)
const decision = ref<'approve' | 'reject' | null>(null)
const rejecting = ref(false)
const note = ref('')

/** Only an in_review task that this card has not settled is actionable. */
const isPending = computed(() => !decision.value && taskStatus.value === 'in_review')

async function loadStatus() {
  loading.value = true
  try {
    const task = await getTask(taskId)
    taskStatus.value = task.status
  } catch {
    // Keep the card visible without actions when the task cannot be read.
    taskStatus.value = ''
  } finally {
    loading.value = false
  }
}

onMounted(loadStatus)

async function settle(next: 'approve' | 'reject', reviewNote = '') {
  if (busy.value) return
  busy.value = true
  try {
    const task = await reviewTask(taskId, next, reviewNote || undefined)
    decision.value = next
    taskStatus.value = task.status
    rejecting.value = false
    note.value = ''
    toastStore.push(t(next === 'approve' ? 'chat.review.approveSuccess' : 'chat.review.rejectSuccess'), 'success')
  } catch {
    toastStore.push(t('chat.review.failed'), 'error')
  } finally {
    busy.value = false
  }
}

function onApprove() {
  void settle('approve')
}

function onRejectConfirm() {
  void settle('reject', note.value.trim())
}

function onRejectCancel() {
  rejecting.value = false
  note.value = ''
}
</script>

<template>
  <div
    data-testid="review-request-card"
    class="mx-auto w-full max-w-xl rounded-xl border border-warning/30 bg-warning/5 px-4 py-3"
  >
    <div class="flex items-center gap-2 mb-2 text-xs font-semibold text-warning">
      <ClipboardCheck class="w-3.5 h-3.5" />
      <span>{{ t('chat.review.title') }}</span>
      <span class="font-normal text-base-content/40">{{ t('chat.review.taskId') }}: {{ taskId }}</span>
    </div>

    <div class="text-sm text-base-content/70 whitespace-pre-wrap break-words">{{ content }}</div>

    <!-- Actions pinned at the bottom of the card -->
    <div data-testid="review-actions" class="mt-3 pt-2 border-t border-warning/20">
      <div v-if="loading" class="flex items-center gap-2 text-xs text-base-content/40">
        <span class="loading loading-spinner loading-xs"></span>
        <span>{{ t('chat.review.loading') }}</span>
      </div>

      <div v-else-if="decision" class="flex items-center gap-1.5 text-xs" :class="decision === 'approve' ? 'text-success' : 'text-error'">
        <Check v-if="decision === 'approve'" class="w-3.5 h-3.5" />
        <X v-else class="w-3.5 h-3.5" />
        <span>{{ decision === 'approve' ? t('chat.review.approved') : t('chat.review.rejected') }}</span>
      </div>

      <div v-else-if="isPending" class="flex flex-col gap-2">
        <div v-if="!rejecting" class="flex flex-wrap gap-2">
          <button
            data-testid="review-approve"
            class="btn btn-success btn-xs gap-1"
            :disabled="busy"
            @click="onApprove"
          >
            <Check class="w-3 h-3" />
            {{ t('chat.review.approve') }}
          </button>
          <button
            data-testid="review-reject"
            class="btn btn-outline btn-xs gap-1"
            :disabled="busy"
            @click="rejecting = true"
          >
            <X class="w-3 h-3" />
            {{ t('chat.review.reject') }}
          </button>
        </div>
        <div v-else class="flex flex-col gap-2">
          <textarea
            v-model="note"
            data-testid="review-note"
            class="textarea textarea-bordered textarea-xs w-full text-xs"
            rows="2"
            :placeholder="t('chat.review.rejectNote')"
          ></textarea>
          <div class="flex flex-wrap gap-2">
            <button
              data-testid="review-reject-confirm"
              class="btn btn-error btn-xs"
              :disabled="busy"
              @click="onRejectConfirm"
            >
              {{ t('chat.review.confirmReject') }}
            </button>
            <button class="btn btn-ghost btn-xs" :disabled="busy" @click="onRejectCancel">
              {{ t('common.cancel') }}
            </button>
          </div>
        </div>
      </div>

      <div v-else class="text-xs text-base-content/40">{{ t('chat.review.settled') }}</div>
    </div>
  </div>
</template>
