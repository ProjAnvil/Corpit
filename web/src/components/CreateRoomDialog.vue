<script setup lang="ts">
import { ref } from 'vue'
import { useCorpStore } from '@/stores/corp'
import { useRoomsStore } from '@/stores/rooms'
import { X, Check } from 'lucide-vue-next'

const emit = defineEmits<{
  close: []
  created: [roomId: string]
}>()

const corpStore = useCorpStore()
const roomsStore = useRoomsStore()

const name = ref('')
const purpose = ref('')
const selectedAgents = ref<string[]>([])
const schedulerType = ref<'event_driven' | 'auto'>('event_driven')
const creating = ref(false)
const error = ref('')

function toggleAgent(id: string) {
  const idx = selectedAgents.value.indexOf(id)
  if (idx >= 0) {
    selectedAgents.value.splice(idx, 1)
  } else {
    selectedAgents.value.push(id)
  }
}

async function handleCreate() {
  if (!name.value.trim()) {
    error.value = '请输入群聊名称'
    return
  }
  creating.value = true
  error.value = ''
  try {
    const room = await roomsStore.createRoom(
      name.value.trim(),
      purpose.value.trim(),
      selectedAgents.value,
      schedulerType.value,
    )
    emit('created', room.id)
    emit('close')
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    creating.value = false
  }
}
</script>

<template>
  <dialog class="modal modal-open">
    <div class="modal-box w-[480px] max-w-lg">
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

        <div class="form-control">
          <label class="label">
            <span class="label-text text-xs font-semibold uppercase tracking-wider">调度模式</span>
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
