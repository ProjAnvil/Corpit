<script setup lang="ts">
import { ref, watch } from 'vue'
import { useCorpStore } from '@/stores/corp'
import { useRoomsStore } from '@/stores/rooms'
import { X, Check, GripVertical, ChevronUp, ChevronDown } from 'lucide-vue-next'
import type { ChatOrchestrationMode, OrchestrationConfig } from '@/types'
import { levelRank } from '@/utils/agentLevel'

const emit = defineEmits<{
  close: []
  created: [roomId: string]
}>()

const corpStore = useCorpStore()
const roomsStore = useRoomsStore()

const name = ref('')
const purpose = ref('')
const selectedAgents = ref<string[]>([])
const creating = ref(false)
const error = ref('')

// --- Orchestration mode (DSN_27 §4.9.1) ---
// freeform is further split into event_driven / auto (reusing the legacy
// scheduler-mode radio).
const orchestrationMode = ref<ChatOrchestrationMode>('freeform')
const schedulerType = ref<'event_driven' | 'auto'>('event_driven')

// --- Sequential config ---
// ref<number | undefined>: v-model.number writes undefined when the input is cleared.
const seqAgentOrder = ref<string[]>([])
const seqRounds = ref<number | undefined>(1)

// --- Handoff config ---
const handoffIdleLimit = ref<number | undefined>(2)

// --- GroupChat config ---
const gcSelectionFunc = ref<'perception' | 'round_robin'>('perception')
const gcSelectPerTurn = ref<number | undefined>(1)

/**
 * Agent level → sort weight is maintained centrally in @/utils/agentLevel
 * (extracted in DSN_29 §8.4). levelRank is imported from that module; see the
 * util for LEVEL_RANK / DEFAULT_LEVEL_RANK.
 */

/**
 * When selectedAgents changes, regenerate the default sequential order
 * (sorted by level). Manually dragged/adjusted order is preserved; re-sorting
 * happens only when agents are added or removed.
 *
 * Strategy: drop entries from the current seqAgentOrder that are no longer in
 * selectedAgents, then append newly added agents (ascending by level) at the
 * end. This preserves the user's ordering while placing newly selected agents
 * in a sensible position automatically.
 */
watch(
  selectedAgents,
  (newVal, oldVal) => {
    // Only adjust when the set changed (avoid firing on every drag)
    const oldSet = new Set(oldVal ?? [])
    const newSet = new Set(newVal)
    const changed =
      oldSet.size !== newSet.size ||
      newVal.some((id) => !oldSet.has(id))

    if (!changed) return

    // Keep still-selected entries, append newly added ones (sorted by level)
    const survivors = seqAgentOrder.value.filter((id) => newSet.has(id))
    const survivorsSet = new Set(survivors)
    const additions = newVal
      .filter((id) => !survivorsSet.has(id))
      .sort((a, b) => {
        const ra = levelRank(corpStore.getAgent(a)?.level ?? '')
        const rb = levelRank(corpStore.getAgent(b)?.level ?? '')
        if (ra !== rb) return ra - rb
        // Stable order by name within the same level
        return (corpStore.getAgent(a)?.name ?? '').localeCompare(corpStore.getAgent(b)?.name ?? '')
      })
    seqAgentOrder.value = [...survivors, ...additions]
  },
  { deep: true },
)

// When switching to sequential mode with an empty order, rebuild it from selectedAgents
watch(orchestrationMode, (mode) => {
  if (mode === 'sequential' && seqAgentOrder.value.length === 0 && selectedAgents.value.length > 0) {
    seqAgentOrder.value = [...selectedAgents.value].sort((a, b) => {
      const ra = levelRank(corpStore.getAgent(a)?.level ?? '')
      const rb = levelRank(corpStore.getAgent(b)?.level ?? '')
      if (ra !== rb) return ra - rb
      return (corpStore.getAgent(a)?.name ?? '').localeCompare(corpStore.getAgent(b)?.name ?? '')
    })
  }
})

function toggleAgent(id: string) {
  const idx = selectedAgents.value.indexOf(id)
  if (idx >= 0) {
    selectedAgents.value.splice(idx, 1)
  } else {
    selectedAgents.value.push(id)
  }
}

