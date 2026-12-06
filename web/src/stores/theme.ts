import { ref, watch } from 'vue'
import { defineStore } from 'pinia'

export type ThemeMode = 'auto' | 'light' | 'dark'

export const useThemeStore = defineStore('theme', () => {
  const mode = ref<ThemeMode>((localStorage.getItem('corpit-theme') as ThemeMode) || 'auto')

  function resolvedTheme(): 'light' | 'dark' {
    if (mode.value !== 'auto') return mode.value
    return window.matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light'
  }

  function apply() {
    const resolved = resolvedTheme()
    document.documentElement.setAttribute('data-theme', resolved)
    // Keep <meta name="color-scheme"> in sync so native UI, form controls,
    // and light-dark() follow the override instead of the OS preference
    // (modern-web-guidance dark-mode-toggle). "light dark" = follow system.
    document
      .querySelector('meta[name="color-scheme"]')
      ?.setAttribute('content', mode.value === 'auto' ? 'light dark' : resolved)
  }

  function setMode(m: ThemeMode) {
    mode.value = m
    localStorage.setItem('corpit-theme', m)
    apply()
  }

  // Listen for system theme changes
  const mql = window.matchMedia('(prefers-color-scheme: dark)')
  mql.addEventListener('change', () => {
    if (mode.value === 'auto') apply()
  })

  watch(mode, apply, { immediate: true })

  return { mode, setMode }
})
