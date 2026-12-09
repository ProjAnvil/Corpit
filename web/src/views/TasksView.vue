<script setup lang="ts">
import { ref, computed, onMounted, onUnmounted, watch } from 'vue'
import type { Task, TaskRun, Room, SSEEvent } from '@/types'
import {
  listTasks,
  listRooms,
  reviewTask,
  resumeTask,
  restartTask,
  archiveTask,
  unarchiveTask,
} from '@/api/client'
import { useCorpStore } from '@/stores/corp'
import { useRoomsStore } from '@/stores/rooms'
import TaskDetailDrawer from '@/components/TaskDetailDrawer.vue'
import ConfirmDialog from '@/components/ConfirmDialog.vue'
import { useRouter } from 'vue-router'
import { LayoutDashboard, Loader2, MessageSquare } from 'lucide-vue-next'

const corpStore = useCorpStore()
const roomsStore = useRoomsStore()
const router = useRouter()

const tasks = ref<Task[]>([])
const rooms = ref<Room[]>([])
const loading = ref(false)

// --- Board / archived toggle ("Board | Archived" in the header) ---

const viewMode = ref<'board' | 'archived'>('board')
const isArchivedView = computed(() => viewMode.value === 'archived')

const columns: { key: string; statuses: string[]; label: string; color: string }[] = [
  { key: 'todo', statuses: ['created', 'assigned'], label: '待处理', color: 'badge-warning' },
  { key: 'doing', statuses: ['in_progress', 'blocked'], label: '进行中', color: 'badge-info' },
  { key: 'review', statuses: ['in_review'], label: '待验证', color: 'badge-accent' },
  { key: 'done', statuses: ['completed', 'cancelled'], label: '已完成', color: 'badge-success' },
]

/** Debounce window (ms) that collapses an SSE burst into a single refetch. */
const REFRESH_DEBOUNCE_MS = 300

/** Task events that refresh the board (delivered over the rooms store's app-wide SSE connection). */
const TASK_EVENT_TYPES = new Set([
  'task.created',
  'task.updated',
  'task.completed',
  'task.assigned',
  'task.run_updated',
  'task.steps_updated',
  'task.review_requested',
])

let unsubscribe: (() => void) | null = null
let refreshTimer: number | null = null

/** Fetches tasks and rooms. silent = background refresh: no spinner, and a failure keeps the current board. */
async function fetchAll(silent = false) {
  if (!silent) loading.value = true
  try {
    // The archived view lists only archived tasks; the active board excludes them.
    const [taskRes, roomRes] = await Promise.all([
      listTasks(undefined, isArchivedView.value ? { archived: true } : undefined),
      listRooms(),
    ])
    tasks.value = taskRes.items ?? []
    rooms.value = roomRes.rooms ?? []
  } catch {
    // silent
  } finally {
    if (!silent) loading.value = false
  }
}

/** Debounced refresh: a burst within one window triggers a single fetch. */
function scheduleRefresh() {
  if (refreshTimer !== null) return // a refresh is already pending
  refreshTimer = window.setTimeout(() => {
    refreshTimer = null
    void fetchAll(true)
  }, REFRESH_DEBOUNCE_MS)
}

onMounted(async () => {
  await fetchAll()
  // Reuse the app-wide SSE connection owned by the rooms store (no second
  // EventSource); listen only while this view is mounted, and unsubscribe +
  // clear the pending timer on unmount.
  unsubscribe = roomsStore.subscribeEvents((evt: SSEEvent) => {
    if (!TASK_EVENT_TYPES.has(evt.type)) return
    scheduleRefresh()
  })
})

onUnmounted(() => {
  unsubscribe?.()
  unsubscribe = null
  if (refreshTimer !== null) {
    window.clearTimeout(refreshTimer)
    refreshTimer = null
  }
})

// Switching boards refetches with the matching archived filter (with spinner).
watch(viewMode, () => {
  void fetchAll()
})

const roomMap = computed(() => {
  const map = new Map<string, Room>()
  for (const r of rooms.value) {
    map.set(r.id, r)
  }
  return map
})

