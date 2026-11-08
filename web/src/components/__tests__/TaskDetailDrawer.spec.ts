/**
 * TaskDetailDrawer 基础行为：
 *   - 元信息（标题 / 状态 / 负责人 / 优先级 / 房间链接；已归档显示归档于）
 *   - 步骤全表（状态图标 + sr-only 文案 + done 步骤的 result 文本）
 *   - 执行记录（listTaskRuns）与结果文本（从卡片正面移入，默认收起可展开）
 *   - 最近活动（listTaskActivity；SSE run_updated / steps_updated 后刷新）
 *   - 审核操作（通过 / 退回备注表单 / 撤销验收 → reviewTask）
 *   - blocked 继续 / 重新开始（resumeTask / restartTask，确认框）
 *   - 归档：已结束直接归档（archiveTask），未结束走「放弃并归档」（abandon）
 *   - 已归档任务抽屉只读（无任何操作）
 *   - ESC（先关确认框）/ 遮罩点击关闭
 */
import { describe, it, expect, vi, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { setActivePinia, createPinia } from 'pinia'
import TaskDetailDrawer from '../TaskDetailDrawer.vue'
import { useRoomsStore } from '@/stores/rooms'
import { useCorpStore } from '@/stores/corp'
import type { Task, TaskRun, TaskStep, TaskActivity, SSEEvent } from '@/types'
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
    listTaskRuns: vi.fn(),
    listTaskActivity: vi.fn(),
    reviewTask: vi.fn(),
    resumeTask: vi.fn(),
    restartTask: vi.fn(),
    archiveTask: vi.fn(),
  }
})

const mockedListRuns = vi.mocked(api.listTaskRuns)
const mockedListActivity = vi.mocked(api.listTaskActivity)
const mockedReviewTask = vi.mocked(api.reviewTask)
const mockedResumeTask = vi.mocked(api.resumeTask)
const mockedRestartTask = vi.mocked(api.restartTask)
const mockedArchiveTask = vi.mocked(api.archiveTask)

function makeSteps(): TaskStep[] {
  return [
    { title: '梳理接口清单', status: 'done', updated_at: '2026-09-01T09:12:00+08:00' },
    { title: '编写文档初稿', status: 'done', updated_at: '2026-09-01T09:16:00+08:00' },
    { title: '补充示例', status: 'in_progress', updated_at: '2026-09-01T09:18:00+08:00' },
    { title: '校对发布', status: 'pending', updated_at: '2026-09-01T09:10:00+08:00' },
  ]
}

function makeRun(overrides: Partial<TaskRun> = {}): TaskRun {
  return {
    id: 'run-1',
    task_id: 'task-1',
    agent_id: 'agent-xiao',
    status: 'succeeded',
    report: '第一行结论\n第二行补充\n第三行说明\n第四行附录\n第五行备注\n第六行结束',
    error: '',
    started_at: '2026-09-01T09:10:00+08:00',
    finished_at: '2026-09-01T09:20:00+08:00',
    ...overrides,
  }
}

function makeTask(overrides: Partial<Task> = {}): Task {
  return {
    id: 'task-1',
    title: '编写 API 文档',
    assigned_to: 'agent-xiao',
    created_by: 'user',
    status: 'in_review',
    priority: 2,
    room_id: 'room-1',
    room_name: '产品讨论组',
    created_at: '2026-09-01T09:00:00+08:00',
    updated_at: '2026-09-01T09:00:00+08:00',
    latest_run: makeRun(),
    steps: makeSteps(),
    ...overrides,
  }
}

function makeActivity(): TaskActivity[] {
  return [
    { tool: 'Read', detail: '读取 internal/api/handler.go', created_at: '2026-09-01T09:12:00+08:00' },
    { tool: 'Write', detail: '写入 docs/api-v1.md', created_at: '2026-09-01T09:16:00+08:00' },
  ]
}

function captureListeners(): Set<(e: SSEEvent) => void> {
  const listeners = new Set<(e: SSEEvent) => void>()
  const rooms = useRoomsStore()
  vi.spyOn(rooms, 'subscribeEvents').mockImplementation((listener) => {
    listeners.add(listener)
    return () => listeners.delete(listener)
  })
  return listeners
}

async function mountDrawer(task: Task) {
  const wrapper = mount(TaskDetailDrawer, { props: { task } })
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
  mockedListRuns.mockResolvedValue({ runs: [] } as never)
  mockedListActivity.mockResolvedValue({ activity: makeActivity() } as never)
  mockedReviewTask.mockResolvedValue({} as never)
  mockedResumeTask.mockResolvedValue({} as never)
  mockedRestartTask.mockResolvedValue({} as never)
  mockedArchiveTask.mockResolvedValue({} as never)
})

