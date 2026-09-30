<script setup lang="ts">
import { useToastStore } from '@/stores/toast'

const toastStore = useToastStore()

function dismiss(id: number) {
  toastStore.remove(id)
}
</script>

<template>
  <div v-if="toastStore.toasts.length > 0" class="toast toast-bottom toast-end z-[70]">
    <div
      v-for="toast in toastStore.toasts"
      :key="toast.id"
      class="alert cursor-pointer shadow-lg"
      :class="{
        'alert-info': toast.type === 'info',
        'alert-success': toast.type === 'success',
        'alert-error': toast.type === 'error',
      }"
      role="status"
      @click="dismiss(toast.id)"
    >
      <span class="text-sm">{{ toast.message }}</span>
    </div>
  </div>
</template>