function tasksByColumn(col: typeof columns[number]): Task[] {
  return tasks.value
    .filter((t) => col.statuses.includes(t.status))
    .sort((a, b) => {
      if (a.priority !== b.priority) return b.priority - a.priority
      return new Date(b.updated_at).getTime() - new Date(a.updated_at).getTime()
    })
}

function columnCount(col: typeof columns[number]): number {
  return tasks.value.filter((t) => col.statuses.includes(t.status)).length
}

function priorityBadge(p: number): string {
  if (p >= 3) return 'badge-error'
  if (p >= 2) return 'badge-warning'
  return 'badge-ghost'
}

function priorityLabel(p: number) {
  if (p >= 3) return '高'
  if (p >= 2) return '中'
  return '低'
}

function roomName(roomId?: string): string {
  if (!roomId) return ''
  return roomMap.value.get(roomId)?.name ?? ''
}

/**
 * Board pool: a created card without an assignee is unclaimed — any agent may
 * claim it (corpit_claim_task), so the card advertises "Unclaimed" instead of a
 * person.
 */
function isUnclaimed(task: Task): boolean {
  return task.status === 'created' && !task.assigned_to
}

/** Reviewer of an in_review card: the assignee's superior, or the human owner. */
function reviewerLabel(task: Task): string {
  if (!task.assigned_to) return '人类负责人'
  const assignee = corpStore.agents.find((a) => a.id === task.assigned_to)
  const bossId = assignee?.reports_to
  if (!bossId) return '人类负责人'
  return corpStore.agentName(bossId)
}

function gotoRoom(task: Task) {
  if (task.room_id) {
    router.push(`/chat/${task.room_id}`)
  }
}

/** "Archived at <timestamp>" line for archived cards. */
function archivedLabel(task: Task): string {
  if (!task.archived_at) return ''
  return `归档于 ${new Date(task.archived_at).toLocaleString()}`
}

// --- Detail drawer (opens on title click; one at a time) ---

const openTaskId = ref<string | null>(null)

const openTask = computed(() => tasks.value.find((t) => t.id === openTaskId.value) ?? null)

function openDrawer(task: Task) {
  openTaskId.value = task.id
}

// --- Step progress (card front: one compact line) ---

/** Step progress text: "2/5 - current: <first in-progress step>", or "5/5 done" when all done. */
function stepProgress(task: Task): string {
  const steps = task.steps ?? []
  if (steps.length === 0) return ''
  const done = steps.filter((s) => s.status === 'done').length
  const current = steps.find((s) => s.status === 'in_progress')
  if (current) return `${done}/${steps.length} · 当前：${current.title}`
  if (done === steps.length) return `${done}/${steps.length} 已完成`
  return `${done}/${steps.length}`
}

// --- Latest run (compact status badge on the card; result text lives in the drawer) ---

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

// --- Card lifecycle actions (blocked Resume/Restart, archive, reopen) ---
//
// In-flight guards + inline errors, mirroring the review actions pattern.

/** IDs of tasks with a lifecycle POST in flight (button spinner; blocks double submits). */
const busyTasks = ref(new Set<string>())
/** Task ID → lifecycle action error message (shown inline). */
const lifecycleErrors = ref(new Map<string, string>())

/** A blocked task with an assignee can be requeued from scratch (Restart):
 * the backend resets step progress and the assignee re-plans. */
function canRestart(task: Task): boolean {
  return task.status === 'blocked' && !!task.assigned_to
}

/** Resume additionally requires step progress: the next attempt
 * replays the done-step results instead of re-running those steps. */
function canResume(task: Task): boolean {
  return canRestart(task) && (task.steps ?? []).some((s) => s.status === 'done')
}

/** When the latest run failed or was interrupted, continuing is the obvious
 * recovery — skip the confirmation modal in that case. */
function resumeNeedsConfirm(task: Task): boolean {
  const s = task.latest_run?.status
  return s !== 'failed' && s !== 'interrupted'
}

/** Queued action awaiting the ConfirmDialog (restart always; resume unless the
 * latest run already failed/was interrupted). */
const confirming = ref<{ kind: 'resume' | 'restart'; task: Task } | null>(null)