// --- Sequential order editing (native HTML5 drag-and-drop, no heavy deps) ---
const dragIndex = ref<number | null>(null)

function onDragStart(index: number, e: DragEvent) {
  dragIndex.value = index
  if (e.dataTransfer) {
    e.dataTransfer.effectAllowed = 'move'
    // Firefox requires setData before dragover fires
    e.dataTransfer.setData('text/plain', String(index))
  }
}

function onDragOver(e: DragEvent) {
  e.preventDefault()
  if (e.dataTransfer) e.dataTransfer.dropEffect = 'move'
}

function onDrop(target: number, e: DragEvent) {
  e.preventDefault()
  const from = dragIndex.value
  dragIndex.value = null
  if (from === null || from === target) return
  const arr = [...seqAgentOrder.value]
  // splice returns an array; destructuring yields string | undefined in strict TS
  const removed = arr.splice(from, 1)
  if (removed.length > 0) {
    arr.splice(target, 0, removed[0]!)
  }
  seqAgentOrder.value = arr
}

function moveSeqItem(index: number, delta: number) {
  const target = index + delta
  if (target < 0 || target >= seqAgentOrder.value.length) return
  const arr = [...seqAgentOrder.value]
  const tmp = arr[index]
  arr[index] = arr[target]!
  arr[target] = tmp!
  seqAgentOrder.value = arr
}

function agentName(id: string): string {
  return corpStore.getAgent(id)?.name ?? id.slice(0, 8)
}

// --- Submit logic (DSN §4.9.1) ---
// Fill only the fields the selected mode uses; omit the rest.
function buildOrchestrationConfig(): OrchestrationConfig | undefined {
  switch (orchestrationMode.value) {
    case 'freeform':
    case 'concurrent':
      // no extra config
      return undefined
    case 'sequential':
      return {
        agent_order: [...seqAgentOrder.value],
        rounds: seqRounds.value ?? 0,
      }
    case 'handoff':
      return {
        handoff_idle_limit: handoffIdleLimit.value ?? 2,
      }
    case 'groupchat': {
      const cfg: OrchestrationConfig = {
        selection_func: gcSelectionFunc.value,
      }
      if (gcSelectionFunc.value === 'round_robin') {
        cfg.select_per_turn = gcSelectPerTurn.value ?? 1
      }
      return cfg
    }
    default:
      return undefined
  }
}

async function handleCreate() {
  if (!name.value.trim()) {
    error.value = '请输入群聊名称'
    return
  }
  if (orchestrationMode.value === 'sequential' && selectedAgents.value.length < 2) {
    error.value = '严格链式需要至少选择 2 个 Agent'
    return
  }
  creating.value = true
  error.value = ''
  try {
    const room = await roomsStore.createRoom(
      name.value.trim(),
      purpose.value.trim(),
      selectedAgents.value,
      {
        schedulerType: schedulerType.value,
        orchestrationMode: orchestrationMode.value,
        orchestrationConfig: buildOrchestrationConfig(),
      },
    )
    emit('created', room.id)
    emit('close')
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    creating.value = false
  }
}

// --- UI metadata ---
interface ModeOption {
  value: ChatOrchestrationMode
  label: string
  hint: string
}

const MODE_OPTIONS: ModeOption[] = [
  { value: 'freeform', label: '自由涌现', hint: '感知层 + agent 自主 [PASS]，自然对话' },
  { value: 'sequential', label: '严格链式', hint: '按预设顺序 A→B→C 触发' },
  { value: 'concurrent', label: '并发扇出', hint: '全员同时发言一轮后聚合' },
  { value: 'handoff', label: '社交转交', hint: '@mention 转交发言权，跨轮独占' },
  { value: 'groupchat', label: '编排主导', hint: '可插拔选人策略（感知/轮询）' },
]
</script>

