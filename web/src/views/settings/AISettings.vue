<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useSettingsStore } from '@/stores/settings'
import { Cpu, Zap, FileText } from 'lucide-vue-next'

const settingsStore = useSettingsStore()
const saving = ref(false)
const success = ref('')

onMounted(() => {
  if (!settingsStore.loaded) {
    settingsStore.fetchAISettings()
  }
})

async function toggleStreamOutput(enabled: boolean) {
  saving.value = true
  success.value = ''
  try {
    await settingsStore.setStreamOutput(enabled)
    success.value = '保存成功'
    setTimeout(() => (success.value = ''), 2000)
  } catch {
    // revert visual
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <div class="flex flex-col gap-6">
    <div>
      <h2 class="text-lg font-bold">AI 设置</h2>
      <p class="text-sm text-base-content/50 mt-1">配置 AI 模型的全局行为偏好</p>
    </div>

    <section>
      <h3 class="text-xs font-semibold uppercase tracking-wider text-base-content/40 mb-3">输出模式</h3>

      <div class="flex flex-col gap-2">
        <!-- Streaming option -->
        <label
          class="flex items-start gap-4 p-4 rounded-xl cursor-pointer transition-colors border"
          :class="settingsStore.streamOutput
            ? 'bg-primary/5 border-primary/30'
            : 'bg-base-200 border-base-300 hover:bg-base-300'"
        >
          <input
            type="radio"
            name="output-mode"
            class="radio radio-primary mt-0.5"
            :checked="settingsStore.streamOutput"
            :disabled="saving"
            @change="toggleStreamOutput(true)"
          />
          <div class="flex-1">
            <div class="flex items-center gap-2">
              <Zap class="w-4 h-4 text-primary" />
              <span class="text-sm font-semibold">流式输出</span>
              <span class="badge badge-xs badge-primary">推荐</span>
            </div>
            <p class="text-xs text-base-content/50 mt-1">
              Agent 回复时逐字呈现，体验更流畅自然。适合交互式对话场景。
            </p>
          </div>
        </label>

        <!-- Whole output option -->
        <label
          class="flex items-start gap-4 p-4 rounded-xl cursor-pointer transition-colors border"
          :class="!settingsStore.streamOutput
            ? 'bg-primary/5 border-primary/30'
            : 'bg-base-200 border-base-300 hover:bg-base-300'"
        >
          <input
            type="radio"
            name="output-mode"
            class="radio radio-primary mt-0.5"
            :checked="!settingsStore.streamOutput"
            :disabled="saving"
            @change="toggleStreamOutput(false)"
          />
          <div class="flex-1">
            <div class="flex items-center gap-2">
              <FileText class="w-4 h-4 text-base-content/60" />
              <span class="text-sm font-semibold">整段输出</span>
            </div>
            <p class="text-xs text-base-content/50 mt-1">
              Agent 生成完整回复后一次性展示。消息呈现更完整，适合长文本生成。
            </p>
          </div>
        </label>
      </div>

      <div v-if="success" class="mt-3 text-sm text-success">{{ success }}</div>
    </section>
  </div>
</template>
