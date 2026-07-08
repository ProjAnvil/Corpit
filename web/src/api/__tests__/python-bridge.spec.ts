import { describe, it, expect, vi, beforeEach } from 'vitest'

// Mock global fetch so we can assert URL, method, and body construction.
const mockFetch = vi.fn()
vi.stubGlobal('fetch', mockFetch)

import {
  getUvStatus,
  setUvPath,
  detectSystemUv,
  createPythonEnv,
  getPythonEnvStatus,
  listPythonPackages,
  installPythonPackage,
  uninstallPythonPackage,
} from '../client'

function jsonResponse(body: unknown) {
  return Promise.resolve({
    ok: true,
    json: () => Promise.resolve(body),
  })
}

describe('Python Bridge API client (DSN_32 §11.4 + §12.3)', () => {
  beforeEach(() => {
    mockFetch.mockClear()
  })

  it('getUvStatus → GET /settings/uv', async () => {
    mockFetch.mockResolvedValue(
      jsonResponse({
        source: 'system',
        path: '/usr/local/bin/uv',
        version: 'uv 0.11.28',
        explicit_path: '',
        system_uv: null,
      }),
    )
    await getUvStatus()
    const [url, opts] = mockFetch.mock.calls[0]!
    expect(url).toContain('/api/v1/settings/uv')
    expect(opts.method).toBeUndefined() // default GET
  })

  it('setUvPath → PUT /settings/uv with binary_path body', async () => {
    mockFetch.mockResolvedValue(
      jsonResponse({ source: 'explicit', path: '/custom/uv', version: '', explicit_path: '/custom/uv', system_uv: null }),
    )
    await setUvPath('/custom/uv')
    const [url, opts] = mockFetch.mock.calls[0]!
    expect(url).toContain('/api/v1/settings/uv')
    expect(opts.method).toBe('PUT')
    expect(JSON.parse(opts.body)).toEqual({ binary_path: '/custom/uv' })
  })

  it('setUvPath → empty string clears explicit path', async () => {
    mockFetch.mockResolvedValue(
      jsonResponse({ source: 'system', path: '', version: '', explicit_path: '', system_uv: null }),
    )
    await setUvPath('')
    const [, opts] = mockFetch.mock.calls[0]!
    expect(JSON.parse(opts.body)).toEqual({ binary_path: '' })
  })

  it('detectSystemUv → POST /settings/uv/detect', async () => {
    mockFetch.mockResolvedValue(jsonResponse({ found: true, path: '/usr/local/bin/uv', version: 'uv 0.11.28' }))
    await detectSystemUv()
    const [url, opts] = mockFetch.mock.calls[0]!
    expect(url).toContain('/api/v1/settings/uv/detect')
    expect(opts.method).toBe('POST')
  })

  it('createPythonEnv → POST /corps/:id/python-env', async () => {
    mockFetch.mockResolvedValue(jsonResponse({ exists: true, path: '/fake/env' }))
    await createPythonEnv('corp-1')
    const [url, opts] = mockFetch.mock.calls[0]!
    expect(url).toContain('/api/v1/corps/corp-1/python-env')
    expect(opts.method).toBe('POST')
  })

  it('createPythonEnv → encodes corpId with special chars', async () => {
    mockFetch.mockResolvedValue(jsonResponse({ exists: true }))
    await createPythonEnv('corp/with spaces')
    const [url] = mockFetch.mock.calls[0]!
    expect(url).toContain('corp%2Fwith%20spaces')
  })

  it('getPythonEnvStatus → GET /corps/:id/python-env', async () => {
    mockFetch.mockResolvedValue(jsonResponse({ exists: false }))
    await getPythonEnvStatus('corp-1')
    const [url, opts] = mockFetch.mock.calls[0]!
    expect(url).toContain('/api/v1/corps/corp-1/python-env')
    expect(opts.method).toBeUndefined()
  })

  it('listPythonPackages → GET /corps/:id/python-env/packages', async () => {
    mockFetch.mockResolvedValue(jsonResponse({ packages: [{ name: 'httpx', version: '0.27.0' }] }))
    await listPythonPackages('corp-1')
    const [url] = mockFetch.mock.calls[0]!
    expect(url).toContain('/api/v1/corps/corp-1/python-env/packages')
  })

  it('installPythonPackage → POST /corps/:id/python-env/packages with packages array', async () => {
    mockFetch.mockResolvedValue(jsonResponse({ installed: ['httpx', 'numpy'] }))
    await installPythonPackage('corp-1', ['httpx', 'numpy'])
    const [url, opts] = mockFetch.mock.calls[0]!
    expect(url).toContain('/api/v1/corps/corp-1/python-env/packages')
    expect(opts.method).toBe('POST')
    expect(JSON.parse(opts.body)).toEqual({ packages: ['httpx', 'numpy'] })
  })

  it('uninstallPythonPackage → DELETE /corps/:id/python-env/packages/:pkg', async () => {
    mockFetch.mockResolvedValue(jsonResponse({ ok: true }))
    await uninstallPythonPackage('corp-1', 'httpx')
    const [url, opts] = mockFetch.mock.calls[0]!
    expect(url).toContain('/api/v1/corps/corp-1/python-env/packages/httpx')
    expect(opts.method).toBe('DELETE')
  })

  it('uninstallPythonPackage → encodes special chars in package name', async () => {
    mockFetch.mockResolvedValue(jsonResponse({ ok: true }))
    await uninstallPythonPackage('corp-1', 'pkg-with/slash')
    const [url] = mockFetch.mock.calls[0]!
    expect(url).toContain('pkg-with%2Fslash')
  })

  it('throws Error with backend message on non-ok response', async () => {
    mockFetch.mockResolvedValue({
      ok: false,
      status: 503,
      json: () => Promise.resolve({ error: { message: 'uv binary not available' } }),
    })
    await expect(getUvStatus()).rejects.toThrow('uv binary not available')
  })
})
