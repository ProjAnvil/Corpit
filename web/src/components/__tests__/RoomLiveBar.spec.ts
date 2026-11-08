/**
 * RoomLiveBar（房间进行中实时条）：
 *   - 打开房间时轻量拉取 listTasks('in_progress')，按 room_id + running 过滤
 *   - 无执行中任务时隐藏；有则显示摘要行（agent 名 · 标题 · k/n · 当前步骤）
 *   - 可折叠展开；行点击跳转 /tasks
 *   - task.run_updated / task.steps_updated SSE 触发防抖刷新；房间切换重拉
 */
import { describe, it, expect, vi, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { setActivePinia, createPinia } from 'pinia'
import RoomLiveBar from '../RoomLiveBar.vue'
import { useRoomsStore } from '@/stores/rooms'
import { useCorpStore } from '@/stores/corp'
import type { Task, TaskStep, SSEEvent } from '@/types'
import * as api from '@/api/client'

const pushMock = vi.hoisted(() => vi.fn())

vi.mock('vue-router', () => ({
  useRouter: () => ({ push: pushMock }),
}))

vi.mock('@/api/client', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/api/client')>()
  const auto = Object.fromEntries(Object.keys(actual).map((k) => [k, vi.fn()]))
  return {
    ...auto,
    listTasks: vi.fn(),
  }
})

const mockedListTasks = vi.mocked(api.listTasks)

function makeSteps(): TaskStep[] {
  return [
    { title: '梳理接口清单', status: 'done', updated_at: '2026-09-01T09:12:00+08:00' },
    { title: '编写文档初稿', status: 'done', updated_at: '2026-09-01T09:16:00+08:00' },
    { title: '补充示例', status: 'in_progress', updated_at: '2026-09-01T09:18:00+08:00' },
    { title: '校对发布', status: 'pending', updated_at: '2026-09-01T09:10:00+08:00' },
  ]
}

function makeTask(overrides: Partial<Task> = {}): Task {
  return {
    id: 'task-1',
    title: '编写 API 文档',
    assigned_to: 'agent-xiao',
    created_by: 'user',
    status: 'in_progress',
    priority: 2,
    room_id: 'room-1',
    created_at: '2026-09-01T09:00:00+08:00',
    updated_at: '2026-09-01T09:00:00+08:00',
    latest_run: {
      id: 'run-1',
      task_id: 'task-1',
      agent_id: 'agent-xiao',
      status: 'running',
      report: '',
      error: '',
      started_at: '2026-09-01T09:10:00+08:00',
    },
    steps: makeSteps(),
    ...overrides,
  }
}

function seedRunning(items: Task[]) {
  mockedListTasks.mockResolvedValue({ items, next_cursor: '', has_more: false } as never)
}

/** Stands in for roomsStore.subscribeEvents so the test can drive SSE by hand. */
function captureListeners(): Set<(e: SSEEvent) => void> {
  const listeners = new Set<(e: SSEEvent) => void>()
  const rooms = useRoomsStore()
  vi.spyOn(rooms, 'subscribeEvents').mockImplementation((listener) => {
    listeners.add(listener)
    return () => listeners.delete(listener)
  })
  return listeners
}

async function mountBar(roomId = 'room-1') {
  const wrapper = mount(RoomLiveBar, { props: { roomId } })
  await flushPromises()
  return wrapper
}

beforeEach(() => {
  setActivePinia(createPinia())
  vi.clearAllMocks()
  pushMock.mockClear()
  const corp = useCorpStore()
  corp.agents = [
    { id: 'agent-xiao', name: '小明', role: '工程师', level: 'IC', dept_id: '', provider: '', model: '', status: 'idle', created_at: '' },
  ]
})

