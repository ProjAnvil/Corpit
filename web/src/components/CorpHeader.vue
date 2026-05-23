<script setup lang="ts">
import { useCorpStore } from '@/stores/corp'
import { Pause, Play } from 'lucide-vue-next'

const corpStore = useCorpStore()
</script>

<template>
  <header class="navbar bg-base-200 border-b border-base-300 min-h-14 px-6">
    <div class="flex-1 flex items-center gap-2 min-w-0">
      <template v-if="corpStore.corp">
        <span class="font-semibold text-sm">{{ corpStore.corp.name }}</span>
        <span class="text-base-content/30">·</span>
        <span class="text-base-content/50 text-sm truncate">{{ corpStore.corp.mission }}</span>
      </template>
      <span v-else class="text-sm text-base-content/50">加载中...</span>
    </div>
    <div class="flex-none flex items-center gap-2">
      <div
        v-if="corpStore.corp"
        class="w-2 h-2 rounded-full"
        :class="corpStore.corp.status === 'running' ? 'bg-success' : corpStore.corp.status === 'paused' ? 'bg-warning' : 'bg-base-content/30'"
        :title="corpStore.corp.status"
      ></div>
      <button
        v-if="corpStore.corp?.status === 'running'"
        class="btn btn-ghost btn-sm gap-1"
        @click="corpStore.pause()"
      >
        <Pause class="w-3.5 h-3.5" />
        暂停
      </button>
      <button
        v-else-if="corpStore.corp?.status === 'paused'"
        class="btn btn-ghost btn-sm gap-1"
        @click="corpStore.resume()"
      >
        <Play class="w-3.5 h-3.5" />
        恢复
      </button>
    </div>
  </header>
</template>
