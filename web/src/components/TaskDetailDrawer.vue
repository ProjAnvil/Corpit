<script setup lang="ts">
/**
 * TaskDetailDrawer — the kanban card's detail drawer (opens on title click).
 *
 * Hosts everything that no longer fits the card front: full step list (with
 * done-step results), run history + result text (moved here from the card),
 * recent MCP tool activity, and the human actions when applicable:
 * review (approve / reject / reopen), blocked 继续 / 重新开始, and archive
 * (direct for settled tasks, 放弃并归档 with confirmation otherwise).
 * Archived tasks open read-only (no actions).
 *
 * The task object arrives as a prop (TasksView refetches on SSE, so the drawer
 * stays live); runs and activity are fetched here and re-fetched on
 * task.run_updated / task.steps_updated SSE events for the open task.
 */
import { ref, computed, onMounted, onUnmounted, watch } from 'vue'
import { useRouter } from 'vue-router'
import type { Task, TaskRun, TaskActivity, TaskStep, SSEEvent } from '@/types'
import {
  listTaskRuns,
  listTaskActivity,
  reviewTask,
  resumeTask,
  restartTask,
  archiveTask,
} from '@/api/client'
import { useCorpStore } from '@/stores/corp'
import { useRoomsStore } from '@/stores/rooms'
import ConfirmDialog from '@/components/ConfirmDialog.vue'
import {
  X,
  Loader2,
  MessageSquare,
  Circle,
  CircleCheck,
  ListChecks,
  History,
  Activity,
} from 'lucide-vue-next'

const props = defineProps<{
  task: Task
}>()

const emit = defineEmits<{
  close: []
  /** Emitted after a successful action so the board can silently refetch. */
  changed: []
}>()

const router = useRouter()
const corpStore = useCorpStore()
const roomsStore = useRoomsStore()

// --- Task meta (from the live prop) ---

const STATUS_LABELS: Record<string, string> = {
  created: '待分派',
  assigned: '已指派',
  in_progress: '进行中',
  blocked: '受阻',
  in_review: '待验证',
  completed: '已完成',
  cancelled: '已取消',
}

const statusLabel = computed(() => STATUS_LABELS[props.task.status] ?? props.task.status)

const priorityLabel = computed(() => (props.task.priority >= 3 ? '高' : props.task.priority >= 2 ? '中' : '低'))

/** Archived tasks are read-only in the drawer (restore lives on the archived card). */
const isArchived = computed(() => !!props.task.archived_at)

const archivedLabel = computed(() =>
  props.task.archived_at ? `归档于 ${new Date(props.task.archived_at).toLocaleString()}` : '',
)

/** Settled tasks archive directly; anything else needs the abandon path. */
const isSettled = computed(() => props.task.status === 'completed' || props.task.status === 'cancelled')

function roomName(): string {
  return props.task.room_name || props.task.room_id || ''
}

function gotoRoom() {
  if (props.task.room_id) router.push(`/chat/${props.task.room_id}`)
}

// --- Steps ---

const STEP_STATUS_META: Record<TaskStep['status'], { icon: typeof Circle; cls: string; label: string }> = {
  pending: { icon: Circle, cls: 'text-base-content/30', label: '未开始' },
  in_progress: { icon: Loader2, cls: 'text-info animate-spin', label: '进行中' },
  done: { icon: CircleCheck, cls: 'text-success', label: '已完成' },
}

// --- Run history + result text (moved here from the card front) ---

const RUN_STATUS_META: Record<TaskRun['status'], { label: string; badge: string }> = {
  running: { label: '执行中', badge: 'badge-info' },
  succeeded: { label: '执行完成', badge: 'badge-success' },
  failed: { label: '执行失败', badge: 'badge-error' },
  interrupted: { label: '已中断', badge: 'badge-warning' },
}

function runLabel(status: TaskRun['status']): string {
  return RUN_STATUS_META[status]?.label ?? status
}

function runBadge(status: TaskRun['status']): string {
  return RUN_STATUS_META[status]?.badge ?? 'badge-ghost'
}

/** Result text: the report on success, the error on failure/interruption. */
function runResult(run: TaskRun): string {
  if (run.status === 'succeeded') return run.report
  if (run.status === 'failed' || run.status === 'interrupted') return run.error
  return ''
}

const runs = ref<TaskRun[]>([])
/** Fall back to latest_run while the history endpoint returns nothing. */
const displayRuns = computed(() => (runs.value.length ? runs.value : props.task.latest_run ? [props.task.latest_run] : []))

/** Whether the latest result text is expanded (clamped to a few lines by default). */
const resultExpanded = ref(false)

