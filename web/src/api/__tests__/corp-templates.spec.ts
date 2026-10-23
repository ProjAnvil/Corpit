import { describe, it, expect, vi, beforeEach } from 'vitest'

// Mock global fetch so we can assert URL, method, and body construction.
const mockFetch = vi.fn()
vi.stubGlobal('fetch', mockFetch)

import { listCorpTemplates, createCorp, switchCorp } from '../client'

function jsonResponse(body: unknown) {
  return Promise.resolve({
    ok: true,
    json: () => Promise.resolve(body),
  })
}

/** Backend error envelope: `{ "error": { "message": ... } }`. */
function errorResponse(status: number, message?: string) {
  return Promise.resolve({
    ok: false,
    status,
    json: () => Promise.resolve(message ? { error: { message } } : {}),
  })
}

const NEW_CORP = { id: 'corp-new', name: '星尘科技', mission: 'm', status: 'running', created_at: '' }

describe('Corp templates API client', () => {
  beforeEach(() => {
    mockFetch.mockClear()
  })

  it('listCorpTemplates → GET /corp-templates', async () => {
    mockFetch.mockResolvedValue(jsonResponse({ templates: [] }))
    const res = await listCorpTemplates()
    const [url, opts] = mockFetch.mock.calls[0]!
    expect(url).toBe('/api/v1/corp-templates')
    expect(opts.method).toBeUndefined() // default GET
    expect(res.templates).toEqual([])
  })

  it('createCorp → POST /corps with template_id', async () => {
    mockFetch.mockResolvedValue(jsonResponse(NEW_CORP))
    const corp = await createCorp({ name: '星尘科技', mission: '交付好软件', template_id: 'game-studio' })
    const [url, opts] = mockFetch.mock.calls[0]!
    expect(url).toBe('/api/v1/corps')
    expect(opts.method).toBe('POST')
    expect(JSON.parse(opts.body)).toEqual({
      name: '星尘科技',
      mission: '交付好软件',
      template_id: 'game-studio',
    })
    expect(corp).toEqual(NEW_CORP)
  })

  it('createCorp without template_id → body omits the field', async () => {
    mockFetch.mockResolvedValue(jsonResponse(NEW_CORP))
    await createCorp({ name: '星尘科技', mission: '交付好软件' })
    const [, opts] = mockFetch.mock.calls[0]!
    const body = JSON.parse(opts.body) as Record<string, unknown>
    expect(body.template_id).toBeUndefined()
    expect('template_id' in body).toBe(false)
    expect(body).toEqual({ name: '星尘科技', mission: '交付好软件' })
  })

  it('switchCorp → POST /corp/switch with corp_id', async () => {
    mockFetch.mockResolvedValue(jsonResponse(NEW_CORP))
    const corp = await switchCorp('corp-42')
    const [url, opts] = mockFetch.mock.calls[0]!
    expect(url).toBe('/api/v1/corp/switch')
    expect(opts.method).toBe('POST')
    expect(JSON.parse(opts.body)).toEqual({ corp_id: 'corp-42' })
    expect(corp.id).toBe('corp-new')
  })

  it('createCorp throws the backend message on non-2xx', async () => {
    mockFetch.mockResolvedValue(errorResponse(400, 'unknown template_id: nope'))
    await expect(
      createCorp({ name: 'X', mission: '', template_id: 'nope' }),
    ).rejects.toThrow('unknown template_id: nope')
  })

  it('switchCorp throws the backend message on non-2xx', async () => {
    mockFetch.mockResolvedValue(errorResponse(404, 'corp not found'))
    await expect(switchCorp('missing')).rejects.toThrow('corp not found')
  })

  it('listCorpTemplates falls back to HTTP <status> when the body has no message', async () => {
    mockFetch.mockResolvedValue(errorResponse(500))
    await expect(listCorpTemplates()).rejects.toThrow('HTTP 500')
  })
})
