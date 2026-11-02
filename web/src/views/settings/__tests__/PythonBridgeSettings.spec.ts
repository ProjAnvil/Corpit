import { describe, it, expect, vi, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import PythonBridgeSettings from '../PythonBridgeSettings.vue'

// ---------------------------------------------------------------------------
// Mock all API client functions used by the component.
// Tests do not depend on a real backend.
// ---------------------------------------------------------------------------

vi.mock('@/api/client', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/api/client')>()
  // Anything this test does not stub explicitly becomes a vi.fn() instead
  // of the real client: a missed stub then fails loudly rather than
  // firing a real request that the store may swallow.
  const auto = Object.fromEntries(Object.keys(actual).map((k) => [k, vi.fn()]))
  return {
    ...auto,

    listCorps: vi.fn(),
    getUvStatus: vi.fn(),
    setUvPath: vi.fn(),
    detectSystemUv: vi.fn(),
    createPythonEnv: vi.fn(),
    getPythonEnvStatus: vi.fn(),
    listPythonPackages: vi.fn(),
    installPythonPackage: vi.fn(),
    uninstallPythonPackage: vi.fn(),

  }
})

import {
  listCorps,
  getUvStatus,
  setUvPath,
  detectSystemUv,
  createPythonEnv,
  getPythonEnvStatus,
  listPythonPackages,
  installPythonPackage,
  uninstallPythonPackage,
} from '@/api/client'

const mockListCorps = vi.mocked(listCorps)
const mockGetUvStatus = vi.mocked(getUvStatus)
const mockSetUvPath = vi.mocked(setUvPath)
const mockDetectSystemUv = vi.mocked(detectSystemUv)
const mockCreatePythonEnv = vi.mocked(createPythonEnv)
const mockGetPythonEnvStatus = vi.mocked(getPythonEnvStatus)
const mockListPythonPackages = vi.mocked(listPythonPackages)
const mockInstallPythonPackage = vi.mocked(installPythonPackage)
const mockUninstallPythonPackage = vi.mocked(uninstallPythonPackage)

function defaultUvStatus() {
  return {
    source: 'system' as const,
    path: '/usr/local/bin/uv',
    version: 'uv 0.11.28',
    explicit_path: '',
    system_uv: { found: true, path: '/usr/local/bin/uv', version: 'uv 0.11.28' },
  }
}

function defaultCorps() {
  return {
    corps: [
      { id: 'corp-1', name: 'Acme Corp', mission: '', status: 'active', created_at: '' },
      { id: 'corp-2', name: 'Beta Corp', mission: '', status: 'active', created_at: '' },
    ],
  }
}

function mountComponent() {
  return mount(PythonBridgeSettings, {})
}