describe('TaskDetailDrawer 元信息与步骤', () => {
  it('渲染标题、状态、负责人、优先级与房间链接', async () => {
    const wrapper = await mountDrawer(makeTask())

    expect(wrapper.text()).toContain('编写 API 文档')
    expect(wrapper.text()).toContain('待验证')
    expect(wrapper.text()).toContain('小明')
    expect(wrapper.text()).toContain('优先级 中')
    expect(wrapper.text()).toContain('产品讨论组')
  })

  it('房间链接按钮跳转到对应房间', async () => {
    const wrapper = await mountDrawer(makeTask())

    await wrapper.findAll('button').find((b) => b.text().includes('产品讨论组'))!.trigger('click')
    expect(pushMock).toHaveBeenCalledWith('/chat/room-1')
  })

  it('渲染步骤全表：图标 + 序号 + 标题 + sr-only 状态', async () => {
    const wrapper = await mountDrawer(makeTask())

    const items = wrapper.findAll('[aria-label="步骤"] li')
    expect(items).toHaveLength(4)
    expect(items[2]!.text()).toContain('补充示例')
    const srOnly = items.map((li) => li.find('.sr-only').text())
    expect(srOnly).toEqual(['已完成', '已完成', '进行中', '未开始'])
  })

  it('done 步骤在标题下方渲染 result 文本（无 result / 非 done 不渲染）', async () => {
    const wrapper = await mountDrawer(
      makeTask({
        steps: [
          { title: '梳理接口清单', status: 'done', updated_at: '2026-09-01T09:12:00+08:00', result: '共 12 个接口' },
          { title: '编写文档初稿', status: 'done', updated_at: '2026-09-01T09:16:00+08:00' },
          { title: '补充示例', status: 'in_progress', updated_at: '2026-09-01T09:18:00+08:00', result: '不应显示' },
        ],
      }),
    )

    const items = wrapper.findAll('[aria-label="步骤"] li')
    expect(items[0]!.text()).toContain('共 12 个接口')
    // Row + result line for the done step with a result; only the row otherwise
    expect(items[0]!.findAll('div')).toHaveLength(2)
    expect(items[1]!.findAll('div')).toHaveLength(1)
    // in_progress steps never show a result
    expect(items[2]!.findAll('div')).toHaveLength(1)
    expect(wrapper.text()).not.toContain('不应显示')
  })

  it('没有步骤时不渲染步骤区', async () => {
    const wrapper = await mountDrawer(makeTask({ steps: undefined }))

    expect(wrapper.find('[aria-label="步骤"]').exists()).toBe(false)
  })
})