function runTime(run: TaskRun): string {
  const t = run.finished_at ?? run.started_at
  if (!t) return ''
  return new Date(t).toLocaleString()
}

// --- Recent activity (assignee's MCP tool calls of the latest run) ---

const activity = ref<TaskActivity[]>([])

// --- Actions (review / blocked lifecycle / archive) ---

const submitting = ref(false)
const actionError = ref('')
/** The reject mini-form is expanded for this drawer (one drawer per board). */
const rejecting = ref(false)
const rejectNote = ref('')

/** Shared POST wrapper: spinner guard, inline error, board refetch on success.
 *  Resolves true when the action succeeded. */
async function call(fn: () => Promise<unknown>): Promise<boolean> {
  if (submitting.value) return false
  submitting.value = true
  actionError.value = ''
  try {
    await fn()
    emit('changed')
    return true
  } catch (e) {
    actionError.value = (e as Error).message
    return false
  } finally {
    submitting.value = false
  }
}

async function approve() {
  await call(() => reviewTask(props.task.id, 'approve'))
}

async function reject() {
  const note = rejectNote.value.trim() || undefined
  const ok = await call(() => reviewTask(props.task.id, 'reject', note))
  if (ok) {
    rejecting.value = false
    rejectNote.value = ''
  }
}

// Blocked lifecycle: 重新开始 always confirms; 继续 skips the modal when the
// latest run already failed/was interrupted (the obvious recovery).
const canRestart = computed(() => props.task.status === 'blocked' && !!props.task.assigned_to)
const canResume = computed(
  () => canRestart.value && (props.task.steps ?? []).some((s) => s.status === 'done'),
)

const CONFIRM_META = {
  resume: {
    title: '继续任务',
    message: () => `将从已完成的步骤之后继续执行「${props.task.title}」，已完成的步骤不会重做。`,
    confirmText: '继续',
  },
  restart: {
    title: '重新开始任务',
    message: () => `将清空「${props.task.title}」的全部步骤进度并重新规划，已完成的步骤会重做。`,
    confirmText: '重新开始',
  },
  abandon: {
    title: '放弃并归档',
    message: () => `将取消「${props.task.title}」并归档（子任务也会级联取消）。`,
    confirmText: '放弃并归档',
  },
} as const

const confirming = ref<keyof typeof CONFIRM_META | null>(null)

function resumeNeedsConfirm(): boolean {
  const s = props.task.latest_run?.status
  return s !== 'failed' && s !== 'interrupted'
}

function onResumeClick() {
  if (resumeNeedsConfirm()) confirming.value = 'resume'
  else void call(() => resumeTask(props.task.id))
}

function onConfirm() {
  const kind = confirming.value
  confirming.value = null
  if (kind === 'resume') void call(() => resumeTask(props.task.id))
  else if (kind === 'restart') void call(() => restartTask(props.task.id))
  else if (kind === 'abandon') void call(() => archiveTask(props.task.id, true))
}

/** Direct archive for settled tasks (completed/cancelled): no confirmation. */
function archive() {
  void call(() => archiveTask(props.task.id))
}

/** 撤销验收: review reopen moves a completed task back to 待验证. */
function reopen() {
  void call(() => reviewTask(props.task.id, 'reopen'))
}

// --- Data loading + SSE refresh for the open task ---

async function loadRuns() {
  try {
    const res = await listTaskRuns(props.task.id)
    runs.value = res.runs ?? []
  } catch {
    runs.value = []
  }
}

async function loadActivity() {
  try {
    const res = await listTaskActivity(props.task.id)
    activity.value = res.activity ?? []
  } catch {
    activity.value = []
  }
}

function onKeydown(e: KeyboardEvent) {
  if (e.key !== 'Escape') return
  // Esc dismisses an open confirmation first, then the drawer itself.
  if (confirming.value) {
    confirming.value = null
    return
  }
  emit('close')
}

let unsubscribe: (() => void) | null = null

onMounted(() => {
  void loadRuns()
  void loadActivity()
  window.addEventListener('keydown', onKeydown)
  // Refresh runs/activity when the open task changes over SSE (run transitions
  // and step progress both imply new tool activity).
  unsubscribe = roomsStore.subscribeEvents((evt: SSEEvent) => {
    if (evt.type !== 'task.run_updated' && evt.type !== 'task.steps_updated') return
    const rec = evt.data as Record<string, unknown> | undefined
    if (rec?.task_id !== props.task.id) return
    void loadRuns()
    void loadActivity()
  })
})

onUnmounted(() => {
  window.removeEventListener('keydown', onKeydown)
  unsubscribe?.()
  unsubscribe = null
})

