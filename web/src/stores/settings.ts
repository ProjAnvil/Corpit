import { ref, watch } from 'vue'
import { defineStore } from 'pinia'
import { getAISettings, updateAISettings } from '@/api/client'
import i18n from '@/i18n'

export type AppLanguage = 'zh-CN' | 'en-US'

const languageKey = 'corpit-language'

function initialLanguage(): AppLanguage {
  const stored = localStorage.getItem(languageKey)
  return stored === 'en-US' || stored === 'zh-CN' ? stored : 'zh-CN'
}

export const useSettingsStore = defineStore('settings', () => {
  const streamOutput = ref(true)
  const loaded = ref(false)
  const language = ref<AppLanguage>(initialLanguage())

  function setLanguage(next: AppLanguage) {
    language.value = next
    localStorage.setItem(languageKey, next)
    document.documentElement.lang = next
    // Sync with vue-i18n
    i18n.global.locale.value = next
  }

  async function fetchAISettings() {
    try {
      const s = await getAISettings()
      streamOutput.value = s.stream_output
      loaded.value = true
    } catch {
      // default to streaming
      streamOutput.value = true
      loaded.value = true
    }
  }

  async function setStreamOutput(enabled: boolean) {
    await updateAISettings({ stream_output: enabled })
    streamOutput.value = enabled
  }

  watch(language, (next) => {
    document.documentElement.lang = next
    i18n.global.locale.value = next
  }, { immediate: true })

  return {
    streamOutput,
    loaded,
    language,
    fetchAISettings,
    setLanguage,
    setStreamOutput,
  }
})
