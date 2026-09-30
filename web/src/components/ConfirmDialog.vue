<script setup lang="ts">
/**
 * 通用确认 modal(daisyUI)。用于替换原生 confirm() —— 支持 Esc / 遮罩
 * 点击关闭,按钮文案与样式可定制。emit:
 *   - confirm:用户点击确认按钮
 *   - cancel :取消按钮 / Esc / 遮罩点击
 */
withDefaults(
  defineProps<{
    title: string
    message: string
    confirmText?: string
    cancelText?: string
  }>(),
  {
    confirmText: '确认',
    cancelText: '取消',
  },
)

const emit = defineEmits<{
  confirm: []
  cancel: []
}>()
</script>

<template>
  <dialog class="modal modal-open" @keydown.esc="emit('cancel')">
    <div class="modal-box max-w-sm">
      <h3 class="font-bold text-lg">{{ title }}</h3>
      <p class="py-4 text-sm text-base-content/70">{{ message }}</p>
      <div class="modal-action">
        <button class="btn btn-ghost" data-testid="confirm-cancel" @click="emit('cancel')">
          {{ cancelText }}
        </button>
        <button class="btn btn-error" data-testid="confirm-confirm" @click="emit('confirm')">
          {{ confirmText }}
        </button>
      </div>
    </div>
    <form method="dialog" class="modal-backdrop">
      <button data-testid="confirm-backdrop" @click="emit('cancel')">close</button>
    </form>
  </dialog>
</template>
