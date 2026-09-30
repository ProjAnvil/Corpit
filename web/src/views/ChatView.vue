<script setup lang="ts">
import { ref, watch, computed } from 'vue'
import { useRoute } from 'vue-router'
import { useRoomsStore } from '@/stores/rooms'
import { useCorpStore } from '@/stores/corp'
import { useToastStore } from '@/stores/toast'
import ChatPanel from '@/components/ChatPanel.vue'
import MembersPanel from '@/components/MembersPanel.vue'
import AgentSettingsPanel from '@/components/AgentSettingsPanel.vue'
import { orchestrationLabel } from '@/utils/orchestration'
import { MessageSquarePlus, UsersRound, Bot, Search, X, MoreVertical } from 'lucide-vue-next'
import type { Component } from 'vue'
import type { Message } from '@/types'
import { agentColor, roleIcon } from '@/utils/agentColor'

const route = useRoute()
const roomsStore = useRoomsStore()
const corpStore = useCorpStore()
const toastStore = useToastStore()

const showSearch = ref(false)
const searchQuery = ref('')
const searchResults = ref<Message[]>([])
const searching = ref(false)
const showAgentSettings = ref(false)

/** P2 需求2 — 跳转目标(seq 递增支持重复点击同一条)与更早页循环上限。 */
const jumpTarget = ref<{ id: string; seq: number } | null>(null)
let jumpSeq = 0
const MAX_EARLIER_PAGES = 5

/** Load room when route changes */
watch(
  () => route.params.id as string | undefined,
  async (id) => {
    if (id) {
      await roomsStore.selectRoom(id)
      showSearch.value = false
      searchQuery.value = ''
      searchResults.value = []
      showAgentSettings.value = false
    }
  },
  { immediate: true },
)

/** Is this a direct chat? */
const isDirectChat = computed(() => {
  return roomsStore.currentRoom?.room_type === 'direct'
})

/** The agent id in a direct chat */
const directAgentId = computed(() => {
  if (!isDirectChat.value) return null
  return roomsStore.currentRoom?.purpose?.replace('direct:', '') ?? null
})

async function handleSearch() {
  const q = searchQuery.value.trim()
  if (!q || !roomsStore.currentRoom) return
  searching.value = true
  try {
    searchResults.value = await roomsStore.searchInRoom(roomsStore.currentRoom.id, q)
  } catch {
    searchResults.value = []
  } finally {
    searching.value = false
  }
}

function closeSearch() {
  showSearch.value = false
  searchQuery.value = ''
  searchResults.value = []
}

/**
 * P2 需求2 — 搜索结果跳转:
 *  - 目标已在当前消息列表 → 直接跳;
 *  - 不在 → 循环 loadEarlierMessages(before 游标契约,上限 MAX_EARLIER_PAGES
 *    页)直到包含;某页无进展(如 has_more=false 的空页,已无更早)则提前
 *    放弃;仍没有 → info toast。
 * 跳转 = 传 jumpTarget 给 ChatPanel(锚点滚动 + ~2s ring 高亮)。
 */
async function jumpToMessage(msg: Message) {
  const roomId = roomsStore.currentRoom?.id
  if (!roomId) return
  const isLoaded = () => roomsStore.messages.some((m) => m.id === msg.id)

  if (!isLoaded()) {
    for (let i = 0; i < MAX_EARLIER_PAGES && !isLoaded(); i++) {
      const before = roomsStore.messages.length
      await roomsStore.loadEarlierMessages(roomId)
      if (roomsStore.messages.length === before) break // 无进展,不必空转
    }
  }
  if (!isLoaded()) {
    toastStore.push('消息较早，未能定位', 'info')
    return
  }
  jumpTarget.value = { id: msg.id, seq: ++jumpSeq }
}

/**
 * P2 需求2(可选增强)— 把命中片段切成段落,渲染时用 <mark> 高亮。
 */