describe('PythonBridgeSettings — DSN_32 uv Python bridge management UI', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    // Default happy-path mocks
    mockGetUvStatus.mockResolvedValue(defaultUvStatus())
    mockListCorps.mockResolvedValue(defaultCorps())
    mockGetPythonEnvStatus.mockResolvedValue({ exists: false })
    mockListPythonPackages.mockResolvedValue({ packages: [] })
    mockCreatePythonEnv.mockResolvedValue({ exists: true, path: '/fake/env' })
    mockSetUvPath.mockResolvedValue(defaultUvStatus())
    mockDetectSystemUv.mockResolvedValue({ found: true, path: '/usr/local/bin/uv', version: 'uv 0.11.28' })
    mockInstallPythonPackage.mockResolvedValue({ installed: ['httpx'] })
    mockUninstallPythonPackage.mockResolvedValue({ ok: true })
  })

  // -------------------------------------------------------------------------
  // §A — uv binary status
  // -------------------------------------------------------------------------

  it('fetches uv status and corps on mount', async () => {
    mountComponent()
    await flushPromises()

    expect(mockGetUvStatus).toHaveBeenCalledTimes(1)
    expect(mockListCorps).toHaveBeenCalledTimes(1)
  })

  it('displays current resolution status badge and path', async () => {
    const wrapper = mountComponent()
    await flushPromises()

    // Source badge for "system"
    expect(wrapper.text()).toContain('系统检测')
    expect(wrapper.text()).toContain('/usr/local/bin/uv')
    expect(wrapper.text()).toContain('uv 0.11.28')
  })

  it('shows not-found badge when uv is unavailable', async () => {
    mockGetUvStatus.mockResolvedValue({
      source: 'not-found',
      path: '',
      version: '',
      explicit_path: '',
      system_uv: { found: false },
    })
    const wrapper = mountComponent()
    await flushPromises()

    expect(wrapper.text()).toContain('未找到')
  })

  it('saves explicit path via setUvPath', async () => {
    const wrapper = mountComponent()
    await flushPromises()

    const input = wrapper.find('input[placeholder="/usr/local/bin/uv"]')
    expect(input.exists()).toBe(true)
    await input.setValue('/custom/uv')

    const saveBtn = wrapper.find('button.btn-primary')
    expect(saveBtn.exists()).toBe(true)
    await saveBtn.trigger('click')
    await flushPromises()

    expect(mockSetUvPath).toHaveBeenCalledWith('/custom/uv')
  })

  it('detects system uv via detectSystemUv', async () => {
    const wrapper = mountComponent()
    await flushPromises()

    // Find the "Detect system uv" button
    const detectBtn = wrapper.find('button.btn-outline')
    await detectBtn.trigger('click')
    await flushPromises()

    expect(mockDetectSystemUv).toHaveBeenCalledTimes(1)
    expect(wrapper.text()).toContain('已找到系统 uv')
  })

  it('shows not-found message when system uv detection fails', async () => {
    mockDetectSystemUv.mockResolvedValue({ found: false })
    const wrapper = mountComponent()
    await flushPromises()

    const detectBtn = wrapper.find('button.btn-outline')
    await detectBtn.trigger('click')
    await flushPromises()

    expect(wrapper.text()).toContain('系统 PATH 上未找到 uv')
  })

  // -------------------------------------------------------------------------
  // §B — Corp picker
  // -------------------------------------------------------------------------

  it('renders corp selector with loaded corps', async () => {
    const wrapper = mountComponent()
    await flushPromises()

    const select = wrapper.find('select')
    expect(select.exists()).toBe(true)
    const options = select.findAll('option')
    // First is the placeholder, then two corps
    expect(options.length).toBe(3)
    expect(options[1]!.text()).toBe('Acme Corp')
    expect(options[2]!.text()).toBe('Beta Corp')
  })

  it('loads env status for the default selected corp on mount', async () => {
    mountComponent()
    await flushPromises()

    // corp-1 is auto-selected as the first corp
    expect(mockGetPythonEnvStatus).toHaveBeenCalledWith('corp-1')
  })

  // -------------------------------------------------------------------------
  // §C — Persistent environment + package management
  // -------------------------------------------------------------------------

  it('shows create-env button when env does not exist', async () => {
    const wrapper = mountComponent()
    await flushPromises()

    expect(wrapper.text()).toContain('环境未创建')
    // The create env button should be visible
    const allButtons = wrapper.findAll('button')
    const createBtnExists = allButtons.some((b) => b.text().includes('创建环境'))
    expect(createBtnExists).toBe(true)
  })

  it('creates env and loads packages after creation', async () => {
    const wrapper = mountComponent()
    await flushPromises()

    // Find the create env button
    const createBtn = wrapper.findAll('button').find((b) => b.text().includes('创建环境'))!
    await createBtn.trigger('click')
    await flushPromises()

    expect(mockCreatePythonEnv).toHaveBeenCalledWith('corp-1')
    // After creation, package list should be fetched
    expect(mockListPythonPackages).toHaveBeenCalledWith('corp-1')
  })

  it('shows package list and install area when env exists', async () => {
    mockGetPythonEnvStatus.mockResolvedValue({ exists: true, path: '/fake/env', python_version: '3.12.0' })
    mockListPythonPackages.mockResolvedValue({
      packages: [
        { name: 'httpx', version: '0.27.0' },
        { name: 'pip', version: '24.0' },
      ],
    })
    const wrapper = mountComponent()
    await flushPromises()

    expect(wrapper.text()).toContain('环境已创建')
    expect(wrapper.text()).toContain('Python 3.12.0')
    expect(wrapper.text()).toContain('httpx')
    expect(wrapper.text()).toContain('0.27.0')
    // Supply chain warning banner should be visible
    expect(wrapper.text()).toContain('供应链风险')
  })

  it('filters packages by search query', async () => {
    mockGetPythonEnvStatus.mockResolvedValue({ exists: true, path: '/fake/env' })
    mockListPythonPackages.mockResolvedValue({
      packages: [
        { name: 'httpx', version: '0.27.0' },
        { name: 'numpy', version: '1.26.0' },
      ],
    })
    const wrapper = mountComponent()
    await flushPromises()

    // Search for "http"
    const searchInput = wrapper.find('input[placeholder="搜索包…"]')
    await searchInput.setValue('http')
    await flushPromises()

    expect(wrapper.text()).toContain('httpx')
    expect(wrapper.text()).not.toContain('numpy')
  })

  it('installs packages after supply chain confirmation', async () => {
    mockGetPythonEnvStatus.mockResolvedValue({ exists: true, path: '/fake/env' })
    mockListPythonPackages.mockResolvedValue({ packages: [] })
    // Mock window.confirm to return true (user accepts risk)
    vi.spyOn(window, 'confirm').mockReturnValue(true)

    const wrapper = mountComponent()
    await flushPromises()

    const installInput = wrapper.find('input[placeholder*="包名"]')
    await installInput.setValue('httpx numpy')

    // Find install button
    const installBtn = wrapper.findAll('button').find((b) => b.text().includes('安装'))!
    await installBtn.trigger('click')
    await flushPromises()

    expect(window.confirm).toHaveBeenCalledWith(
      expect.stringContaining('供应链风险'),
    )
    expect(mockInstallPythonPackage).toHaveBeenCalledWith('corp-1', ['httpx', 'numpy'])
    // Package list should be refreshed after install
    expect(mockListPythonPackages).toHaveBeenCalledTimes(2) // initial + post-install
  })

  it('aborts install when supply chain confirmation is denied', async () => {
    mockGetPythonEnvStatus.mockResolvedValue({ exists: true, path: '/fake/env' })
    mockListPythonPackages.mockResolvedValue({ packages: [] })
    vi.spyOn(window, 'confirm').mockReturnValue(false)

    const wrapper = mountComponent()
    await flushPromises()

    const installInput = wrapper.find('input[placeholder*="包名"]')
    await installInput.setValue('httpx')

    const installBtn = wrapper.findAll('button').find((b) => b.text().includes('安装'))!
    await installBtn.trigger('click')
    await flushPromises()

    expect(mockInstallPythonPackage).not.toHaveBeenCalled()
  })

  it('uninstalls a package after confirmation', async () => {
    mockGetPythonEnvStatus.mockResolvedValue({ exists: true, path: '/fake/env' })
    mockListPythonPackages.mockResolvedValue({
      packages: [{ name: 'httpx', version: '0.27.0' }],
    })
    vi.spyOn(window, 'confirm').mockReturnValue(true)

    const wrapper = mountComponent()
    await flushPromises()

    // Click the uninstall button for httpx
    const uninstallBtn = wrapper.find('button[title="卸载 httpx"]')
    expect(uninstallBtn.exists()).toBe(true)
    await uninstallBtn.trigger('click')
    await flushPromises()

    expect(mockUninstallPythonPackage).toHaveBeenCalledWith('corp-1', 'httpx')
  })

  it('switches corp and reloads env + packages', async () => {
    mockGetPythonEnvStatus
      .mockResolvedValueOnce({ exists: true, path: '/env1' }) // corp-1 on mount
      .mockResolvedValueOnce({ exists: true, path: '/env2' }) // corp-2 after switch

    mockListPythonPackages
      .mockResolvedValueOnce({ packages: [{ name: 'httpx', version: '0.27.0' }] })
      .mockResolvedValueOnce({ packages: [{ name: 'numpy', version: '1.26.0' }] })

    const wrapper = mountComponent()
    await flushPromises()

    expect(wrapper.text()).toContain('httpx')

    // Switch to corp-2
    const select = wrapper.find('select')
    await select.setValue('corp-2')
    await flushPromises()

    expect(mockGetPythonEnvStatus).toHaveBeenCalledWith('corp-2')
    expect(wrapper.text()).toContain('numpy')
    expect(wrapper.text()).not.toContain('httpx')
  })

  it('shows error message when uv status fetch fails', async () => {
    mockGetUvStatus.mockRejectedValue(new Error('network error'))
    const wrapper = mountComponent()
    await flushPromises()

    expect(wrapper.text()).toContain('network error')
  })

  it('shows supply chain warning banner in install section', async () => {
    mockGetPythonEnvStatus.mockResolvedValue({ exists: true, path: '/fake/env' })
    mockListPythonPackages.mockResolvedValue({ packages: [] })
    const wrapper = mountComponent()
    await flushPromises()

    expect(wrapper.text()).toContain('安装第三方包存在供应链风险，请仅安装可信来源的包')
  })
})
