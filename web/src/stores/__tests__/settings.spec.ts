import { describe, it, expect, vi, beforeEach } from 'vitest'
import { setActivePinia, createPinia } from 'pinia'
import { useSettingsStore } from '../settings'

vi.mock('@/api/client', () => ({
  getAISettings: vi.fn(),
  updateAISettings: vi.fn(),
}))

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
  })

  describe('fetchAISettings', () => {
    it('sets streamOutput from API on success', async () => {
      mockGetAISettings.mockResolvedValue({ stream_output: false })
      const store = useSettingsStore()
      await store.fetchAISettings()
      expect(store.streamOutput).toBe(false)
      expect(store.loaded).toBe(true)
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
      mockUpdateAISettings.mockResolvedValue({ stream_output: false })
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
})