describe('RoomLiveBar 渲染与过滤', () => {
  it('打开房间时拉取 in_progress 任务，过滤本房间 + running', async () => {
    seedRunning([
      makeTask(), // 本房间 + running → 显示
      makeTask({ id: 'task-2', title: '别的房间任务', room_id: 'room-2' }), // 其他房间 → 过滤
      makeTask({ id: 'task-3', title: '不在执行', latest_run: undefined }), // 无 run → 过滤
    ])
    const wrapper = await mountBar()

    expect(api.listTasks).toHaveBeenCalledWith('in_progress')
    expect(wrapper.text()).toContain('编写 API 文档')
    expect(wrapper.text()).not.toContain('别的房间任务')
    expect(wrapper.text()).not.toContain('不在执行')
  })

  it('摘要行显示 agent 名 · 标题 · 步骤进度', async () => {
    seedRunning([makeTask()])
    const wrapper = await mountBar()

    expect(wrapper.text()).toContain('进行中 1')
    expect(wrapper.text()).toContain('小明')
    expect(wrapper.text()).toContain('编写 API 文档')
    expect(wrapper.text()).toContain('2/4 · 当前：补充示例')
  })

  it('没有执行中的任务时整个条隐藏', async () => {
    seedRunning([makeTask({ id: 'task-x', room_id: 'room-2' })])
    const wrapper = await mountBar()

    expect(wrapper.find('section').exists()).toBe(false)
  })

  it('拉取失败时静默隐藏（不抛错）', async () => {
    mockedListTasks.mockRejectedValueOnce(new Error('HTTP 500') as never)
    const wrapper = await mountBar()

    expect(wrapper.find('section').exists()).toBe(false)
  })
})

describe('RoomLiveBar 折叠与跳转', () => {
  it('默认折叠；点击摘要行展开行列表；行点击跳转 /tasks', async () => {
    seedRunning([makeTask()])
    const wrapper = await mountBar()

    const toggle = wrapper.find('button[aria-expanded]')
    expect(toggle.attributes('aria-expanded')).toBe('false')
    expect(wrapper.findAll('ul li')).toHaveLength(0)

    await toggle.trigger('click')
    expect(wrapper.find('button[aria-expanded]').attributes('aria-expanded')).toBe('true')
    const row = wrapper.findAll('ul li button')
    expect(row).toHaveLength(1)

    await row[0]!.trigger('click')
    expect(pushMock).toHaveBeenCalledWith('/tasks')
  })
})

describe('RoomLiveBar SSE 刷新', () => {
  it('task.run_updated / steps_updated 触发防抖刷新（合并为一次）', async () => {
    const listeners = captureListeners()
    seedRunning([makeTask()])
    await mountBar()
    mockedListTasks.mockClear()

    const dispatch = (type: string, taskId = 'task-1') => {
      for (const listener of listeners) listener({ type, timestamp: '', data: { task_id: taskId } } as SSEEvent)
    }
    dispatch('task.run_updated')
    dispatch('task.steps_updated')

    await vi.waitFor(() => {
      expect(mockedListTasks).toHaveBeenCalledTimes(1)
    })
    await new Promise((resolve) => setTimeout(resolve, 400))
    expect(mockedListTasks).toHaveBeenCalledTimes(1)
  })

  it('刷新后新任务出现，原任务停止后消失', async () => {
    const listeners = captureListeners()
    seedRunning([makeTask()])
    const wrapper = await mountBar()

    // 第二次拉取：task-1 停止，task-2 开始
    seedRunning([makeTask({ id: 'task-2', title: '部署测试环境', steps: [] })])
    for (const listener of listeners) {
      listener({ type: 'task.run_updated', timestamp: '', data: { task_id: 'task-2' } } as SSEEvent)
    }
    await vi.waitFor(() => {
      expect(wrapper.text()).toContain('部署测试环境')
    })
    expect(wrapper.text()).not.toContain('编写 API 文档')
  })

  it('无关事件不触发刷新', async () => {
    const listeners = captureListeners()
    seedRunning([makeTask()])
    await mountBar()
    mockedListTasks.mockClear()

    for (const listener of listeners) listener({ type: 'room.message', timestamp: '' } as SSEEvent)
    await new Promise((resolve) => setTimeout(resolve, 400))

    expect(mockedListTasks).not.toHaveBeenCalled()
  })
})

describe('RoomLiveBar 房间切换', () => {
  it('roomId 变化时重新拉取并收起', async () => {
    seedRunning([makeTask()])
    const wrapper = await mountBar()
    await wrapper.find('button[aria-expanded]').trigger('click')
    expect(wrapper.find('button[aria-expanded]').attributes('aria-expanded')).toBe('true')

    await wrapper.setProps({ roomId: 'room-9' })
    await flushPromises()

    expect(api.listTasks).toHaveBeenCalledTimes(2)
  })
})