function matchSegments(content: string, query: string): { text: string; hit: boolean }[] {
  const needle = query.trim().toLowerCase()
  if (!needle) return [{ text: content, hit: false }]
  const haystack = content.toLowerCase()
  const segments: { text: string; hit: boolean }[] = []
  let i = 0
  while (i < content.length) {
    const idx = haystack.indexOf(needle, i)
    if (idx === -1) {
      segments.push({ text: content.slice(i), hit: false })
      break
    }
    if (idx > i) segments.push({ text: content.slice(i, idx), hit: false })
    segments.push({ text: content.slice(idx, idx + needle.length), hit: true })
    i = idx + needle.length
  }
  return segments
}

/** Derive display name for the chat header */
function headerName(): string {
  const room = roomsStore.currentRoom
  if (!room) return ''
  if (room.room_type === 'direct' && room.purpose?.startsWith('direct:')) {
    const agentId = room.purpose.replace('direct:', '')
    return corpStore.agentName(agentId) || agentId
  }
  return room.name || '群聊'
}

function headerRole(): string {
  const room = roomsStore.currentRoom
  if (room?.room_type !== 'direct') return ''
  if (!room.purpose?.startsWith('direct:')) return ''
  const agentId = room.purpose.replace('direct:', '')
  const agent = corpStore.getAgent(agentId)
  return agent?.role ?? ''
}

function headerIcon(): Component {
  const room = roomsStore.currentRoom
  if (!room) return Bot
  if (room.room_type !== 'direct') return UsersRound
  if (!room.purpose?.startsWith('direct:')) return Bot
  const agentId = room.purpose.replace('direct:', '')
  const agent = corpStore.getAgent(agentId)
  if (!agent) return Bot
  return roleIcon(agent.role)
}

function headerColor(): string {
  const room = roomsStore.currentRoom
  if (room?.room_type !== 'direct') return 'bg-accent/20 text-accent'
  if (!room.purpose?.startsWith('direct:')) return 'bg-accent/20 text-accent'
  const agentId = room.purpose.replace('direct:', '')
  return agentColor(agentId)
}
</script>