describe('TaskDetailDrawer 执行记录与最近活动', () => {
  it('结果文本默认收起（line-clamp-3），可展开收起', async () => {
    const wrapper = await mountDrawer(makeTask())

    const result = wrapper.find('.whitespace-pre-wrap')
    expect(result.classes()).toContain('line-clamp-3')
    await wrapper.findAll('button').find((b) => b.text() === '展开')!.trigger('click')
    expect(wrapper.find('.whitespace-pre-wrap').classes()).not.toContain('line-clamp-3')
    await wrapper.findAll('button').find((b) => b.text() === '收起')!.trigger('click')
    expect(wrapper.find('.whitespace-pre-wrap').classes()).toContain('line-clamp-3')
  })

  it('渲染 listTaskRuns 返回的执行历史（最新在前）', async () => {
    mockedListRuns.mockResolvedValue({
      runs: [
        makeRun({ id: 'run-2', status: 'failed', report: '', error: '上游 504' }),
        makeRun({ id: 'run-1', status: 'succeeded' }),
      ],
    } as never)
    const wrapper = await mountDrawer(makeTask())

    expect(api.listTaskRuns).toHaveBeenCalledWith('task-1')
    const section = wrapper.find('[aria-label="执行记录"]')
    expect(section.text()).toContain('执行失败')
    expect(section.text()).toContain('上游 504')
    expect(section.text()).toContain('执行完成')
    expect(section.text()).toContain('第一行结论')
  })

  it('历史为空时回退渲染 latest_run；最近活动渲染 tool + detail；空时提示', async () => {
    mockedListActivity.mockResolvedValue({ activity: [] } as never)
    const wrapper = await mountDrawer(makeTask())

    // runs 为空 → 回退 latest_run（succeeded 报告仍可见）
    expect(wrapper.find('[aria-label="执行记录"]').text()).toContain('第一行结论')
    expect(wrapper.find('[aria-label="最近活动"]').text()).toContain('暂无活动')
  })

  it('渲染最近活动条目（时间 + 工具 + 说明）', async () => {
    const wrapper = await mountDrawer(makeTask())

    const section = wrapper.find('[aria-label="最近活动"]')
    expect(section.text()).toContain('Read')
    expect(section.text()).toContain('读取 internal/api/handler.go')
    expect(section.text()).toContain('Write')
  })

  it('SSE run_updated / steps_updated（本任务）触发活动刷新，其他任务不触发', async () => {
    const listeners = captureListeners()
    const wrapper = await mountDrawer(makeTask())
    expect(api.listTaskActivity).toHaveBeenCalledTimes(1)

    const dispatch = (evt: SSEEvent) => {
      for (const listener of listeners) listener(evt)
    }
    dispatch({ type: 'task.steps_updated', timestamp: '', data: { task_id: 'task-1' } } as SSEEvent)
    await flushPromises()
    expect(api.listTaskActivity).toHaveBeenCalledTimes(2)

    dispatch({ type: 'task.run_updated', timestamp: '', data: { task_id: 'task-1' } } as SSEEvent)
    await flushPromises()
    expect(api.listTaskActivity).toHaveBeenCalledTimes(3)

    dispatch({ type: 'task.run_updated', timestamp: '', data: { task_id: 'task-other' } } as SSEEvent)
    dispatch({ type: 'room.message', timestamp: '', data: { task_id: 'task-1' } } as SSEEvent)
    await flushPromises()
    expect(api.listTaskActivity).toHaveBeenCalledTimes(3)
  })

  it('切换到另一个任务时重新拉取记录与活动', async () => {
    const wrapper = await mountDrawer(makeTask())
    expect(api.listTaskRuns).toHaveBeenCalledTimes(1)

    await wrapper.setProps({ task: makeTask({ id: 'task-2', title: '另一个任务' }) })
    await flushPromises()

    expect(api.listTaskRuns).toHaveBeenCalledWith('task-2')
    expect(api.listTaskActivity).toHaveBeenCalledWith('task-2')
  })
})

describe('TaskDetailDrawer 审核（通过 / 退回 / 撤销验收）', () => {
  it('in_review：通过 → reviewTask(approve) 并 emit changed', async () => {
    const wrapper = await mountDrawer(makeTask({ status: 'in_review' }))

    await wrapper.findAll('button').find((b) => b.text() === '通过')!.trigger('click')
    await flushPromises()

    expect(api.reviewTask).toHaveBeenCalledWith('task-1', 'approve')
    expect(wrapper.emitted('changed')).toHaveLength(1)
  })

  it('in_review：退回 → 备注表单 → reviewTask(reject, note) 并 emit changed', async () => {
    const wrapper = await mountDrawer(makeTask({ status: 'in_review' }))

    await wrapper.findAll('button').find((b) => b.text() === '退回')!.trigger('click')
    const input = wrapper.find('input[placeholder="退回原因（可选）"]')
    expect(input.exists()).toBe(true)
    await input.setValue('缺少对比表格')

    await wrapper.findAll('button').find((b) => b.text() === '确认退回')!.trigger('click')
    await flushPromises()

    expect(api.reviewTask).toHaveBeenCalledWith('task-1', 'reject', '缺少对比表格')
    expect(wrapper.emitted('changed')).toHaveLength(1)
  })

  it('审核失败 → 内联错误', async () => {
    mockedReviewTask.mockRejectedValueOnce(new Error('HTTP 400') as never)
    const wrapper = await mountDrawer(makeTask({ status: 'in_review' }))

    await wrapper.findAll('button').find((b) => b.text() === '通过')!.trigger('click')
    await flushPromises()

    expect(wrapper.text()).toContain('操作失败：HTTP 400')
    expect(wrapper.emitted('changed')).toBeUndefined()
  })

  it('completed：撤销验收 → reviewTask(reopen) 并 emit changed', async () => {
    const wrapper = await mountDrawer(makeTask({ status: 'completed' }))

    await wrapper.findAll('button').find((b) => b.text() === '撤销验收')!.trigger('click')
    await flushPromises()

    expect(api.reviewTask).toHaveBeenCalledWith('task-1', 'reopen')
    expect(wrapper.emitted('changed')).toHaveLength(1)
  })

  it('completed 不渲染审核 / 继续 / 重新开始；cancelled 无撤销验收', async () => {
    const completed = await mountDrawer(makeTask({ status: 'completed' }))
    const labels = completed.findAll('button').map((b) => b.text())
    expect(labels).not.toContain('通过')
    expect(labels).not.toContain('退回')
    expect(labels).not.toContain('继续')
    expect(labels).not.toContain('重新开始')
    expect(labels).toContain('归档')
    expect(labels).toContain('撤销验收')

    const cancelled = await mountDrawer(makeTask({ status: 'cancelled' }))
    const cancelledLabels = cancelled.findAll('button').map((b) => b.text())
    expect(cancelledLabels).toContain('归档')
    expect(cancelledLabels).not.toContain('撤销验收')
  })
})

