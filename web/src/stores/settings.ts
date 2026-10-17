import { ref, watch } from 'vue'
import { defineStore } from 'pinia'
import { getAISettings, updateAISettings } from '@/api/client'
import type { AgentBackend, LangChainPartner } from '@/types'
import type { Composer } from 'vue-i18n'
import i18n from '@/i18n'

export type AppLanguage = 'zh-CN' | 'en-US'

const languageKey = 'corpit-language'
const DEFAULT_LANGUAGE: AppLanguage = 'zh-CN'

export function isAppLanguage(value: unknown): value is AppLanguage {
  return value === 'zh-CN' || value === 'en-US'
}

function initialLanguage(): AppLanguage {
  const stored = localStorage.getItem(languageKey)
  return isAppLanguage(stored) ? stored : DEFAULT_LANGUAGE
}

// The i18n instance runs in composition mode (`legacy: false`), so at runtime
// `i18n.global` is a `Composer` and `locale` is a writable ref. The `createI18n`
// call in `@/i18n` leaves its `Legacy` generic at the default `true`, which
// mis-types `i18n.global` as the legacy `VueI18n` (whose `locale` is a plain
// string). Narrow once, here, to the actual runtime shape.
const composer = i18n.global as unknown as Composer<never, never, never, AppLanguage>

/** Current vue-i18n locale, narrowed to a valid app language with a default fallback. */
export function currentI18nLocale(): AppLanguage {
  const value = composer.locale.value
  return isAppLanguage(value) ? value : DEFAULT_LANGUAGE
}

export const useSettingsStore = defineStore('settings', () => {
  const streamOutput = ref(true)
  const agentBackend = ref<AgentBackend>('langchain')
  const langChainPartner = ref<LangChainPartner>('anthropic')
  // DSN_47 T19: agents still booting on the corp default engine (no provider).
  const legacyDefaultAgents = ref(0)
  const loaded = ref(false)
  const language = ref<AppLanguage>(initialLanguage())

  function setLanguage(next: AppLanguage) {
    language.value = next
    localStorage.setItem(languageKey, next)
    document.documentElement.lang = next
    // Sync with vue-i18n (composition mode: locale is a ref)
    composer.locale.value = next
  }

  async function fetchAISettings() {
    try {
      const s = await getAISettings()
      streamOutput.value = s.stream_output
      agentBackend.value = s.agent_backend ?? 'langchain'
      langChainPartner.value = s.langchain_partner ?? 'anthropic'
      legacyDefaultAgents.value = s.legacy_default_agents ?? 0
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

  async function setAgentBackend(backend: AgentBackend) {
    await updateAISettings({ agent_backend: backend })
    agentBackend.value = backend
  }

  async function setLangChainPartner(partner: LangChainPartner) {
    await updateAISettings({ langchain_partner: partner })
    langChainPartner.value = partner
  }

  watch(language, (next) => {
    document.documentElement.lang = next
    composer.locale.value = next
  }, { immediate: true })

  return {
    streamOutput,
    agentBackend,
    langChainPartner,
    legacyDefaultAgents,
    loaded,
    language,
    fetchAISettings,
    setLanguage,
    setStreamOutput,
    setAgentBackend,
    setLangChainPartner,
  }
})