const CONFIRM_META = {
  resume: {
    title: '继续任务',
    message: (t: Task) => `将从已完成的步骤之后继续执行「${t.title}」，已完成的步骤不会重做。`,
    confirmText: '继续',
  },
  restart: {
    title: '重新开始任务',
    message: (t: Task) => `将清空「${t.title}」的全部步骤进度并重新规划，已完成的步骤会重做。`,
    confirmText: '重新开始',
  },
} as const

function onResumeClick(task: Task) {
  if (resumeNeedsConfirm(task)) confirming.value = { kind: 'resume', task }
  else void runLifecycle(task, 'resume')
}

function onRestartClick(task: Task) {
  confirming.value = { kind: 'restart', task }
}

async function runLifecycle(task: Task, kind: 'resume' | 'restart') {
  if (busyTasks.value.has(task.id)) return
  busyTasks.value.add(task.id)
  lifecycleErrors.value.delete(task.id)
  try {
    if (kind === 'resume') await resumeTask(task.id)
    else await restartTask(task.id)
    await fetchAll(true)
  } catch (e) {
    lifecycleErrors.value.set(task.id, (e as Error).message)
  } finally {
    busyTasks.value.delete(task.id)
  }
}

/** Direct archive of a settled card (completed/cancelled): no confirmation. */
async function archiveCard(task: Task) {
  if (busyTasks.value.has(task.id)) return
  busyTasks.value.add(task.id)
  lifecycleErrors.value.delete(task.id)
  try {
    await archiveTask(task.id)
    await fetchAll(true)
  } catch (e) {
    lifecycleErrors.value.set(task.id, (e as Error).message)
  } finally {
    busyTasks.value.delete(task.id)
  }
}

/** Undo approval: review reopen moves a completed task back to review. */
async function reopenTask(task: Task) {
  if (busyTasks.value.has(task.id)) return
  busyTasks.value.add(task.id)
  lifecycleErrors.value.delete(task.id)
  try {
    await reviewTask(task.id, 'reopen')
    await fetchAll(true)
  } catch (e) {
    lifecycleErrors.value.set(task.id, (e as Error).message)
  } finally {
    busyTasks.value.delete(task.id)
  }
}

/** Restore: unarchive returns the task to its original column (read-only board only). */
async function unarchiveCard(task: Task) {
  if (busyTasks.value.has(task.id)) return
  busyTasks.value.add(task.id)
  lifecycleErrors.value.delete(task.id)
  try {
    await unarchiveTask(task.id)
    await fetchAll(true)
  } catch (e) {
    lifecycleErrors.value.set(task.id, (e as Error).message)
  } finally {
    busyTasks.value.delete(task.id)
  }
}

// --- Batch archive of the Done column ("Archive all completed") ---

const completedTasks = computed(() => tasks.value.filter((t) => t.status === 'completed'))
const batchArchiving = ref(false)
/** Inline count result shown under the column header, e.g. "Archived 2 items". */
const batchArchiveResult = ref('')

async function archiveAllCompleted() {
  if (batchArchiving.value) return
  const targets = completedTasks.value
  if (targets.length === 0) return
  batchArchiving.value = true
  batchArchiveResult.value = ''
  let ok = 0
  const failures: string[] = []
  for (const t of targets) {
    try {
      await archiveTask(t.id)
      ok++
    } catch (e) {
      failures.push(`「${t.title}」${(e as Error).message}`)
    }
  }
  // One silent refetch after the whole batch.
  await fetchAll(true)
  batchArchiving.value = false
  batchArchiveResult.value =
    failures.length === 0
      ? `已归档 ${ok} 项`
      : `已归档 ${ok} 项 · 失败 ${failures.length} 项：${failures.join('；')}`
}

// --- Reviewing in_review tasks (approve / reject) ---

/** Task IDs whose reject mini-form is expanded. */
const rejectingTasks = ref(new Set<string>())
/** Task ID → optional reject note draft. */
const rejectNotes = ref(new Map<string, string>())
/** Task IDs with a review POST in flight (guards double submits). */
const reviewingTasks = ref(new Set<string>())
/** Task ID → review error message (shown inline). */
const reviewErrors = ref(new Map<string, string>())