<template>
  <!-- Empty state -->
  <div v-if="!route.params.id" class="flex flex-col items-center justify-center h-full text-base-content/20">
    <MessageSquarePlus class="w-16 h-16 mb-4" />
    <p class="text-lg font-medium">选择一个对话开始聊天</p>
    <p class="text-sm mt-1">从左侧选择一个成员或群聊</p>
  </div>

  <!-- Loading:首次进入(没有可保留的内容)才全屏 spinner -->
  <div v-else-if="roomsStore.loading && !roomsStore.currentRoom" class="flex items-center justify-center h-full">
    <span class="loading loading-spinner loading-lg text-primary"></span>
  </div>

  <!-- Chat view -->
  <div v-else-if="roomsStore.currentRoom" class="flex h-full relative">
    <!-- P2 需求7 — 切房进度条:保留当前内容,只在顶部显示 2px 进度条 -->
    <div
      v-if="roomsStore.loading"
      data-testid="room-loading-bar"
      class="absolute top-0 left-0 right-0 h-0.5 z-50 overflow-hidden bg-base-300/40"
      role="progressbar"
      aria-label="正在加载房间"
    >
      <div class="h-full w-1/3 bg-primary rounded-full room-loading-slide"></div>
    </div>
    <!-- Main chat area -->
    <div class="flex flex-col flex-1 min-w-0">
      <!-- Chat header -->
      <div class="flex items-center gap-3 px-6 py-3 border-b border-base-300 bg-base-100 shrink-0">
        <div class="avatar placeholder">
          <div class="w-9 rounded-full flex items-center justify-center" :class="headerColor()">
            <component :is="headerIcon()" class="w-4.5 h-4.5" />
          </div>
        </div>
        <div class="flex-1">
          <div class="text-sm font-semibold">{{ headerName() }}</div>
          <div v-if="headerRole()" class="text-[11px] text-base-content/40">{{ headerRole() }}</div>
          <div v-else-if="roomsStore.isGroupChat" class="text-[11px] text-base-content/40 flex items-center gap-1.5">
            <span>{{ roomsStore.members.length }} 位成员</span>
            <!-- P2 需求6 — 编排模式徽章(字段缺失/未知回退见 utils/orchestration.ts) -->
            <span
              v-if="orchestrationLabel(roomsStore.currentRoom.orchestration_mode)"
              data-testid="orchestration-badge"
              class="badge badge-ghost badge-xs badge-outline whitespace-nowrap"
              :title="`编排模式：${orchestrationLabel(roomsStore.currentRoom.orchestration_mode)}`"
            >
              编排：{{ orchestrationLabel(roomsStore.currentRoom.orchestration_mode) }}
            </span>
          </div>
        </div>
        <!-- Header actions -->
        <div class="flex items-center gap-1">
          <button
            class="btn btn-ghost btn-sm btn-circle"
            :class="showSearch ? 'text-primary' : ''"
            title="搜索消息"
            @click="showSearch = !showSearch"
          >
            <Search class="w-4 h-4" />
          </button>
          <button
            v-if="isDirectChat"
            class="btn btn-ghost btn-sm btn-circle"
            :class="showAgentSettings ? 'text-primary' : ''"
            title="Agent 设置"
            @click="showAgentSettings = !showAgentSettings"
          >
            <MoreVertical class="w-4 h-4" />
          </button>
        </div>
      </div>

      <!-- Search bar (collapsible) -->
      <div v-if="showSearch" class="flex items-center gap-2 px-4 py-2 border-b border-base-300 bg-base-100">
        <Search class="w-4 h-4 text-base-content/40 shrink-0" />
        <input
          v-model="searchQuery"
          type="text"
          class="input input-sm input-ghost flex-1 text-sm"
          placeholder="搜索消息内容..."
          @keydown.enter="handleSearch"
        />
        <span v-if="searching" class="loading loading-spinner loading-xs"></span>
        <span v-else-if="searchResults.length > 0" class="text-xs text-base-content/40">
          {{ searchResults.length }} 条结果
        </span>
        <button class="btn btn-ghost btn-xs btn-circle" @click="closeSearch">
          <X class="w-3.5 h-3.5" />
        </button>
      </div>

      <!-- Search results overlay -->
      <div v-if="showSearch && searchResults.length > 0" class="max-h-60 overflow-y-auto border-b border-base-300 bg-base-200/50">
        <div
          v-for="msg in searchResults"
          :key="msg.id"
          data-testid="search-result"
          class="flex flex-col gap-0.5 px-4 py-2 hover:bg-base-300 transition-colors cursor-pointer text-sm"
          @click="jumpToMessage(msg)"
        >
          <div class="flex items-center gap-2">
            <span class="font-medium text-xs">{{ corpStore.agentName(msg.sender_id) }}</span>
            <span class="text-[10px] text-base-content/30">{{ new Date(msg.created_at).toLocaleString() }}</span>
          </div>
          <div class="text-base-content/70 text-xs line-clamp-2">
            <template v-for="(seg, si) in matchSegments(msg.content, searchQuery)" :key="si">
              <mark v-if="seg.hit" class="bg-warning/30 text-base-content rounded-sm">{{ seg.text }}</mark>
              <template v-else>{{ seg.text }}</template>
            </template>
          </div>
        </div>
      </div>

      <!-- Chat panel -->
      <ChatPanel :room-id="roomsStore.currentRoom.id" :jump-target="jumpTarget" class="flex-1 min-h-0" />
    </div>

    <!-- Members panel (group chat only) -->
    <MembersPanel v-if="roomsStore.isGroupChat" />

    <!-- Agent settings panel (direct chat only) -->
    <AgentSettingsPanel
      v-if="showAgentSettings && isDirectChat && directAgentId"
      :agent-id="directAgentId"
      @close="showAgentSettings = false"
    />
  </div>
</template>

<style scoped>
/* P2 需求7 — 切房顶部 2px 进度条的不确定态滑动动画 */
@keyframes room-loading-slide {
  0% {
    transform: translateX(-100%);
  }
  100% {
    transform: translateX(400%);
  }
}

.room-loading-slide {
  animation: room-loading-slide 1.2s ease-in-out infinite;
}
</style>