<template>
  <dialog class="modal modal-open">
    <div class="modal-box w-[520px] max-w-lg">
      <!-- Header -->
      <div class="flex items-center justify-between mb-4">
        <h3 class="font-bold text-lg">创建群聊</h3>
        <button class="btn btn-sm btn-circle btn-ghost" @click="emit('close')">
          <X class="w-4 h-4" />
        </button>
      </div>

      <!-- Body -->
      <div class="flex flex-col gap-4">
        <div class="form-control">
          <label class="label">
            <span class="label-text text-xs font-semibold uppercase tracking-wider">群聊名称 *</span>
          </label>
          <input
            v-model="name"
            type="text"
            placeholder="例如：Sprint 23 规划"
            class="input input-bordered w-full"
          />
        </div>

        <div class="form-control">
          <label class="label">
            <span class="label-text text-xs font-semibold uppercase tracking-wider">讨论主题</span>
          </label>
          <textarea
            v-model="purpose"
            placeholder="群聊讨论的主要内容..."
            class="textarea textarea-bordered w-full"
            rows="2"
          ></textarea>
        </div>

        <div class="form-control">
          <label class="label">
            <span class="label-text text-xs font-semibold uppercase tracking-wider">选择参与 Agent</span>
          </label>
          <div class="flex flex-col gap-1 max-h-[200px] overflow-y-auto">
            <div
              v-for="agent in corpStore.agents"
              :key="agent.id"
              class="flex items-center gap-2 px-3 py-2 rounded-lg cursor-pointer transition-colors"
              :class="selectedAgents.includes(agent.id) ? 'bg-primary/15' : 'hover:bg-base-300'"
              @click="toggleAgent(agent.id)"
            >
              <div
                class="w-4.5 h-4.5 rounded border flex items-center justify-center flex-shrink-0"
                :class="selectedAgents.includes(agent.id)
                  ? 'bg-primary border-primary text-primary-content'
                  : 'border-base-300'"
              >
                <Check v-if="selectedAgents.includes(agent.id)" class="w-3 h-3" />
              </div>
              <span class="text-sm font-medium flex-1">{{ agent.name }}</span>
              <span class="text-xs text-base-content/40">{{ agent.role }}</span>
            </div>
          </div>
        </div>

        <!-- A. Orchestration mode radio group (DSN_27 §4.9.1) -->
        <div class="form-control">
          <label class="label">
            <span class="label-text text-xs font-semibold uppercase tracking-wider">编排模式</span>
          </label>
          <div class="flex flex-col gap-1.5">
            <label
              v-for="opt in MODE_OPTIONS"
              :key="opt.value"
              class="flex items-start gap-2 px-3 py-2 rounded-lg cursor-pointer transition-colors"
              :class="orchestrationMode === opt.value ? 'bg-primary/10' : 'hover:bg-base-300'"
            >
              <input
                v-model="orchestrationMode"
                type="radio"
                :value="opt.value"
                class="radio radio-sm radio-primary mt-0.5"
              />
              <div class="flex flex-col">
                <span class="text-sm font-medium">{{ opt.label }} <span class="text-xs text-base-content/40">({{ opt.value }})</span></span>
                <span class="text-xs text-base-content/50">{{ opt.hint }}</span>
              </div>
            </label>
          </div>
        </div>

        <!-- B. freeform sub-mode: reuse the legacy event_driven / auto radio pair -->
        <div v-if="orchestrationMode === 'freeform'" class="form-control pl-1">
          <label class="label">
            <span class="label-text text-xs font-semibold uppercase tracking-wider">freeform 细分</span>
          </label>
          <div class="flex gap-4">
            <label class="flex items-center gap-2 cursor-pointer">
              <input
                v-model="schedulerType"
                type="radio"
                value="event_driven"
                class="radio radio-sm radio-primary"
              />
              <div>
                <span class="text-sm font-medium">事件驱动</span>
                <span class="text-xs text-base-content/40 ml-1">轮询式回复</span>
              </div>
            </label>
            <label class="flex items-center gap-2 cursor-pointer">
              <input
                v-model="schedulerType"
                type="radio"
                value="auto"
                class="radio radio-sm radio-primary"
              />
              <div>
                <span class="text-sm font-medium">自动群聊</span>
                <span class="text-xs text-base-content/40 ml-1">感知式自然对话</span>
              </div>
            </label>
          </div>
        </div>

        <!-- B. Sequential config: order editing + loop rounds -->
        <div v-if="orchestrationMode === 'sequential'" class="form-control pl-1">
          <label class="label">
            <span class="label-text text-xs font-semibold uppercase tracking-wider">发言顺序（拖拽或用箭头调整）</span>
          </label>
          <div v-if="seqAgentOrder.length === 0" class="text-xs text-base-content/40 italic px-3 py-2">
            请先选择参与 Agent，默认按层级排序（CEO → VP → 经理 → IC）
          </div>
          <ul class="flex flex-col gap-1">
            <li
              v-for="(id, index) in seqAgentOrder"
              :key="id"
              class="flex items-center gap-2 px-2 py-1.5 rounded-lg bg-base-200 border border-base-300 cursor-move"
              draggable="true"
              @dragstart="onDragStart(index, $event)"
              @dragover="onDragOver"
              @drop="onDrop(index, $event)"
            >
              <GripVertical class="w-3.5 h-3.5 text-base-content/30 flex-shrink-0" />
              <span class="text-xs text-base-content/40 w-5">{{ index + 1 }}.</span>
              <span class="text-sm font-medium flex-1 truncate">{{ agentName(id) }}</span>
              <button
                type="button"
                class="btn btn-ghost btn-xs btn-square"
                :disabled="index === 0"
                @click="moveSeqItem(index, -1)"
              >
                <ChevronUp class="w-3.5 h-3.5" />
              </button>
              <button
                type="button"
                class="btn btn-ghost btn-xs btn-square"
                :disabled="index === seqAgentOrder.length - 1"
                @click="moveSeqItem(index, 1)"
              >
                <ChevronDown class="w-3.5 h-3.5" />
              </button>
            </li>
          </ul>
          <div class="flex items-center gap-2 mt-2">
            <label class="text-sm">循环轮数</label>
            <input
              v-model.number="seqRounds"
              type="number"
              min="0"
              class="input input-bordered input-sm w-24"
            />
            <span class="text-xs text-base-content/40">0 = 一轮，K = K+1 轮</span>
          </div>
        </div>

        <!-- B. Concurrent: description only -->
        <div v-if="orchestrationMode === 'concurrent'" class="form-control pl-1">
          <p class="text-xs text-base-content/50 px-3 py-2 bg-base-200 rounded-lg">
            全员并发发言一轮：所有 agent 同时被触发，各自给出独立视角后聚合。
          </p>
        </div>

        <!-- B. Handoff: stop after N consecutive rounds without an @ -->
        <div v-if="orchestrationMode === 'handoff'" class="form-control pl-1">
          <div class="flex items-center gap-2">
            <label class="text-sm">连续无 @ 多少轮后停止</label>
            <input
              v-model.number="handoffIdleLimit"
              type="number"
              min="1"
              class="input input-bordered input-sm w-24"
            />
          </div>
          <p class="text-xs text-base-content/40 mt-1">
            默认 2 轮：连续两轮发言中无人 @ 下一位时自动结束。
          </p>
        </div>

        <!-- B. GroupChat: selection strategy + round_robin select N -->
        <div v-if="orchestrationMode === 'groupchat'" class="form-control pl-1">
          <div class="flex items-center gap-2">
            <label class="text-sm">选人策略</label>
            <select v-model="gcSelectionFunc" class="select select-bordered select-sm">
              <option value="perception">感知 (perception)</option>
              <option value="round_robin">轮询 (round_robin)</option>
            </select>
          </div>
          <div v-if="gcSelectionFunc === 'round_robin'" class="flex items-center gap-2 mt-2">
            <label class="text-sm">每轮选 N 个</label>
            <input
              v-model.number="gcSelectPerTurn"
              type="number"
              min="1"
              class="input input-bordered input-sm w-24"
            />
          </div>
        </div>

        <div v-if="error" class="text-error text-sm">{{ error }}</div>
      </div>

      <!-- Footer -->
      <div class="modal-action">
        <button class="btn btn-ghost" @click="emit('close')">取消</button>
        <button
          class="btn btn-primary"
          :disabled="creating"
          @click="handleCreate"
        >
          <span v-if="creating" class="loading loading-spinner loading-xs"></span>
          {{ creating ? '创建中...' : '创建群聊' }}
        </button>
      </div>
    </div>
    <form method="dialog" class="modal-backdrop">
      <button @click="emit('close')">close</button>
    </form>
  </dialog>
</template>