function toggleRejectForm(task: Task) {
  const next = new Set(rejectingTasks.value)
  if (next.has(task.id)) next.delete(task.id)
  else next.add(task.id)
  rejectingTasks.value = next
  reviewErrors.value.delete(task.id)
}

async function approveTask(task: Task) {
  if (reviewingTasks.value.has(task.id)) return
  reviewingTasks.value.add(task.id)
  reviewErrors.value.delete(task.id)
  try {
    await reviewTask(task.id, 'approve')
    await fetchAll(true)
  } catch (e) {
    reviewErrors.value.set(task.id, (e as Error).message)
  } finally {
    reviewingTasks.value.delete(task.id)
  }
}

async function rejectTask(task: Task) {
  if (reviewingTasks.value.has(task.id)) return
  reviewingTasks.value.add(task.id)
  reviewErrors.value.delete(task.id)
  try {
    const note = rejectNotes.value.get(task.id)?.trim() || undefined
    await reviewTask(task.id, 'reject', note)
    const next = new Set(rejectingTasks.value)
    next.delete(task.id)
    rejectingTasks.value = next
    rejectNotes.value.delete(task.id)
    await fetchAll(true)
  } catch (e) {
    reviewErrors.value.set(task.id, (e as Error).message)
  } finally {
    reviewingTasks.value.delete(task.id)
  }
}
</script>

