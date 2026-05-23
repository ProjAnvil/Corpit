<script setup lang="ts">
import { Check, Languages } from 'lucide-vue-next'
import { useSettingsStore, type AppLanguage } from '@/stores/settings'

const settingsStore = useSettingsStore()

const languageOptions: Array<{ value: AppLanguage; label: string; nativeName: string; description: string }> = [
  { value: 'zh-CN', label: '简体中文', nativeName: '中文', description: '使用中文显示界面标签' },
  { value: 'en-US', label: 'English', nativeName: 'EN', description: 'Show interface labels in English' },
]
</script>

<template>
  <div class="flex flex-col gap-6">
    <div>
      <h2 class="text-lg font-bold">语言</h2>
      <p class="text-sm text-base-content/50 mt-1">选择前端界面使用的显示语言</p>
    </div>

    <section>
      <h3 class="text-xs font-semibold uppercase tracking-wider text-base-content/40 mb-3">界面语言</h3>
      <div class="flex flex-col gap-2">
        <button
          v-for="option in languageOptions"
          :key="option.value"
          class="bg-base-200 rounded-xl p-4 flex items-center gap-4 text-left transition-colors"
          :class="settingsStore.language === option.value ? 'ring-2 ring-primary/40' : 'hover:bg-base-300'"
          @click="settingsStore.setLanguage(option.value)"
        >
          <div
            class="w-10 h-10 rounded-lg flex items-center justify-center shrink-0 text-sm font-semibold"
            :class="settingsStore.language === option.value ? 'bg-primary/20 text-primary' : 'bg-base-300 text-base-content/50'"
          >
            {{ option.nativeName }}
          </div>
          <div class="flex-1 min-w-0">
            <div class="text-sm font-medium">{{ option.label }}</div>
            <div class="text-xs text-base-content/40 mt-0.5">{{ option.description }}</div>
          </div>
          <div
            class="w-5 h-5 rounded-full flex items-center justify-center shrink-0"
            :class="settingsStore.language === option.value ? 'bg-primary text-primary-content' : 'border-2 border-base-300'"
          >
            <Check v-if="settingsStore.language === option.value" class="w-3.5 h-3.5" />
          </div>
        </button>
      </div>
    </section>

    <section class="rounded-xl bg-base-200 p-4 flex items-start gap-3">
      <Languages class="w-5 h-5 text-primary mt-0.5" />
      <p class="text-sm text-base-content/60">
        当前语言偏好会保存在本机浏览器中，已接入的页面标签会立即跟随切换。
      </p>
    </section>
  </div>
</template>