// A different task was opened in the same drawer instance.
watch(
  () => props.task.id,
  () => {
    resultExpanded.value = false
    rejecting.value = false
    rejectNote.value = ''
    actionError.value = ''
    confirming.value = null
    void loadRuns()
    void loadActivity()
  },
)
</script>

<template>
  <div class="fixed inset-0 z-40">
    <!-- Overlay click closes -->
    <div class="absolute inset-0 bg-black/30" data-testid="task-drawer-overlay" @click="emit('close')"></div>

    <!-- Off-canvas panel -->
    <aside
      role="dialog"
      aria-modal="true"
      aria-label="任务详情"
      class="absolute right-0 top-0 bottom-0 w-[min(440px,100vw)] bg-base-100 border-l border-base-300 shadow-lg flex flex-col"
    >
      <!-- Header -->
      <div class="flex items-start gap-2 px-4 py-3 border-b border-base-300">
        <div class="flex-1 min-w-0">
          <h3 class="text-sm font-semibold line-clamp-2">{{ task.title }}</h3>
          <div class="mt-1 flex items-center gap-2 flex-wrap text-xs text-base-content/60">
            <span class="badge badge-xs badge-outline">{{ statusLabel }}</span>
            <span class="badge badge-xs badge-ghost">优先级 {{ priorityLabel }}</span>
            <span v-if="task.assigned_to">{{ corpStore.agentName(task.assigned_to) }}</span>
            <span v-if="isArchived" class="badge badge-xs badge-neutral">{{ archivedLabel }}</span>
            <button
              v-if="task.room_id"
              type="button"
              class="btn btn-ghost btn-xs h-6 min-h-0 px-2 text-xs text-primary/70 gap-1"
              @click="gotoRoom"
            >
              <MessageSquare class="w-3 h-3" />
              {{ roomName() }}
            </button>
          </div>
        </div>
        <button type="button" class="btn btn-ghost btn-xs btn-circle shrink-0" aria-label="关闭详情" @click="emit('close')">
          <X class="w-4 h-4" />
        </button>
      </div>

      <!-- Body -->
      <div class="flex-1 overflow-y-auto px-4 py-3 flex flex-col gap-4">
        <!-- Actions (archived tasks are read-only) -->
        <div v-if="!isArchived" class="flex flex-col gap-2">
          <div class="flex items-center gap-2 flex-wrap">
            <template v-if="task.status === 'in_review'">
              <button type="button" class="btn btn-xs btn-primary" :disabled="submitting" @click="approve">
                <Loader2 v-if="submitting" class="w-3 h-3 animate-spin" />
                通过
              </button>
              <button
                v-if="!rejecting"
                type="button"
                class="btn btn-xs btn-outline"
                :disabled="submitting"
                @click="rejecting = true"
              >
                退回
              </button>
            </template>
            <!-- Blocked: 继续 (replays done steps) + 重新开始 (resets progress) -->
            <template v-if="canRestart">
              <button
                v-if="canResume"
                type="button"
                class="btn btn-xs btn-primary"
                :disabled="submitting"
                @click="onResumeClick"
              >
                <Loader2 v-if="submitting" class="w-3 h-3 animate-spin" />
                继续
              </button>
              <button type="button" class="btn btn-xs btn-outline" :disabled="submitting" @click="confirming = 'restart'">
                <Loader2 v-if="submitting" class="w-3 h-3 animate-spin" />
                重新开始
              </button>
            </template>
            <!-- Settled: 归档 (direct) + 撤销验收 (completed only) -->
            <template v-if="isSettled">
              <button type="button" class="btn btn-xs btn-outline" :disabled="submitting" @click="archive">
                <Loader2 v-if="submitting" class="w-3 h-3 animate-spin" />
                归档
              </button>
              <button
                v-if="task.status === 'completed'"
                type="button"
                class="btn btn-xs btn-ghost"
                :disabled="submitting"
                @click="reopen"
              >
                撤销验收
              </button>
            </template>
          </div>
          <!-- Reject mini-form: optional note, no window.prompt -->
          <div v-if="rejecting" class="flex items-center gap-2">
            <input
              v-model="rejectNote"
              type="text"
              class="input input-sm input-ghost flex-1 text-xs"
              placeholder="退回原因（可选）"
              @keydown.enter="reject"
            />
            <button type="button" class="btn btn-xs btn-error btn-outline" :disabled="submitting" @click="reject">确认退回</button>
            <button type="button" class="btn btn-xs btn-ghost" :disabled="submitting" @click="rejecting = false">取消</button>
          </div>
          <!-- Abandon-and-archive for non-settled tasks (confirmation required) -->
          <div v-if="!isSettled">
            <button
              type="button"
              class="btn btn-xs btn-ghost text-error/80 hover:text-error"
              :disabled="submitting"
              @click="confirming = 'abandon'"
            >
              放弃并归档
            </button>
          </div>
          <div v-if="actionError" class="rounded-md border border-error/30 bg-error/10 px-2.5 py-1.5 text-xs text-error">
            操作失败：{{ actionError }}
          </div>
        </div>

        <!-- Steps -->
        <section v-if="task.steps?.length" aria-label="步骤">
          <div class="flex items-center gap-1.5 mb-2 text-xs font-semibold uppercase tracking-wider text-base-content/50">
            <ListChecks class="w-3.5 h-3.5" />
            步骤
          </div>
          <ol class="flex flex-col gap-1.5">
            <li v-for="(step, i) in task.steps" :key="i" class="flex flex-col gap-0.5">
              <div
                class="flex items-center gap-2 text-xs"
                :class="step.status === 'in_progress' ? 'font-medium' : ''"
              >
                <component :is="STEP_STATUS_META[step.status].icon" class="w-3.5 h-3.5 shrink-0" :class="STEP_STATUS_META[step.status].cls" />
                <span class="text-base-content/40 w-4 shrink-0">{{ i + 1 }}</span>
                <span class="flex-1 break-words">{{ step.title }}</span>
                <span class="sr-only">{{ STEP_STATUS_META[step.status].label }}</span>
              </div>
              <!-- Done-step outcome (replayed on resume) -->
              <div
                v-if="step.status === 'done' && step.result"
                class="ml-[46px] text-xs text-base-content/50 whitespace-pre-wrap break-words"
              >{{ step.result }}</div>
            </li>
          </ol>
        </section>

        <!-- Runs + result text -->
        <section v-if="task.latest_run || displayRuns.length" aria-label="执行记录">
          <div class="flex items-center gap-1.5 mb-2 text-xs font-semibold uppercase tracking-wider text-base-content/50">
            <History class="w-3.5 h-3.5" />
            执行记录
          </div>
          <div class="flex flex-col gap-2">
            <div v-for="run in displayRuns" :key="run.id" class="rounded-md bg-base-200/60 px-2.5 py-2 flex flex-col gap-1">
              <div class="flex items-center gap-2 flex-wrap">
                <span class="badge badge-xs gap-1 w-fit" :class="runBadge(run.status)">
                  <Loader2 v-if="run.status === 'running'" class="w-3 h-3 animate-spin" />
                  {{ runLabel(run.status) }}
                </span>
                <span v-if="runTime(run)" class="text-[11px] text-base-content/40">{{ runTime(run) }}</span>
              </div>
              <template v-if="runResult(run)">
                <div
                  class="text-xs text-base-content/60 whitespace-pre-wrap break-words"
                  :class="resultExpanded ? '' : 'line-clamp-3'"
                >{{ runResult(run) }}</div>
                <button
                  type="button"
                  class="btn btn-ghost btn-xs h-6 min-h-0 w-fit px-2 text-xs text-primary/70"
                  @click="resultExpanded = !resultExpanded"
                >
                  {{ resultExpanded ? '收起' : '展开' }}
                </button>
              </template>
            </div>
          </div>
        </section>

        <!-- Recent activity -->
        <section aria-label="最近活动">
          <div class="flex items-center gap-1.5 mb-2 text-xs font-semibold uppercase tracking-wider text-base-content/50">
            <Activity class="w-3.5 h-3.5" />
            最近活动
          </div>
          <div v-if="activity.length === 0" class="text-xs text-base-content/30">暂无活动</div>
          <ul v-else class="flex flex-col gap-1.5">
            <li v-for="(item, i) in activity" :key="i" class="flex items-baseline gap-2 text-xs">
              <span class="text-base-content/40 shrink-0">{{ new Date(item.created_at).toLocaleTimeString() }}</span>
              <span class="font-medium shrink-0">{{ item.tool }}</span>
              <span class="text-base-content/60 break-words">{{ item.detail }}</span>
            </li>
          </ul>
        </section>
      </div>
    </aside>

    <!-- Resume / restart / abandon confirmations -->
    <ConfirmDialog
      v-if="confirming"
      :title="CONFIRM_META[confirming].title"
      :message="CONFIRM_META[confirming].message()"
      :confirm-text="CONFIRM_META[confirming].confirmText"
      @cancel="confirming = null"
      @confirm="onConfirm"
    />
  </div>
</template>
