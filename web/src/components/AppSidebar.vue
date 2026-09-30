<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useCorpStore } from '@/stores/corp'
import { useRoomsStore } from '@/stores/rooms'
import { useToastStore } from '@/stores/toast'
import { useAgentActions } from '@/composables/useAgentActions'
import CreateRoomDialog from '@/components/CreateRoomDialog.vue'
import ConfirmDialog from '@/components/ConfirmDialog.vue'
import { Plus, UsersRound, Search, Trash2, X, AlertCircle } from 'lucide-vue-next'
import { agentColor, roleIcon } from '@/utils/agentColor'
import { roomAttention, attributedRooms, type RoomAttentionContext } from '@/utils/roomAttention'

const route = useRoute()
const router = useRouter()
const corpStore = useCorpStore()
const roomsStore = useRoomsStore()
const toastStore = useToastStore()
const showCreateRoom = ref(false)
const searchQuery = ref('')

const { batchDeleteMode, selectedForDelete, openCreate, enterBatchDelete, exitBatchDelete, toggleSelect } = useAgentActions()

/** Are we on the agents management page? */
const isAgentsRoute = computed(() => route.path.startsWith('/agents'))

const filteredAgents = computed(() => {
  if (!searchQuery.value.trim()) return corpStore.agents
  const q = searchQuery.value.toLowerCase()
  return corpStore.agents.filter(
    (a) => a.name.toLowerCase().includes(q) || a.role.toLowerCase().includes(q),
  )
})

/** Agents grouped by department (for agents route). */
const groupedAgents = computed(() => {
  const map = new Map<string, typeof corpStore.agents>()
  for (const agent of filteredAgents.value) {
    const dept = corpStore.departments.find((d) => d.id === agent.dept_id)
    const key = dept?.name ?? '未分配'
    if (!map.has(key)) map.set(key, [])
    const group = map.get(key)
    if (group) group.push(agent)
  }
  return map
})

function statusColor(status: string): string {
  switch (status) {
    case 'idle': return 'bg-success'
    case 'thinking': return 'bg-warning animate-pulse'
    case 'speaking': return 'bg-info animate-pulse'
    default: return 'bg-base-content/20'
  }
}

function agentUnread(agentId: string): number {
  const room = roomsStore.findDirectRoom(agentId)
  return room?.unread_count ?? 0
}

function previewText(roomId: string): string {
  const preview = roomsStore.lastMessages.get(roomId)
  if (!preview) return ''
  const name = corpStore.agentName(preview.sender_id)
  const text = preview.content.length > 30
    ? preview.content.slice(0, 30) + '...'
    : preview.content
  return `${name}: ${text}`
}

function agentPreview(agentId: string): string {
  const room = roomsStore.findDirectRoom(agentId)
  if (!room) return ''
  return previewText(room.id)
}

async function openChat(agentId: string) {
  const room = await roomsStore.openDirectChat(agentId)
  router.push(`/chat/${room.id}`)
}

function openAgentDetail(agentId: string) {
  router.push(`/agents/${agentId}`)
}

function handleAgentClick(agentId: string) {
  if (isAgentsRoute.value) {
    openAgentDetail(agentId)
  } else {
    openChat(agentId)
  }
}

function isActiveRoom(roomId: string) {
  return route.params.id === roomId
}

// ---------------------------------------------------------------------
// 房间 attention 指示(需求2):把 rooms store 的瞬态状态投影成
// utils/roomAttention 的纯函数上下文,直聊与群聊条目共用同一份归属逻辑。
// ---------------------------------------------------------------------

/** 直聊房成员可从 purpose 推出;当前房成员来自 store.members(仅当前房有)。 */
const membersByRoom = computed(() => {
  const map = new Map<string, string[]>()
  for (const room of roomsStore.rooms) {
    if (room.room_type === 'direct' && room.purpose?.startsWith('direct:')) {
      map.set(room.id, [room.purpose.slice('direct:'.length)])
    }
  }
  if (roomsStore.currentRoom) {
    map.set(roomsStore.currentRoom.id, roomsStore.members.map((m) => m.agent_id))
  }
  return map
})

/** streamingMessages 派生:roomId → 正在流式输出的 agent 集合。 */
const streamingByRoom = computed(() => {
  const map = new Map<string, Set<string>>()
  for (const entry of roomsStore.streamingMessages.values()) {
    if (!entry.agentId) continue
    let set = map.get(entry.roomId)
    if (!set) {
      set = new Set()
      map.set(entry.roomId, set)
    }
    set.add(entry.agentId)
  }
  return map
})

