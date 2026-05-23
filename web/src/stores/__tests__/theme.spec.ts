import { describe, it, expect, vi, beforeEach } from 'vitest'
import { setActivePinia, createPinia } from 'pinia'
import { useThemeStore } from '../theme'

// Mock localStorage
const localStorageMock = (() => {
  let store: Record<string, string> = {}
  return {
    getItem: vi.fn((key: string) => store[key] ?? null),
    setItem: vi.fn((key: string, value: string) => { store[key] = value }),
    removeItem: vi.fn((key: string) => { delete store[key] }),
    clear: vi.fn(() => { store = {} }),
  }
})()

Object.defineProperty(window, 'localStorage', { value: localStorageMock })

// Mock matchMedia
const matchMediaMock = vi.fn().mockReturnValue({
  matches: false,
  addEventListener: vi.fn(),
  removeEventListener: vi.fn(),
})
Object.defineProperty(window, 'matchMedia', { value: matchMediaMock })

describe('useThemeStore', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
    localStorageMock.clear()
    // Reset matchMedia to prefer light
    matchMediaMock.mockReturnValue({
      matches: false,
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
    })
  })

  it('defaults to auto mode when no localStorage', () => {
    localStorageMock.getItem.mockReturnValue(null)
    const store = useThemeStore()
    expect(store.mode).toBe('auto')
  })

  it('reads initial mode from localStorage', () => {
    localStorageMock.getItem.mockReturnValue('dark')
    const store = useThemeStore()
    expect(store.mode).toBe('dark')
  })

  it('setMode updates mode and persists to localStorage', () => {
    const store = useThemeStore()
    store.setMode('dark')
    expect(store.mode).toBe('dark')
    expect(localStorageMock.setItem).toHaveBeenCalledWith('corpit-theme', 'dark')
  })

  it('setMode applies theme to document', () => {
    const store = useThemeStore()
    store.setMode('light')
    expect(document.documentElement.getAttribute('data-theme')).toBe('light')
  })

  it('auto mode resolves to dark when system prefers dark', () => {
    matchMediaMock.mockReturnValue({
      matches: true,
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
    })
    const store = useThemeStore()
    store.setMode('auto')
    expect(document.documentElement.getAttribute('data-theme')).toBe('dark')
  })

  it('auto mode resolves to light when system prefers light', () => {
    matchMediaMock.mockReturnValue({
      matches: false,
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
    })
    const store = useThemeStore()
    store.setMode('auto')
    expect(document.documentElement.getAttribute('data-theme')).toBe('light')
  })
})
