<script setup lang="ts">
/**
 * RoomLiveBar — compact "进行中" strip pinned between the room header and the
 * message panel. Shows the current room's tasks whose latest run is running
 * (fetched with a lightweight listTasks('in_progress') on room open and
 * refreshed on task.run_updated / task.steps_updated SSE). Collapsible and
 * hidden entirely when nothing is running; item click jumps to /tasks.
 */
import { ref, computed, onMounted, onUnmounted, watch } from 'vue'
import { useRouter } from 'vue-router'
import type { Task, SSEEvent } from '@/types'
import { listTasks } from '@/api/client'
import { useCorpStore } from '@/stores/corp'
import { useRoomsStore } from '@/stores/rooms'
import { ChevronDown, ChevronRight, LoaderCircle, ListTodo } from 'lucide-vue-next'

const props = defineProps<{
  roomId: string
}>()

const router = useRouter()
const corpStore = useCorpStore()
const roomsStore = useRoomsStore()

const runningTasks = ref<Task[]>([])
const expanded = ref(false)

/** "2/5" done count + the first in-progress step title, e.g. "2/4 · 当前：编写测试". */
function stepText(task: Task): string {
  const steps = task.steps ?? []
  if (steps.length === 0) return ''
  const done = steps.filter((s) => s.status === 'done').length
  const current = steps.find((s) => s.status === 'in_progress')
  if (current) return `${done}/${steps.length} · 当前：${current.title}`
  if (done === steps.length) return `${done}/${steps.length} 已完成`
  return `${done}/${steps.length}`
}

/** Background fetch of the room's running tasks; failures keep the previous list. */
async function fetchRunning() {
  try {
    const res = await listTasks('in_progress')
    runningTasks.value = (res.items ?? []).filter(
      (t) => t.room_id === props.roomId && t.latest_run?.status === 'running',
    )
  } catch {
    runningTasks.value = []
  }
}

const summary = computed(() => {
  const first = runningTasks.value[0]
  if (!first) return ''
  const agent = first.assigned_to ? `${corpStore.agentName(first.assigned_to)} ` : ''
  const steps = stepText(first)
  return `${agent}${first.title}${steps ? ` ${steps}` : ''}`
})

function gotoTasks() {
  router.push('/tasks')
}

/** SSE refresh window (ms): collapse a burst of task events into one fetch. */
const REFRESH_DEBOUNCE_MS = 300
let refreshTimer: number | null = null

function scheduleRefresh() {
  if (refreshTimer !== null) return
  refreshTimer = window.setTimeout(() => {
    refreshTimer = null
    void fetchRunning()
  }, REFRESH_DEBOUNCE_MS)
}

let unsubscribe: (() => void) | null = null

onMounted(() => {
  void fetchRunning()
  unsubscribe = roomsStore.subscribeEvents((evt: SSEEvent) => {
    if (evt.type !== 'task.run_updated' && evt.type !== 'task.steps_updated') return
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

// Room switch: re-derive the strip for the new room and collapse it.
watch(
  () => props.roomId,
  () => {
    expanded.value = false
    void fetchRunning()
  },
)
</script>

<template>
  <section
    v-if="runningTasks.length > 0"
    aria-label="本房间进行中的任务"
    class="border-b border-base-300 bg-base-200 text-xs shrink-0"
  >
    <!-- Summary row: toggles the expanded list -->
    <button
      type="button"
      class="w-full flex items-center gap-2 px-4 py-1.5 hover:bg-base-300/50 transition-colors text-left"
      :aria-expanded="expanded"
      @click="expanded = !expanded"
    >
      <LoaderCircle class="w-3.5 h-3.5 animate-spin text-info shrink-0" />
      <span class="font-medium shrink-0">进行中 {{ runningTasks.length }}</span>
      <span class="text-base-content/60 truncate">{{ summary }}</span>
      <ChevronDown v-if="expanded" class="w-3.5 h-3.5 shrink-0 ml-auto text-base-content/40" />
      <ChevronRight v-else class="w-3.5 h-3.5 shrink-0 ml-auto text-base-content/40" />
    </button>

    <!-- Expanded rows: one per running task, click jumps to the board -->
    <ul v-if="expanded" class="flex flex-col">
      <li v-for="task in runningTasks" :key="task.id">
        <button
          type="button"
          class="w-full flex items-center gap-2 px-4 py-1.5 hover:bg-base-300/50 transition-colors text-left"
          :aria-label="`查看任务「${task.title}」`"
          @click="gotoTasks"
        >
          <ListTodo class="w-3.5 h-3.5 shrink-0 text-info" />
          <span class="font-medium shrink-0">
            {{ task.assigned_to ? corpStore.agentName(task.assigned_to) : '' }}
          </span>
          <span class="truncate">{{ task.title }}</span>
          <span v-if="stepText(task)" class="text-base-content/60 shrink-0">{{ stepText(task) }}</span>
        </button>
      </li>
    </ul>
  </section>
</template>
