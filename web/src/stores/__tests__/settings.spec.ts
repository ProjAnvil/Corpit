import { describe, it, expect, vi, beforeEach } from 'vitest'
import { setActivePinia, createPinia } from 'pinia'
import { useSettingsStore, currentI18nLocale } from '../settings'

vi.mock('@/api/client', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/api/client')>()
  // Anything this test does not stub explicitly becomes a vi.fn() instead
  // of the real client: a missed stub then fails loudly rather than
  // firing a real request that the store may swallow.
  const auto = Object.fromEntries(Object.keys(actual).map((k) => [k, vi.fn()]))
  return {
    ...auto,

    getAISettings: vi.fn(),
    updateAISettings: vi.fn(),

  }
})

import { getAISettings, updateAISettings } from '@/api/client'

const mockGetAISettings = vi.mocked(getAISettings)
const mockUpdateAISettings = vi.mocked(updateAISettings)

describe('useSettingsStore', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
  })

  describe('initial state', () => {
    it('defaults streamOutput to true and loaded to false', () => {
      const store = useSettingsStore()
      expect(store.streamOutput).toBe(true)
      expect(store.loaded).toBe(false)
    })

    it('defaults agentBackend to langchain and langChainPartner to anthropic', () => {
      const store = useSettingsStore()
      expect(store.agentBackend).toBe('langchain')
      expect(store.langChainPartner).toBe('anthropic')
    })
  })

  describe('fetchAISettings', () => {
    it('sets streamOutput from API on success', async () => {
      mockGetAISettings.mockResolvedValue({
        stream_output: false,
        agent_backend: 'langchain',
        langchain_partner: 'ollama',
      })
      const store = useSettingsStore()
      await store.fetchAISettings()
      expect(store.streamOutput).toBe(false)
      expect(store.loaded).toBe(true)
    })

    it('sets agentBackend and langChainPartner from API on success', async () => {
      mockGetAISettings.mockResolvedValue({
        stream_output: true,
        agent_backend: 'langchain',
        langchain_partner: 'ollama',
      })
      const store = useSettingsStore()
      await store.fetchAISettings()
      expect(store.agentBackend).toBe('langchain')
      expect(store.langChainPartner).toBe('ollama')
    })

    it('keeps default true on API error', async () => {
      mockGetAISettings.mockRejectedValue(new Error('network'))
      const store = useSettingsStore()
      await store.fetchAISettings()
      expect(store.streamOutput).toBe(true)
      expect(store.loaded).toBe(true)
    })
  })

  describe('setStreamOutput', () => {
    it('calls API and updates state', async () => {
      mockUpdateAISettings.mockResolvedValue({
        stream_output: false,
        agent_backend: 'langchain',
        langchain_partner: 'anthropic',
      })
      const store = useSettingsStore()
      await store.setStreamOutput(false)
      expect(mockUpdateAISettings).toHaveBeenCalledWith({ stream_output: false })
      expect(store.streamOutput).toBe(false)
    })

    it('propagates error without updating state', async () => {
      mockUpdateAISettings.mockRejectedValue(new Error('fail'))
      const store = useSettingsStore()
      store.streamOutput = true
      await expect(store.setStreamOutput(false)).rejects.toThrow('fail')
      // State should not have been updated because the error throws before the assignment
      expect(store.streamOutput).toBe(true)
    })
  })

  describe('setAgentBackend', () => {
    it('calls API with agent_backend and updates state', async () => {
      mockUpdateAISettings.mockResolvedValue({
        stream_output: true,
        agent_backend: 'langchain',
        langchain_partner: 'anthropic',
      })
      const store = useSettingsStore()
      await store.setAgentBackend('langchain')
      expect(mockUpdateAISettings).toHaveBeenCalledWith({ agent_backend: 'langchain' })
      expect(store.agentBackend).toBe('langchain')
    })

    it('propagates error without updating state', async () => {
      mockUpdateAISettings.mockRejectedValue(new Error('fail'))
      const store = useSettingsStore()
      await expect(store.setAgentBackend('langchain')).rejects.toThrow('fail')
      expect(store.agentBackend).toBe('langchain')
    })
  })

  describe('setLangChainPartner', () => {
    it('calls API with langchain_partner and updates state', async () => {
      mockUpdateAISettings.mockResolvedValue({
        stream_output: true,
        agent_backend: 'langchain',
        langchain_partner: 'ollama',
      })
      const store = useSettingsStore()
      await store.setLangChainPartner('ollama')
      expect(mockUpdateAISettings).toHaveBeenCalledWith({ langchain_partner: 'ollama' })
      expect(store.langChainPartner).toBe('ollama')
    })

    it('propagates error without updating state', async () => {
      mockUpdateAISettings.mockRejectedValue(new Error('fail'))
      const store = useSettingsStore()
      await expect(store.setLangChainPartner('openai')).rejects.toThrow('fail')
      expect(store.langChainPartner).toBe('anthropic')
    })
  })

  describe('language', () => {
    const languageKey = 'corpit-language'

    it('defaults to zh-CN when nothing is stored', () => {
      localStorage.removeItem(languageKey)
      const store = useSettingsStore()
      expect(store.language).toBe('zh-CN')
      expect(currentI18nLocale()).toBe('zh-CN')
    })

    it('falls back to zh-CN when the stored value is not a valid language', () => {
      localStorage.setItem(languageKey, 'fr-FR')
      const store = useSettingsStore()
      expect(store.language).toBe('zh-CN')
      expect(currentI18nLocale()).toBe('zh-CN')
    })

    it('falls back to zh-CN when the stored value has the wrong case', () => {
      localStorage.setItem(languageKey, 'EN-us')
      const store = useSettingsStore()
      expect(store.language).toBe('zh-CN')
      expect(currentI18nLocale()).toBe('zh-CN')
    })

    it('restores en-US from storage', () => {
      localStorage.setItem(languageKey, 'en-US')
      const store = useSettingsStore()
      expect(store.language).toBe('en-US')
      expect(currentI18nLocale()).toBe('en-US')
      expect(document.documentElement.lang).toBe('en-US')
    })

    it('setLanguage syncs store, storage, document lang and i18n locale', () => {
      localStorage.removeItem(languageKey)
      const store = useSettingsStore()
      store.setLanguage('en-US')
      expect(store.language).toBe('en-US')
      expect(localStorage.getItem(languageKey)).toBe('en-US')
      expect(document.documentElement.lang).toBe('en-US')
      expect(currentI18nLocale()).toBe('en-US')
    })

    it('setLanguage switches back to zh-CN from a stored en-US', () => {
      localStorage.setItem(languageKey, 'en-US')
      const store = useSettingsStore()
      store.setLanguage('zh-CN')
      expect(store.language).toBe('zh-CN')
      expect(localStorage.getItem(languageKey)).toBe('zh-CN')
      expect(document.documentElement.lang).toBe('zh-CN')
      expect(currentI18nLocale()).toBe('zh-CN')
    })
  })
})
