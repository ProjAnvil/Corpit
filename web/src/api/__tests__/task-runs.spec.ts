import { describe, it, expect, vi, beforeEach } from 'vitest'

// Mock global fetch so we can assert URL, method, and query construction.
const mockFetch = vi.fn()
vi.stubGlobal('fetch', mockFetch)

import { listTaskRuns, listTasks, resumeTask, restartTask, archiveTask, unarchiveTask, reviewTask } from '../client'

function jsonResponse(body: unknown) {
  return Promise.resolve({
    ok: true,
    json: () => Promise.resolve(body),
  })
}

describe('Task runs API client (GET /tasks/:id/runs)', () => {
  beforeEach(() => {
    mockFetch.mockClear()
  })

  it('listTaskRuns → GET /tasks/:id/runs without query by default', async () => {
    mockFetch.mockResolvedValue(jsonResponse({ runs: [] }))
    await listTaskRuns('task-1')
    const [url, opts] = mockFetch.mock.calls[0]!
    expect(url).toBe('/api/v1/tasks/task-1/runs')
    expect(opts.method).toBeUndefined() // default GET
  })

  it('listTaskRuns → forwards limit as a query parameter', async () => {
    mockFetch.mockResolvedValue(jsonResponse({ runs: [] }))
    await listTaskRuns('task/1', 5)
    const [url] = mockFetch.mock.calls[0]!
    // task id must be URL-encoded so slashes cannot escape the path segment
    expect(url).toBe('/api/v1/tasks/task%2F1/runs?limit=5')
  })
})

describe('Task lifecycle API client (blocked 继续/重新开始, archive, review reopen)', () => {
  beforeEach(() => {
    mockFetch.mockReset()
    mockFetch.mockImplementation(() => jsonResponse({ id: 'task-1' }))
  })

  it('listTasks → active board has no query by default; archived opt adds ?archived=true', async () => {
    await listTasks()
    expect(mockFetch.mock.calls[0]![0]).toBe('/api/v1/tasks')

    await listTasks(undefined, { archived: true })
    expect(mockFetch.mock.calls[1]![0]).toBe('/api/v1/tasks?archived=true')

    await listTasks('in_progress', { archived: true })
    expect(mockFetch.mock.calls[2]![0]).toBe('/api/v1/tasks?status=in_progress&archived=true')

    // status-only call keeps the old URL shape (RoomLiveBar)
    await listTasks('in_progress')
    expect(mockFetch.mock.calls[3]![0]).toBe('/api/v1/tasks?status=in_progress')
  })

  it('resumeTask / restartTask / unarchiveTask → POST with empty JSON body', async () => {
    await resumeTask('task-1')
    let [url, opts] = mockFetch.mock.calls[0]!
    expect(url).toBe('/api/v1/tasks/task-1/resume')
    expect(opts.method).toBe('POST')
    expect(opts.body).toBe('{}')

    await restartTask('task/1')
    ;[url, opts] = mockFetch.mock.calls[1]!
    expect(url).toBe('/api/v1/tasks/task%2F1/restart')
    expect(opts.method).toBe('POST')
    expect(opts.body).toBe('{}')

    await unarchiveTask('task-1')
    ;[url, opts] = mockFetch.mock.calls[2]!
    expect(url).toBe('/api/v1/tasks/task-1/unarchive')
    expect(opts.method).toBe('POST')
    expect(opts.body).toBe('{}')
  })

  it('archiveTask → empty body by default; abandon=true sends {abandon:true}', async () => {
    await archiveTask('task-1')
    let [url, opts] = mockFetch.mock.calls[0]!
    expect(url).toBe('/api/v1/tasks/task-1/archive')
    expect(opts.method).toBe('POST')
    expect(opts.body).toBe('{}')

    await archiveTask('task-1', true)
    ;[url, opts] = mockFetch.mock.calls[1]!
    expect(url).toBe('/api/v1/tasks/task-1/archive')
    expect(JSON.parse(opts.body as string)).toEqual({ abandon: true })
  })

  it('archiveTask → surfaces the backend 400 message (non-settled without abandon)', async () => {
    mockFetch.mockImplementationOnce(() =>
      Promise.resolve({
        ok: false,
        status: 400,
        json: () =>
          Promise.resolve({ error: { message: 'task is not completed or cancelled: pass abandon=true' } }),
      }),
    )
    await expect(archiveTask('task-1')).rejects.toThrow('task is not completed or cancelled: pass abandon=true')
  })

  it('reviewTask accepts the reopen decision (撤销验收)', async () => {
    await reviewTask('task-1', 'reopen')
    const [url, opts] = mockFetch.mock.calls[0]!
    expect(url).toBe('/api/v1/tasks/task-1/review')
    expect(JSON.parse(opts.body as string)).toEqual({ decision: 'reopen' })
  })
})