const attentionCtx = computed<RoomAttentionContext>(() => ({
  pendingApprovals: roomsStore.pendingApprovals,
  thinkingByRoom: roomsStore.thinkingByRoom,
  streamingByRoom: streamingByRoom.value,
  membersByRoom: membersByRoom.value,
  streamingMessages: roomsStore.streamingMessages,
}))

type AttentionKind = 'pending' | 'failures' | 'active' | null

/** 单个房间的 attention 指示:pending 红点 > failures 叹号 > active spinner,只显示一个。 */
function attentionKind(roomId: string | undefined): AttentionKind {
  if (!roomId) return null
  const a = roomAttention(roomId, attentionCtx.value)
  if (a.pendingApprovals > 0) return 'pending'
  if (a.failures > 0) return 'failures'
  if (a.active) return 'active'
  return null
}

/** Agent 直聊房 id(无直聊房时无指示)。 */
function directRoomId(agentId: string): string | undefined {
  return roomsStore.findDirectRoom(agentId)?.id
}

// ---------------------------------------------------------------------
// 非当前房间审批 toast(需求3):常驻的 AppSidebar watch
// pendingApprovals,新增条目若不归属当前房 → info toast。同一 id 只提示一次。
// ---------------------------------------------------------------------

const notifiedApprovalIds = new Set<string>()
// 挂载时已存在的审批视为"已见过"(如断线重连对账重建),不补发 toast。
for (const id of roomsStore.pendingApprovals.keys()) notifiedApprovalIds.add(id)

watch(
  () => roomsStore.pendingApprovals,
  (pending) => {
    for (const [id, approval] of pending) {
      if (notifiedApprovalIds.has(id)) continue
      notifiedApprovalIds.add(id)
      // 已决的审批再次出现(SSE 竞态/重连)不需要提示
      if (roomsStore.resolvedApprovals.has(id)) continue
      const rooms = attributedRooms(approval, attentionCtx.value)
      const currentId = roomsStore.currentRoom?.id
      if (currentId && rooms.includes(currentId)) continue
      const name = approval.agent_name || corpStore.agentName(approval.agent_id)
      toastStore.push(`${name} 请求批准使用 ${approval.tool_name}`, 'info')
    }
  },
  { deep: true },
)

function isActiveAgent(agentId: string) {
  return isAgentsRoute.value && route.params.id === agentId
}

function isActiveAgentChat(agentId: string) {
  if (isAgentsRoute.value) return false
  const room = roomsStore.findDirectRoom(agentId)
  return room != null && isActiveRoom(room.id)
}

function onRoomCreated(roomId: string) {
  router.push(`/chat/${roomId}`)
}

// ---------------------------------------------------------------------
// 删群聊确认 modal(需求5):原生 confirm() → daisyUI ConfirmDialog。
// ---------------------------------------------------------------------

const deleteTargetRoomId = ref<string | null>(null)

function handleDeleteRoom(roomId: string, e: Event) {
  e.stopPropagation()
  deleteTargetRoomId.value = roomId
}

async function confirmDeleteRoom() {
  const roomId = deleteTargetRoomId.value
  if (!roomId) return
  deleteTargetRoomId.value = null
  await roomsStore.deleteRoom(roomId)
  if (route.params.id === roomId) {
    router.push('/')
  }
}
</script>

