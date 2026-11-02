<script setup lang="ts">
/**
 * Generic confirm modal (daisyUI). Replaces the native confirm() — supports
 * closing via Esc / backdrop click; button labels and styles are customizable.
 * emit:
 *   - confirm: the user clicked the confirm button
 *   - cancel : cancel button / Esc / backdrop click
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