describe('TaskDetailDrawer 阻塞任务（继续 / 重新开始）', () => {
  /** blocked + assigned with a done step; latest run failed by default. */
  function blockedTask(overrides: Partial<Task> = {}): Task {
    return makeTask({
      status: 'blocked',
      latest_run: makeRun({ id: 'run-b', status: 'failed', report: '', error: '上游 504' }),
      steps: [
        { title: '定位原因', status: 'done', updated_at: '2026-09-01T09:12:00+08:00' },
        { title: '修复配置', status: 'in_progress', updated_at: '2026-09-01T09:18:00+08:00' },
      ],
      ...overrides,
    })
  }

  it('有完成步骤 → 继续 + 重新开始；无完成步骤 → 只有重新开始', async () => {
    const progressed = await mountDrawer(blockedTask())
    const labels = progressed.findAll('button').map((b) => b.text())
    expect(labels).toContain('继续')
    expect(labels).toContain('重新开始')

    const noProgress = await mountDrawer(
      blockedTask({
        steps: [{ title: '定位原因', status: 'in_progress', updated_at: '2026-09-01T09:18:00+08:00' }],
      }),
    )
    const noProgressLabels = noProgress.findAll('button').map((b) => b.text())
    expect(noProgressLabels).not.toContain('继续')
    expect(noProgressLabels).toContain('重新开始')
  })

  it('继续（最新执行失败）→ 免确认直接 resumeTask 并 emit changed', async () => {
    const wrapper = await mountDrawer(blockedTask())

    await wrapper.findAll('button').find((b) => b.text() === '继续')!.trigger('click')
    await flushPromises()

    expect(wrapper.find('.modal').exists()).toBe(false)
    expect(api.resumeTask).toHaveBeenCalledWith('task-1')
    expect(wrapper.emitted('changed')).toHaveLength(1)
  })

  it('继续（无失败执行记录）→ 先确认框，确认后 resumeTask', async () => {
    const wrapper = await mountDrawer(blockedTask({ latest_run: undefined }))

    await wrapper.findAll('button').find((b) => b.text() === '继续')!.trigger('click')
    await flushPromises()
    expect(wrapper.find('.modal').text()).toContain('继续任务')
    expect(api.resumeTask).not.toHaveBeenCalled()

    await wrapper.find('[data-testid="confirm-confirm"]').trigger('click')
    await flushPromises()

    expect(api.resumeTask).toHaveBeenCalledWith('task-1')
    expect(wrapper.emitted('changed')).toHaveLength(1)
  })

  it('重新开始 → 确认框（取消不发请求；确认后 restartTask）', async () => {
    const wrapper = await mountDrawer(blockedTask())

    await wrapper.findAll('button').find((b) => b.text() === '重新开始')!.trigger('click')
    await flushPromises()
    expect(wrapper.find('.modal').text()).toContain('重新开始任务')

    await wrapper.find('[data-testid="confirm-cancel"]').trigger('click')
    await flushPromises()
    expect(api.restartTask).not.toHaveBeenCalled()
    expect(wrapper.find('.modal').exists()).toBe(false)

    await wrapper.findAll('button').find((b) => b.text() === '重新开始')!.trigger('click')
    await flushPromises()
    await wrapper.find('[data-testid="confirm-confirm"]').trigger('click')
    await flushPromises()

    expect(api.restartTask).toHaveBeenCalledWith('task-1')
    expect(wrapper.emitted('changed')).toHaveLength(1)
  })

  it('未指派的 blocked 任务不渲染继续 / 重新开始', async () => {
    const wrapper = await mountDrawer(blockedTask({ assigned_to: undefined }))

    const labels = wrapper.findAll('button').map((b) => b.text())
    expect(labels).not.toContain('继续')
    expect(labels).not.toContain('重新开始')
  })
})