<template>
  <aside class="w-64 min-w-64 bg-base-200 border-r border-base-300 flex flex-col h-full">
    <!-- Search -->
    <div class="px-3 pt-3 pb-1 shrink-0">
      <label class="input input-bordered input-sm flex items-center gap-2 bg-base-100">
        <Search class="w-3.5 h-3.5 opacity-40" />
        <input v-model="searchQuery" type="text" class="grow text-xs" placeholder="搜索..." />
      </label>
    </div>

    <!-- Scrollable content -->
    <div class="flex-1 overflow-y-auto">
      <!-- ========== AGENTS ROUTE: group by department ========== -->
      <template v-if="isAgentsRoute">
        <div v-for="[dept, agents] in groupedAgents" :key="dept" class="px-2 pt-2">
          <div class="text-[10px] font-semibold text-base-content/30 uppercase tracking-widest px-2 pb-1">
            {{ dept }}
          </div>
          <button
            v-for="agent in agents"
            :key="agent.id"
            class="w-full flex items-center gap-2.5 px-2 py-1.5 rounded-lg transition-colors text-left"
            :class="[
              batchDeleteMode && selectedForDelete.has(agent.id)
                ? 'bg-error/10 text-error'
                : isActiveAgent(agent.id)
                  ? 'bg-primary/10 text-primary'
                  : 'hover:bg-base-300',
            ]"
            @click="batchDeleteMode ? toggleSelect(agent.id) : handleAgentClick(agent.id)"
          >
            <!-- Checkbox in batch mode -->
            <input
              v-if="batchDeleteMode"
              type="checkbox"
              class="checkbox checkbox-error checkbox-xs shrink-0"
              :checked="selectedForDelete.has(agent.id)"
              @click.stop
              @change="toggleSelect(agent.id)"
            />
            <div class="relative shrink-0">
              <div class="avatar placeholder">
                <div class="w-8 rounded-full flex items-center justify-center" :class="agentColor(agent.id)">
                  <component :is="roleIcon(agent.role)" class="w-4 h-4" />
                </div>
              </div>
              <div
                class="absolute -bottom-0.5 -right-0.5 w-2.5 h-2.5 rounded-full border-2 border-base-200"
                :class="statusColor(agent.status)"
              ></div>
            </div>
            <div class="flex-1 min-w-0">
              <div class="text-sm font-medium truncate">{{ agent.name }}</div>
              <div class="text-[10px] text-base-content/40 truncate">{{ agent.role }}</div>
            </div>
          </button>
        </div>
        <div v-if="corpStore.agents.length === 0" class="text-xs text-base-content/20 px-4 py-6 text-center">
          暂无 Agent
        </div>
      </template>

      <!-- ========== CHAT ROUTE: contacts + group rooms ========== -->
      <template v-else>
        <!-- Agents -->
        <div class="px-2 pt-2">
          <div class="text-[10px] font-semibold text-base-content/30 uppercase tracking-widest px-2 pb-1">
            成员
          </div>
          <button
            v-for="agent in filteredAgents"
            :key="agent.id"
            class="w-full flex items-center gap-2.5 px-2 py-1.5 rounded-lg transition-colors text-left"
            :class="isActiveAgentChat(agent.id)
              ? 'bg-primary/10 text-primary'
              : 'hover:bg-base-300'"
            @click="handleAgentClick(agent.id)"
          >
            <div class="relative shrink-0">
              <div class="avatar placeholder">
                <div class="w-8 rounded-full flex items-center justify-center" :class="agentColor(agent.id)">
                  <component :is="roleIcon(agent.role)" class="w-4 h-4" />
                </div>
              </div>
              <div
                class="absolute -bottom-0.5 -right-0.5 w-2.5 h-2.5 rounded-full border-2 border-base-200"
                :class="statusColor(agent.status)"
              ></div>
              <span
                v-if="agentUnread(agent.id) > 0"
                class="absolute -top-1 -right-1 min-w-4 h-4 flex items-center justify-center bg-error text-error-content text-[10px] font-bold rounded-full px-1"
              >
                {{ agentUnread(agent.id) > 99 ? '99+' : agentUnread(agent.id) }}
              </span>
            </div>
            <!-- attention 指示:pending 红点 > failures 叹号 > active spinner -->
            <span
              v-if="attentionKind(directRoomId(agent.id)) === 'pending'"
              data-testid="attention-pending"
              class="w-2 h-2 rounded-full bg-error shrink-0"
              title="有待审批请求"
            ></span>
            <span
              v-else-if="attentionKind(directRoomId(agent.id)) === 'failures'"
              data-testid="attention-failures"
              class="badge badge-warning badge-xs shrink-0 p-1"
              title="有失败的消息"
            >
              <AlertCircle class="w-3 h-3" />
            </span>
            <span
              v-else-if="attentionKind(directRoomId(agent.id)) === 'active'"
              data-testid="attention-active"
              class="loading loading-xs loading-spinner text-info shrink-0"
              title="工作中"
            ></span>
            <div class="flex-1 min-w-0">
              <div class="text-sm font-medium truncate">{{ agent.name }}</div>
              <div class="text-[10px] text-base-content/40 truncate">{{ agentPreview(agent.id) || agent.role }}</div>
            </div>
          </button>
        </div>

        <!-- Group chats -->
        <div class="px-2 pt-3 pb-2">
          <div class="flex items-center justify-between px-2 pb-1">
            <span class="text-[10px] font-semibold text-base-content/30 uppercase tracking-widest">群聊</span>
            <button
              class="btn btn-ghost btn-xs btn-circle"
              @click="showCreateRoom = true"
              title="创建群聊"
            >
              <Plus class="w-3.5 h-3.5" />
            </button>
          </div>
          <!-- 外层用 div[role=button] 而非 button:行内嵌删除按钮,button 嵌套
               button 是非法 HTML(vite 编译告警),div 挂键盘事件保留可达性。 -->
          <div
            v-for="room in roomsStore.groupRooms"
            :key="room.id"
            role="button"
            tabindex="0"
            class="w-full flex items-center gap-2.5 px-2 py-1.5 rounded-lg transition-colors text-left group cursor-pointer"
            :class="isActiveRoom(room.id) ? 'bg-primary/10 text-primary' : 'hover:bg-base-300'"
            @click="router.push(`/chat/${room.id}`)"
            @keydown.enter.prevent="router.push(`/chat/${room.id}`)"
            @keydown.space.prevent="router.push(`/chat/${room.id}`)"
          >
            <div class="avatar placeholder shrink-0 relative">
              <div class="w-8 rounded-full bg-accent/20 text-accent flex items-center justify-center">
                <UsersRound class="w-4 h-4" />
              </div>
              <span
                v-if="room.unread_count && room.unread_count > 0"
                class="absolute -top-1 -right-1 min-w-4 h-4 flex items-center justify-center bg-error text-error-content text-[10px] font-bold rounded-full px-1"
              >
                {{ room.unread_count > 99 ? '99+' : room.unread_count }}
              </span>
            </div>
            <!-- attention 指示:pending 红点 > failures 叹号 > active spinner -->
            <span
              v-if="attentionKind(room.id) === 'pending'"
              data-testid="attention-pending"
              class="w-2 h-2 rounded-full bg-error shrink-0"
              title="有待审批请求"
            ></span>
            <span
              v-else-if="attentionKind(room.id) === 'failures'"
              data-testid="attention-failures"
              class="badge badge-warning badge-xs shrink-0 p-1"
              title="有失败的消息"
            >
              <AlertCircle class="w-3 h-3" />
            </span>
            <span
              v-else-if="attentionKind(room.id) === 'active'"
              data-testid="attention-active"
              class="loading loading-xs loading-spinner text-info shrink-0"
              title="工作中"
            ></span>
            <div class="flex-1 min-w-0">
              <div class="text-sm font-medium truncate">{{ room.name }}</div>
              <div class="text-[10px] text-base-content/40 truncate">{{ previewText(room.id) || room.purpose }}</div>
            </div>
            <button
              class="btn btn-ghost btn-xs btn-circle opacity-0 group-hover:opacity-60 hover:opacity-100! hover:text-error shrink-0"
              title="删除群聊"
              @click="handleDeleteRoom(room.id, $event)"
            >
              <Trash2 class="w-3 h-3" />
            </button>
          </div>
          <div v-if="roomsStore.groupRooms.length === 0" class="text-xs text-base-content/20 px-2 py-2 text-center">
            暂无群聊
          </div>
        </div>
      </template>
    </div>

    <!-- Agent action buttons pinned to bottom -->
    <div v-if="isAgentsRoute" class="px-3 py-2 border-t border-base-300 shrink-0 flex gap-2">
      <button
        v-if="!batchDeleteMode"
        class="btn btn-primary btn-xs flex-1 gap-1"
        @click="openCreate"
      >
        <Plus class="w-3.5 h-3.5" />
        新增成员
      </button>
      <button
        v-if="!batchDeleteMode"
        class="btn btn-outline btn-error btn-xs flex-1 gap-1"
        @click="enterBatchDelete"
      >
        <Trash2 class="w-3.5 h-3.5" />
        删除成员
      </button>
      <button
        v-if="batchDeleteMode"
        class="btn btn-ghost btn-xs flex-1 gap-1"
        @click="exitBatchDelete"
      >
        <X class="w-3.5 h-3.5" />
        取消选择
      </button>
      <span v-if="batchDeleteMode" class="text-xs text-base-content/50 self-center">
        已选 {{ selectedForDelete.size }}
      </span>
    </div>

    <CreateRoomDialog
      v-if="showCreateRoom"
      @close="showCreateRoom = false"
      @created="onRoomCreated"
    />

    <ConfirmDialog
      v-if="deleteTargetRoomId"
      title="删除群聊"
      message="将删除该群聊及其全部历史消息，此操作不可恢复。"
      confirm-text="删除"
      @cancel="deleteTargetRoomId = null"
      @confirm="confirmDeleteRoom"
    />
  </aside>
</template>
