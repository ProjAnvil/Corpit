<script setup lang="ts">
import { ref, watch } from 'vue'
import { useCorpStore } from '@/stores/corp'
import { useRoomsStore } from '@/stores/rooms'
import { X, Check, GripVertical, ChevronUp, ChevronDown } from 'lucide-vue-next'
import type { ChatOrchestrationMode, OrchestrationConfig } from '@/types'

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

// --- 编排模式 (DSN_27 §4.9.1) ---
// freeform 内部还细分 event_driven / auto（沿用旧调度模式 radio）。
const orchestrationMode = ref<ChatOrchestrationMode>('freeform')
const schedulerType = ref<'event_driven' | 'auto'>('event_driven')

// --- Sequential 配置 ---
// ref<number | undefined>：input 清空时 v-model.number 会写入 undefined。
const seqAgentOrder = ref<string[]>([])
const seqRounds = ref<number | undefined>(1)

// --- Handoff 配置 ---
const handoffIdleLimit = ref<number | undefined>(2)

// --- GroupChat 配置 ---
const gcSelectionFunc = ref<'perception' | 'round_robin'>('perception')
const gcSelectPerTurn = ref<number | undefined>(1)

/**
 * Agent level → 排序权重（DSN §4.9.1 默认顺序：C-level → Senior → Junior）。
 * Corpit 实际 level 取值：CEO / VP / Manager / IC（见 AgentsView::levelLabel）。
 */
const LEVEL_RANK: Record<string, number> = {
  CEO: 0,
  VP: 1,
  Manager: 2,
  IC: 3,
}
const DEFAULT_RANK = 99

function levelRank(level: string): number {
  return LEVEL_RANK[level] ?? DEFAULT_RANK
}

/**
 * 当 selectedAgents 变化时，重新生成 sequential 默认顺序（按 level 排序）。
 * 用户手动拖拽/调整后顺序保留；新增/移除 agent 才重排。
 *
 * 实现策略：把当前 seqAgentOrder 中已不在 selectedAgents 的项剔除，
 * 再把新加入的 agent 按 level 升序追加到末尾。这样既保持用户排序，
 * 又保证新选 agent 自动落到合理位置。
 */
watch(
  selectedAgents,
  (newVal, oldVal) => {
    // 仅在集合变化时调整（避免每次拖拽都触发）
    const oldSet = new Set(oldVal ?? [])
    const newSet = new Set(newVal)
    const changed =
      oldSet.size !== newSet.size ||
      newVal.some((id) => !oldSet.has(id))

    if (!changed) return

    // 保留仍选中者，追加新加入者（按 level 排序）
    const survivors = seqAgentOrder.value.filter((id) => newSet.has(id))
    const survivorsSet = new Set(survivors)
    const additions = newVal
      .filter((id) => !survivorsSet.has(id))
      .sort((a, b) => {
        const ra = levelRank(corpStore.getAgent(a)?.level ?? '')
        const rb = levelRank(corpStore.getAgent(b)?.level ?? '')
        if (ra !== rb) return ra - rb
        // 同 level 按 name 稳定排序
        return (corpStore.getAgent(a)?.name ?? '').localeCompare(corpStore.getAgent(b)?.name ?? '')
      })
    seqAgentOrder.value = [...survivors, ...additions]
  },
  { deep: true },
)

// 切换到 sequential 模式时若顺序为空，按 selectedAgents 重建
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

// --- Sequential 顺序编辑（原生 HTML5 drag-and-drop，无重依赖） ---
const dragIndex = ref<number | null>(null)

function onDragStart(index: number, e: DragEvent) {
  dragIndex.value = index
  if (e.dataTransfer) {
    e.dataTransfer.effectAllowed = 'move'
    // Firefox 需要 setData 才能触发 dragover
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
  // splice 返回数组，TS 严格模式下解构得到 string | undefined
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

// --- 提交逻辑 (DSN §4.9.1) ---
// 按 mode 只填该 mode 用到的字段，其余省略。
function buildOrchestrationConfig(): OrchestrationConfig | undefined {
  switch (orchestrationMode.value) {
    case 'freeform':
    case 'concurrent':
      // 无额外配置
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

// --- UI 元数据 ---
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

        <!-- A. 编排模式 radio group (DSN_27 §4.9.1) -->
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

        <!-- B. freeform 细分：沿用旧的 event_driven / auto 二选一 -->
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

        <!-- B. Sequential 配置：顺序编辑 + 循环轮数 -->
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

        <!-- B. Concurrent：仅说明 -->
        <div v-if="orchestrationMode === 'concurrent'" class="form-control pl-1">
          <p class="text-xs text-base-content/50 px-3 py-2 bg-base-200 rounded-lg">
            全员并发发言一轮：所有 agent 同时被触发，各自给出独立视角后聚合。
          </p>
        </div>

        <!-- B. Handoff：连续无 @ 多少轮后停止 -->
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

        <!-- B. GroupChat：selection 策略 + round_robin 选 N -->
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