<template>
  <div class="flex flex-col gap-4 h-full p-6">
    <div class="flex items-center gap-2 flex-shrink-0">
      <LayoutDashboard class="w-5 h-5" />
      <h2 class="text-lg font-semibold">任务看板</h2>
      <!-- Board | Archived segmented toggle -->
      <div class="join ml-2" role="group" aria-label="看板视图切换">
        <button
          type="button"
          class="btn join-item btn-xs"
          :class="viewMode === 'board' ? 'btn-primary' : 'btn-ghost'"
          :aria-pressed="viewMode === 'board'"
          @click="viewMode = 'board'"
        >看板</button>
        <button
          type="button"
          class="btn join-item btn-xs"
          :class="viewMode === 'archived' ? 'btn-primary' : 'btn-ghost'"
          :aria-pressed="viewMode === 'archived'"
          @click="viewMode = 'archived'"
        >已归档</button>
      </div>
    </div>

    <div v-if="loading" class="flex justify-center py-12">
      <Loader2 class="w-6 h-6 animate-spin text-base-content/30" />
    </div>

    <div v-else class="flex gap-5 overflow-x-auto pb-4 flex-1 min-h-0">
      <!-- Kanban columns -->
      <div
        v-for="col in columns"
        :key="col.key"
        class="flex flex-col gap-3 min-w-[280px] flex-1"
      >
        <!-- Column header card -->
        <div class="card bg-base-200 shadow-sm">
          <div class="card-body px-4 py-3 flex flex-col gap-1.5">
            <div class="flex items-center gap-2">
              <span class="badge badge-sm" :class="col.color">{{ columnCount(col) }}</span>
              <span class="text-sm font-semibold">{{ col.label }}</span>
              <!-- Batch archive of settled cards (active board only) -->
              <button
                v-if="col.key === 'done' && !isArchivedView"
                type="button"
                class="btn btn-xs btn-ghost ml-auto"
                :disabled="batchArchiving || completedTasks.length === 0"
                @click="archiveAllCompleted"
              >
                <Loader2 v-if="batchArchiving" class="w-3 h-3 animate-spin" />
                归档全部已完成
              </button>
            </div>
            <div v-if="col.key === 'done' && !isArchivedView && batchArchiveResult" class="text-xs text-base-content/50">
              {{ batchArchiveResult }}
            </div>
          </div>
        </div>

        <!-- Column body -->
        <div class="flex flex-col gap-3 flex-1 overflow-y-auto pr-1">
          <div
            v-for="task in tasksByColumn(col)"
            :key="task.id"
            class="card bg-base-100 shadow-sm border border-base-300 hover:shadow-md transition-shadow"
          >
            <div class="card-body p-4 gap-2">
              <!-- Title (opens the detail drawer) + room jump icon -->
              <div class="flex items-start gap-1">
                <button
                  type="button"
                  class="flex-1 min-w-0 text-left text-sm font-medium line-clamp-2 hover:text-primary transition-colors"
                  :aria-label="`查看任务「${task.title}」`"
                  @click="openDrawer(task)"
                >{{ task.title }}</button>
                <button
                  v-if="task.room_id"
                  type="button"
                  class="btn btn-ghost btn-xs btn-circle shrink-0 -mr-2 -mt-1"
                  :aria-label="`进入房间「${roomName(task.room_id) || task.room_id}」`"
                  :title="`进入房间：${roomName(task.room_id) || task.room_id}`"
                  @click.stop="gotoRoom(task)"
                >
                  <MessageSquare class="w-3.5 h-3.5" />
                </button>
              </div>

              <!-- Description -->
              <div v-if="task.description" class="text-xs text-base-content/40 line-clamp-2">
                {{ task.description }}
              </div>

              <!-- Status sub-badge for merged columns -->
              <div class="flex items-center gap-2 flex-wrap">
                <span class="badge badge-xs" :class="priorityBadge(task.priority)">
                  {{ priorityLabel(task.priority) }}
                </span>
                <span v-if="isUnclaimed(task)" class="badge badge-xs badge-outline">待认领</span>
                <span v-if="task.status === 'blocked'" class="badge badge-xs badge-error">阻塞</span>
                <span v-if="task.status === 'cancelled'" class="badge badge-xs badge-neutral">已取消</span>
                <span v-if="task.assigned_to" class="text-xs text-base-content/50">
                  {{ corpStore.agentName(task.assigned_to) }}
                </span>
              </div>

              <!-- Who settles this card: the assignee's superior, or the human owner -->
              <div v-if="task.status === 'in_review' && !isArchivedView" class="text-xs text-base-content/60">
                审核人：{{ reviewerLabel(task) }}
              </div>

              <!-- Step progress line: "2/5 - current:xxx" / "5/5 done" -->
              <div v-if="stepProgress(task)" class="text-xs text-base-content/60 truncate">
                {{ stepProgress(task) }}
              </div>

              <!-- Room link (text) -->
              <div v-if="task.room_id && roomName(task.room_id)" class="flex items-center gap-1 text-xs text-primary/70">
                <MessageSquare class="w-3 h-3" />
                <span class="truncate">{{ roomName(task.room_id) }}</span>
              </div>

              <!-- Latest run: compact status badge only (result text lives in the drawer) -->
              <div v-if="task.latest_run">
                <span class="badge badge-xs gap-1 w-fit" :class="runBadge(task.latest_run.status)">
                  <Loader2 v-if="task.latest_run.status === 'running'" class="w-3 h-3 animate-spin" />
                  {{ runLabel(task.latest_run.status) }}
                </span>
              </div>

              <!-- Archived line (archived board only; cards there are read-only) -->
              <div v-if="task.archived_at" class="text-xs text-base-content/40">
                {{ archivedLabel(task) }}
              </div>

              <template v-if="!isArchivedView">
                <!-- Review actions: approve / reject (with inline note mini-form) -->
                <div v-if="task.status === 'in_review'" class="flex flex-col gap-2">
                  <div v-if="!rejectingTasks.has(task.id)" class="flex items-center gap-2">
                    <button
                      type="button"
                      class="btn btn-xs btn-primary"
                      :disabled="reviewingTasks.has(task.id)"
                      @click.stop="approveTask(task)"
                    >
                      <Loader2 v-if="reviewingTasks.has(task.id)" class="w-3 h-3 animate-spin" />
                      通过
                    </button>
                    <button
                      type="button"
                      class="btn btn-xs btn-outline"
                      :disabled="reviewingTasks.has(task.id)"
                      @click.stop="toggleRejectForm(task)"
                    >
                      退回
                    </button>
                  </div>
                  <div v-else class="flex items-center gap-2">
                    <input
                      :value="rejectNotes.get(task.id) ?? ''"
                      type="text"
                      class="input input-sm input-ghost flex-1 text-xs"
                      placeholder="退回原因（可选）"
                      @input="rejectNotes.set(task.id, ($event.target as HTMLInputElement).value)"
                      @keydown.enter="rejectTask(task)"
                    />
                    <button
                      type="button"
                      class="btn btn-xs btn-error btn-outline"
                      :disabled="reviewingTasks.has(task.id)"
                      @click.stop="rejectTask(task)"
                    >
                      <Loader2 v-if="reviewingTasks.has(task.id)" class="w-3 h-3 animate-spin" />
                      确认退回
                    </button>
                    <button
                      type="button"
                      class="btn btn-xs btn-ghost"
                      :disabled="reviewingTasks.has(task.id)"
                      @click.stop="toggleRejectForm(task)"
                    >取消</button>
                  </div>
                </div>
                <div
                  v-if="reviewErrors.has(task.id)"
                  class="rounded-md border border-error/30 bg-error/10 px-2.5 py-1.5 text-xs text-error"
                >
                  操作失败：{{ reviewErrors.get(task.id) }}
                </div>

                <!-- Blocked: Resume (with step progress) + Restart -->
                <div v-if="canRestart(task)" class="flex items-center gap-2">
                  <button
                    v-if="canResume(task)"
                    type="button"
                    class="btn btn-xs btn-primary"
                    :disabled="busyTasks.has(task.id)"
                    @click.stop="onResumeClick(task)"
                  >
                    <Loader2 v-if="busyTasks.has(task.id)" class="w-3 h-3 animate-spin" />
                    继续
                  </button>
                  <button
                    type="button"
                    class="btn btn-xs btn-outline"
                    :disabled="busyTasks.has(task.id)"
                    @click.stop="onRestartClick(task)"
                  >
                    <Loader2 v-if="busyTasks.has(task.id)" class="w-3 h-3 animate-spin" />
                    重新开始
                  </button>
                </div>
                <div
                  v-if="lifecycleErrors.has(task.id)"
                  class="rounded-md border border-error/30 bg-error/10 px-2.5 py-1.5 text-xs text-error"
                >
                  操作失败：{{ lifecycleErrors.get(task.id) }}
                </div>

                <!-- Settled cards: Archive (direct) + Undo approval (completed only) -->
                <div
                  v-if="task.status === 'completed' || task.status === 'cancelled'"
                  class="flex items-center gap-2"
                >
                  <button
                    type="button"
                    class="btn btn-xs btn-outline"
                    :disabled="busyTasks.has(task.id)"
                    @click.stop="archiveCard(task)"
                  >
                    <Loader2 v-if="busyTasks.has(task.id)" class="w-3 h-3 animate-spin" />
                    归档
                  </button>
                  <button
                    v-if="task.status === 'completed'"
                    type="button"
                    class="btn btn-xs btn-ghost"
                    :disabled="busyTasks.has(task.id)"
                    @click.stop="reopenTask(task)"
                  >
                    撤销验收
                  </button>
                </div>
              </template>

              <!-- Archived board: single Restore action per card -->
              <div v-else class="flex items-center gap-2">
                <button
                  type="button"
                  class="btn btn-xs btn-outline"
                  :disabled="busyTasks.has(task.id)"
                  @click.stop="unarchiveCard(task)"
                >
                  <Loader2 v-if="busyTasks.has(task.id)" class="w-3 h-3 animate-spin" />
                  恢复
                </button>
              </div>
            </div>
          </div>

          <!-- Empty column -->
          <div
            v-if="tasksByColumn(col).length === 0"
            class="text-xs text-base-content/20 text-center py-6"
          >
            暂无任务
          </div>
        </div>
      </div>
    </div>

    <!-- Detail drawer: opened via the card title, one at a time -->
    <TaskDetailDrawer
      v-if="openTask"
      :task="openTask"
      @close="openTaskId = null"
      @changed="fetchAll(true)"
    />

    <!-- Continue / restart confirmation (restart always; resume unless the latest run failed) -->
    <ConfirmDialog
      v-if="confirming"
      :title="CONFIRM_META[confirming.kind].title"
      :message="CONFIRM_META[confirming.kind].message(confirming.task)"
      :confirm-text="CONFIRM_META[confirming.kind].confirmText"
      @cancel="confirming = null"
      @confirm="runLifecycle(confirming.task, confirming.kind); confirming = null"
    />
  </div>
</template>