describe('TaskDetailDrawer 归档操作', () => {
  it('completed：归档（直接，无确认）→ archiveTask(id) 并 emit changed', async () => {
    const wrapper = await mountDrawer(makeTask({ status: 'completed' }))

    await wrapper.findAll('button').find((b) => b.text() === '归档')!.trigger('click')
    await flushPromises()

    expect(wrapper.find('.modal').exists()).toBe(false)
    expect(api.archiveTask).toHaveBeenCalledWith('task-1')
    expect(wrapper.emitted('changed')).toHaveLength(1)
  })

  it('未结束任务：放弃并归档 → 确认框 → archiveTask(id, true)', async () => {
    const wrapper = await mountDrawer(makeTask({ status: 'in_progress' }))

    await wrapper.findAll('button').find((b) => b.text() === '放弃并归档')!.trigger('click')
    await flushPromises()
    expect(wrapper.find('.modal').text()).toContain('放弃并归档')
    expect(api.archiveTask).not.toHaveBeenCalled()

    await wrapper.find('[data-testid="confirm-confirm"]').trigger('click')
    await flushPromises()

    expect(api.archiveTask).toHaveBeenCalledWith('task-1', true)
    expect(wrapper.emitted('changed')).toHaveLength(1)
  })

  it('未结束任务不提供直接「归档」；已结束任务不提供「放弃并归档」', async () => {
    const active = await mountDrawer(makeTask({ status: 'in_progress' }))
    const activeLabels = active.findAll('button').map((b) => b.text())
    expect(activeLabels).not.toContain('归档')
    expect(activeLabels).toContain('放弃并归档')

    const settled = await mountDrawer(makeTask({ status: 'completed' }))
    const settledLabels = settled.findAll('button').map((b) => b.text())
    expect(settledLabels).toContain('归档')
    expect(settledLabels).not.toContain('放弃并归档')
  })

  it('放弃并归档失败（400 未带 abandon 等）→ 显示后端错误信息', async () => {
    mockedArchiveTask.mockRejectedValueOnce(
      new Error('task is not completed or cancelled: pass abandon=true to archive anyway') as never,
    )
    const wrapper = await mountDrawer(makeTask({ status: 'in_progress' }))

    await wrapper.findAll('button').find((b) => b.text() === '放弃并归档')!.trigger('click')
    await flushPromises()
    await wrapper.find('[data-testid="confirm-confirm"]').trigger('click')
    await flushPromises()

    expect(wrapper.text()).toContain('操作失败：task is not completed or cancelled')
    expect(wrapper.emitted('changed')).toBeUndefined()
  })
})

describe('TaskDetailDrawer 已归档任务（只读）', () => {
  it('不渲染任何操作按钮，头部显示归档时间', async () => {
    const wrapper = await mountDrawer(
      makeTask({ status: 'completed', archived_at: '2026-09-02T10:00:00+08:00' }),
    )

    expect(wrapper.text()).toContain('归档于')
    const labels = wrapper.findAll('button').map((b) => b.text())
    for (const action of ['归档', '撤销验收', '放弃并归档', '继续', '重新开始', '通过', '退回']) {
      expect(labels).not.toContain(action)
    }
  })
})

describe('TaskDetailDrawer 关闭行为', () => {
  it('ESC 键 emit close', async () => {
    const wrapper = await mountDrawer(makeTask())

    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
    expect(wrapper.emitted('close')).toHaveLength(1)
  })

  it('遮罩点击 emit close', async () => {
    const wrapper = await mountDrawer(makeTask())

    await wrapper.find('[data-testid="task-drawer-overlay"]').trigger('click')
    expect(wrapper.emitted('close')).toHaveLength(1)
  })

  it('确认框打开时 ESC 先关闭确认框，再次 ESC 才关闭抽屉', async () => {
    const wrapper = await mountDrawer(makeTask({ status: 'in_progress' }))

    await wrapper.findAll('button').find((b) => b.text() === '放弃并归档')!.trigger('click')
    await flushPromises()
    expect(wrapper.find('.modal').exists()).toBe(true)

    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
    await flushPromises()
    expect(wrapper.find('.modal').exists()).toBe(false)
    expect(wrapper.emitted('close')).toBeUndefined()
    expect(api.archiveTask).not.toHaveBeenCalled()

    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
    expect(wrapper.emitted('close')).toHaveLength(1)
  })
})
