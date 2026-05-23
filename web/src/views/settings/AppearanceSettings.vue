<script setup lang="ts">
import { useThemeStore, type ThemeMode } from '@/stores/theme'
import { Sun, Moon, Monitor } from 'lucide-vue-next'

const themeStore = useThemeStore()

const themeOptions: { value: ThemeMode; label: string; description: string; icon: typeof Sun }[] = [
  { value: 'auto', label: '跟随系统', description: '自动适配操作系统的外观偏好', icon: Monitor },
  { value: 'light', label: '亮色', description: '始终使用亮色主题', icon: Sun },
  { value: 'dark', label: '暗色', description: '始终使用暗色主题', icon: Moon },
]
</script>

<template>
  <div class="flex flex-col gap-6">
    <div>
      <h2 class="text-lg font-bold">外观</h2>
      <p class="text-sm text-base-content/50 mt-1">自定义界面的视觉风格</p>
    </div>

    <section>
      <h3 class="text-xs font-semibold uppercase tracking-wider text-base-content/40 mb-3">主题</h3>
      <div class="flex flex-col gap-2">
        <button
          v-for="opt in themeOptions"
          :key="opt.value"
          class="bg-base-200 rounded-xl p-4 flex items-center gap-4 text-left transition-colors"
          :class="themeStore.mode === opt.value ? 'ring-2 ring-primary/40' : 'hover:bg-base-300'"
          @click="themeStore.setMode(opt.value)"
        >
          <div
            class="w-10 h-10 rounded-lg flex items-center justify-center flex-shrink-0"
            :class="themeStore.mode === opt.value ? 'bg-primary/20 text-primary' : 'bg-base-300 text-base-content/40'"
          >
            <component :is="opt.icon" class="w-5 h-5" />
          </div>
          <div class="flex-1">
            <div class="text-sm font-medium">{{ opt.label }}</div>
            <div class="text-xs text-base-content/40 mt-0.5">{{ opt.description }}</div>
          </div>
          <div
            v-if="themeStore.mode === opt.value"
            class="w-5 h-5 rounded-full bg-primary flex items-center justify-center flex-shrink-0"
          >
            <div class="w-2 h-2 rounded-full bg-primary-content"></div>
          </div>
          <div
            v-else
            class="w-5 h-5 rounded-full border-2 border-base-300 flex-shrink-0"
          ></div>
        </button>
      </div>
    </section>
  </div>
</template>
