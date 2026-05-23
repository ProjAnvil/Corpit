<script setup lang="ts">
import { ref, computed, onMounted } from 'vue'
import type { Task, Room } from '@/types'
import { listTasks, listRooms } from '@/api/client'
import { useCorpStore } from '@/stores/corp'
import { useRouter } from 'vue-router'
import { LayoutDashboard, Loader2, MessageSquare } from 'lucide-vue-next'

const corpStore = useCorpStore()
const router = useRouter()

const tasks = ref<Task[]>([])
const rooms = ref<Room[]>([])
const loading = ref(false)

const columns: { key: string; statuses: string[]; label: string; color: string }[] = [
  { key: 'todo', statuses: ['created', 'assigned'], label: '待处理', color: 'badge-warning' },
  { key: 'doing', statuses: ['in_progress', 'blocked'], label: '进行中', color: 'badge-info' },
  { key: 'review', statuses: ['in_review'], label: '审核中', color: 'badge-accent' },
  { key: 'done', statuses: ['completed', 'cancelled'], label: '已完成', color: 'badge-success' },
]

onMounted(async () => {
  loading.value = true
  try {
    const [taskRes, roomRes] = await Promise.all([listTasks(), listRooms()])
    tasks.value = taskRes.items ?? []
    rooms.value = roomRes.rooms ?? []
  } catch {
    // silent
  } finally {
    loading.value = false
  }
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

function gotoRoom(task: Task) {
  if (task.room_id) {
    router.push(`/chat/${task.room_id}`)
  }
}
</script>

<template>
  <div class="flex flex-col gap-4 h-full p-6">
    <div class="flex items-center gap-2 flex-shrink-0">
      <LayoutDashboard class="w-5 h-5" />
      <h2 class="text-lg font-semibold">任务看板</h2>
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
          <div class="card-body px-4 py-3 flex-row items-center gap-2">
            <span class="badge badge-sm" :class="col.color">{{ columnCount(col) }}</span>
            <span class="text-sm font-semibold">{{ col.label }}</span>
          </div>
        </div>

        <!-- Column body -->
        <div class="flex flex-col gap-3 flex-1 overflow-y-auto pr-1">
          <div
            v-for="task in tasksByColumn(col)"
            :key="task.id"
            class="card bg-base-100 shadow-sm border border-base-300 hover:shadow-md transition-shadow cursor-pointer"
            @click="gotoRoom(task)"
          >
            <div class="card-body p-4 gap-2">
              <!-- Title -->
              <div class="text-sm font-medium line-clamp-2">{{ task.title }}</div>

              <!-- Description -->
              <div v-if="task.description" class="text-xs text-base-content/40 line-clamp-2">
                {{ task.description }}
              </div>

              <!-- Status sub-badge for merged columns -->
              <div class="flex items-center gap-2 flex-wrap">
                <span class="badge badge-xs" :class="priorityBadge(task.priority)">
                  {{ priorityLabel(task.priority) }}
                </span>
                <span v-if="task.status === 'blocked'" class="badge badge-xs badge-error">阻塞</span>
                <span v-if="task.status === 'cancelled'" class="badge badge-xs badge-neutral">已取消</span>
                <span v-if="task.assigned_to" class="text-xs text-base-content/50">
                  {{ corpStore.agentName(task.assigned_to) }}
                </span>
              </div>

              <!-- Room link -->
              <div v-if="task.room_id && roomName(task.room_id)" class="flex items-center gap-1 text-xs text-primary/70">
                <MessageSquare class="w-3 h-3" />
                <span class="truncate">{{ roomName(task.room_id) }}</span>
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
  </div>
</template>
