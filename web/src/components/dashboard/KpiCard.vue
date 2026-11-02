<script setup lang="ts">
import type { Component } from 'vue'

/**
 * KpiCard — generic shell for the dashboard KPI row (DSN_29 §4.2).
 *
 * The shell renders: icon tile + label + main value + an optional slot for
 * the "secondary info" region (ratio bar / distribution / last-active time). Each dashboard KPI
 * composes this shell with a different slot body, so the four cards can
 * present distinct visualisations (4-segment bar, progress bar, split bar,
 * timestamp) while sharing the surrounding chrome.
 *
 * All colors use daisyUI semantic tokens so light/dark themes switch
 * automatically — no hardcoded color values (DSN_29 §1.3).
 */
defineProps<{
  /** Lucide icon component. */
  icon: Component
  /** daisyUI semantic color name: primary | secondary | accent | info | success | warning | error. */
  color: 'primary' | 'secondary' | 'accent' | 'info' | 'success' | 'warning' | 'error'
  /** Short label above the main number. */
  label: string
  /** The headline number. */
  value: string | number
}>()
</script>

<template>
  <div class="bg-base-200 rounded-xl p-4 border border-base-300 hover:border-primary/40 transition-colors flex flex-col gap-3">
    <div class="flex items-center gap-3">
      <div
        class="w-9 h-9 rounded-lg flex items-center justify-center flex-shrink-0"
        :class="{
          'bg-primary/15 text-primary': color === 'primary',
          'bg-secondary/15 text-secondary': color === 'secondary',
          'bg-accent/15 text-accent': color === 'accent',
          'bg-info/15 text-info': color === 'info',
          'bg-success/15 text-success': color === 'success',
          'bg-warning/15 text-warning': color === 'warning',
          'bg-error/15 text-error': color === 'error',
        }"
      >
        <component :is="icon" class="w-5 h-5" />
      </div>
      <span class="text-xs font-medium text-base-content/60">{{ label }}</span>
    </div>
    <div class="text-3xl font-bold font-mono tabular-nums text-base-content leading-none">
      {{ value }}
    </div>
    <!-- Secondary info slot: ratio bar / distribution / time, etc. -->
    <div v-if="$slots.sub" class="min-h-[1.5rem] flex items-center">
      <slot name="sub" />
    </div>
  </div>
</template>
