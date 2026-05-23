<script setup lang="ts">
import { Maximize2, Minus, Plus, RefreshCw, Scan } from 'lucide-vue-next'

const emit = defineEmits<{
  'zoom-in': []
  'zoom-out': []
  'fit': []
  'reset': []
  'fullscreen': []
}>()
</script>

<template>
  <div class="inline-flex items-center gap-1 rounded-lg border border-base-300 bg-base-100/95 shadow-lg backdrop-blur p-1">
    <button class="btn btn-ghost btn-sm btn-square" title="放大" @click="emit('zoom-in')">
      <Plus class="w-4 h-4" />
    </button>
    <button class="btn btn-ghost btn-sm btn-square" title="缩小" @click="emit('zoom-out')">
      <Minus class="w-4 h-4" />
    </button>
    <button class="btn btn-ghost btn-sm btn-square" title="适应画布" @click="emit('fit')">
      <Scan class="w-4 h-4" />
    </button>
    <button class="btn btn-ghost btn-sm btn-square" title="重置布局" @click="emit('reset')">
      <RefreshCw class="w-4 h-4" />
    </button>
    <button class="btn btn-ghost btn-sm btn-square" title="全屏" @click="emit('fullscreen')">
      <Maximize2 class="w-4 h-4" />
    </button>
  </div>
</template>