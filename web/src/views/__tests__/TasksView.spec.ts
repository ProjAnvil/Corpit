/**
 * TasksView 卡片改造（P1a + 中断/归档）：
 *   - 卡片正面：紧凑 latest_run 徽标（结果文本移入抽屉）、步骤进度行
 *     （"2/4 · 当前：xxx" / "4/4 已完成"）、房间跳转图标按钮
 *   - 标题点击打开详情抽屉（整卡不再导航）
 *   - in_review 卡片：通过 / 退回（内联备注迷你表单）→ reviewTask + 静默刷新
 *   - blocked 卡片：继续（有步骤进度；失败/中断后免确认）/ 重新开始（确认框）
 *     → resumeTask / restartTask + 刷新
 *   - 已完成卡片：归档（直接）/ 撤销验收（review reopen）；列头「归档全部已完成」
 *   - 已归档视图：只读卡片（归档于 + 恢复 → unarchiveTask）
 *   - task.*（含 task.steps_updated）SSE 事件防抖合并为一次重新拉取
 */
import { describe, it, expect, vi, beforeEach } from 'vitest'
import { mount, flushPromises, type VueWrapper } from '@vue/test-utils'
import { setActivePinia, createPinia } from 'pinia'
import TasksView from '../TasksView.vue'
import { useRoomsStore } from '@/stores/rooms'
import type { Task, TaskRun, TaskStep, SSEEvent } from '@/types'
import * as api from '@/api/client'

const pushMock = vi.hoisted(() => vi.fn())

vi.mock('vue-router', () => ({
  useRouter: () => ({ push: pushMock }),
}))

vi.mock('@/api/client', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/api/client')>()
  // Anything this test does not stub explicitly becomes a vi.fn() instead
  // of the real client: a missed stub then fails loudly rather than
  // firing a real request that the view may swallow.
  const auto = Object.fromEntries(Object.keys(actual).map((k) => [k, vi.fn()]))
  return {
    ...auto,
    listTasks: vi.fn(),
    listRooms: vi.fn().mockResolvedValue({ rooms: [] }),
    assignTask: vi.fn(),
    reviewTask: vi.fn(),
    resumeTask: vi.fn(),
    restartTask: vi.fn(),
    archiveTask: vi.fn(),
    unarchiveTask: vi.fn(),
  }
})

const mockedListTasks = vi.mocked(api.listTasks)
const mockedReviewTask = vi.mocked(api.reviewTask)
const mockedResumeTask = vi.mocked(api.resumeTask)
const mockedRestartTask = vi.mocked(api.restartTask)
const mockedArchiveTask = vi.mocked(api.archiveTask)
const mockedUnarchiveTask = vi.mocked(api.unarchiveTask)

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

function makeSteps(overrides: Partial<TaskStep>[] = [
  { title: '梳理接口清单', status: 'done' },
  { title: '编写文档初稿', status: 'done' },
  { title: '补充示例', status: 'in_progress' },
  { title: '校对发布', status: 'pending' },
]): TaskStep[] {
  return overrides.map((s) => ({ updated_at: '2026-09-01T09:10:00+08:00', ...s })) as TaskStep[]
}

function makeTask(overrides: Partial<Task> = {}): Task {
  return {
    id: 'task-1',
    title: '编写 API 文档',
    assigned_to: 'agent-xiao',
    created_by: 'user',
    status: 'in_progress',
    priority: 2,
    created_at: '2026-09-01T09:00:00+08:00',
    updated_at: '2026-09-01T09:00:00+08:00',
    ...overrides,
  }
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

function seedTasks(items: Task[]) {
  mockedListTasks.mockResolvedValue({ items, next_cursor: '', has_more: false } as never)
}

async function mountView() {
  const wrapper = mount(TasksView)
  await flushPromises()
  return wrapper
}

/** 任务卡容器（列头也是 .card，用标题区分）。 */
function taskCard(wrapper: VueWrapper, title: string) {
  const card = wrapper.findAll('.card.bg-base-100').find((c) => c.text().includes(title))
  expect(card, `task card "${title}" should render`).toBeDefined()
  return card!
}

/** 按列头文字（待处理 / 进行中 / …）找到列容器。 */
function columnByLabel(wrapper: VueWrapper, label: string) {
  const col = wrapper.findAll('div[class*="min-w-[280px]"]').find((c) => c.text().includes(label))
  expect(col, `column "${label}" should render`).toBeDefined()
  return col!
}

async function settle(ms = 450) {
  await new Promise((resolve) => setTimeout(resolve, ms))
}

beforeEach(() => {
  setActivePinia(createPinia())
  vi.clearAllMocks()
  pushMock.mockClear()
  vi.mocked(api.listRooms).mockResolvedValue({ rooms: [] })
  vi.mocked(api.reviewTask).mockResolvedValue({} as never)
  mockedResumeTask.mockResolvedValue({} as never)
  mockedRestartTask.mockResolvedValue({} as never)
  mockedArchiveTask.mockResolvedValue({} as never)
  mockedUnarchiveTask.mockResolvedValue({} as never)
})

describe('TasksView latest run 展示（紧凑徽标）', () => {
  it('succeeded：卡片只显示徽标，报告文本在抽屉里', async () => {
    seedTasks([makeTask({ latest_run: makeRun({ status: 'succeeded' }) })])
    const wrapper = await mountView()

    const card = taskCard(wrapper, '编写 API 文档')
    expect(card.text()).toContain('执行完成')
    // 结果文本移入抽屉：卡片正面不再渲染报告与展开按钮
    expect(card.text()).not.toContain('第一行结论')
    expect(card.findAll('button').some((b) => b.text() === '展开')).toBe(false)

    // 标题打开抽屉 → 报告文本可见
    await card.findAll('button').find((b) => b.text().includes('编写 API 文档'))!.trigger('click')
    await flushPromises()
    const drawer = wrapper.find('[aria-label="任务详情"]')
    expect(drawer.exists()).toBe(true)
    expect(drawer.text()).toContain('第一行结论')
  })

  it('running：渲染「执行中」徽标带 spinner', async () => {
    seedTasks([makeTask({ latest_run: makeRun({ status: 'running', report: '', finished_at: undefined }) })])
    const wrapper = await mountView()

    const card = taskCard(wrapper, '编写 API 文档')
    const badge = card.findAll('.badge').find((b) => b.text().includes('执行中'))
    expect(badge).toBeDefined()
    expect(badge!.find('svg.animate-spin').exists()).toBe(true)
  })

  it('failed / interrupted：卡片显示徽标，错误说明在抽屉里', async () => {
    seedTasks([
      makeTask({
        id: 'task-f',
        title: '失败任务',
        latest_run: makeRun({ id: 'run-f', status: 'failed', report: '', error: '连接超时' }),
      }),
      makeTask({
        id: 'task-i',
        title: '中断任务',
        latest_run: makeRun({ id: 'run-i', status: 'interrupted', report: '', error: '被用户中断' }),
      }),
    ])
    const wrapper = await mountView()

    expect(taskCard(wrapper, '失败任务').text()).toContain('执行失败')
    expect(taskCard(wrapper, '中断任务').text()).toContain('已中断')

    const failedCard = taskCard(wrapper, '失败任务')
    await failedCard.findAll('button').find((b) => b.text().includes('失败任务'))!.trigger('click')
    await flushPromises()
    expect(wrapper.find('[aria-label="任务详情"]').text()).toContain('连接超时')
  })

  it('抽屉内结果文本默认收起，可展开收起', async () => {
    seedTasks([makeTask({ latest_run: makeRun() })])
    const wrapper = await mountView()

    await taskCard(wrapper, '编写 API 文档').findAll('button').find((b) => b.text().includes('编写 API 文档'))!.trigger('click')
    await flushPromises()
    const drawer = wrapper.find('[aria-label="任务详情"]')

    const result = drawer.find('.whitespace-pre-wrap')
    expect(result.classes()).toContain('line-clamp-3')
    await drawer.findAll('button').find((b) => b.text() === '展开')!.trigger('click')
    expect(drawer.find('.whitespace-pre-wrap').classes()).not.toContain('line-clamp-3')
    await drawer.findAll('button').find((b) => b.text() === '收起')!.trigger('click')
    expect(drawer.find('.whitespace-pre-wrap').classes()).toContain('line-clamp-3')
  })
})

describe('TasksView 步骤进度行', () => {
  it('渲染 "2/4 · 当前：{步骤}"（第一个 in_progress 步骤）', async () => {
    seedTasks([makeTask({ steps: makeSteps() })])
    const wrapper = await mountView()

    expect(taskCard(wrapper, '编写 API 文档').text()).toContain('2/4 · 当前：补充示例')
  })

  it('全部完成时渲染 "{n}/{n} 已完成"', async () => {
    seedTasks([
      makeTask({
        steps: makeSteps([
          { title: '收集资料', status: 'done' },
          { title: '归类整理', status: 'done' },
        ]),
      }),
    ])
    const wrapper = await mountView()

    expect(taskCard(wrapper, '编写 API 文档').text()).toContain('2/2 已完成')
  })

  it('没有步骤时不渲染进度行', async () => {
    seedTasks([makeTask()])
    const wrapper = await mountView()

    expect(taskCard(wrapper, '编写 API 文档').text()).not.toContain('当前：')
    expect(taskCard(wrapper, '编写 API 文档').text()).not.toContain('已完成')
  })
})

describe('TasksView 卡片交互（抽屉 / 房间跳转）', () => {
  it('标题点击打开抽屉且不触发导航；同一时间只有一个抽屉', async () => {
    seedTasks([makeTask()])
    const wrapper = await mountView()

    await taskCard(wrapper, '编写 API 文档').findAll('button').find((b) => b.text().includes('编写 API 文档'))!.trigger('click')
    await flushPromises()

    expect(wrapper.findAll('[aria-label="任务详情"]')).toHaveLength(1)
    expect(pushMock).not.toHaveBeenCalled()

    // 关闭后抽屉消失
    await wrapper.find('[data-testid="task-drawer-overlay"]').trigger('click')
    expect(wrapper.find('[aria-label="任务详情"]').exists()).toBe(false)
  })

  it('房间图标按钮跳转到对应房间（stopPropagation，不打开抽屉）', async () => {
    vi.mocked(api.listRooms).mockResolvedValue({
      rooms: [{ id: 'room-1', name: '产品讨论组' } as never],
    })
    seedTasks([makeTask({ room_id: 'room-1' })])
    const wrapper = await mountView()

    const card = taskCard(wrapper, '编写 API 文档')
    const roomBtn = card.findAll('button').find((b) => b.attributes('aria-label')?.startsWith('进入房间'))
    expect(roomBtn).toBeDefined()
    await roomBtn!.trigger('click')

    expect(pushMock).toHaveBeenCalledWith('/chat/room-1')
    expect(wrapper.find('[aria-label="任务详情"]').exists()).toBe(false)
  })
})

describe('TasksView 待验证审核', () => {
  it('in_review 卡片：通过 → reviewTask(approve) + 静默刷新，卡片移入已完成列', async () => {
    const review = makeTask({ id: 'task-r', title: '整理竞品调研笔记', status: 'in_review' })
    seedTasks([review])
    const wrapper = await mountView()

    const card = taskCard(wrapper, '整理竞品调研笔记')
    expect(columnByLabel(wrapper, '待验证').text()).toContain('整理竞品调研笔记')

    // 刷新后任务已完成（review 契约：approve → completed）
    seedTasks([makeTask({ id: 'task-r', title: '整理竞品调研笔记', status: 'completed' })])
    await card.findAll('button').find((b) => b.text() === '通过')!.trigger('click')
    await flushPromises()

    expect(api.reviewTask).toHaveBeenCalledWith('task-r', 'approve')
    expect(mockedListTasks.mock.calls.length).toBeGreaterThanOrEqual(2)
    expect(columnByLabel(wrapper, '已完成').text()).toContain('整理竞品调研笔记')
    expect(columnByLabel(wrapper, '待验证').text()).not.toContain('整理竞品调研笔记')
  })

  it('退回：内联备注迷你表单 → reviewTask(reject, note) + 刷新', async () => {
    const review = makeTask({ id: 'task-r', title: '整理竞品调研笔记', status: 'in_review' })
    seedTasks([review])
    const wrapper = await mountView()

    const card = taskCard(wrapper, '整理竞品调研笔记')
    await card.findAll('button').find((b) => b.text() === '退回')!.trigger('click')
    await flushPromises()

    // 迷你表单出现：备注输入 + 确认退回
    const input = card.find('input[placeholder="退回原因（可选）"]')
    expect(input.exists()).toBe(true)
    await input.setValue('缺少对比表格')

    seedTasks([makeTask({ id: 'task-r', title: '整理竞品调研笔记', status: 'assigned' })])
    await card.findAll('button').find((b) => b.text() === '确认退回')!.trigger('click')
    await flushPromises()

    expect(api.reviewTask).toHaveBeenCalledWith('task-r', 'reject', '缺少对比表格')
    expect(columnByLabel(wrapper, '待处理').text()).toContain('整理竞品调研笔记')
  })

  it('审核失败 → 内联错误信息，按钮恢复可用', async () => {
    seedTasks([makeTask({ id: 'task-r', title: '整理竞品调研笔记', status: 'in_review' })])
    mockedReviewTask.mockRejectedValueOnce(new Error('HTTP 400') as never)
    const wrapper = await mountView()

    const card = taskCard(wrapper, '整理竞品调研笔记')
    await card.findAll('button').find((b) => b.text() === '通过')!.trigger('click')
    await flushPromises()

    const errored = taskCard(wrapper, '整理竞品调研笔记')
    expect(errored.text()).toContain('操作失败：HTTP 400')
    const retryApprove = errored.findAll('button').find((b) => b.text() === '通过')
    expect(retryApprove).toBeDefined()
    expect(retryApprove!.attributes('disabled')).toBeUndefined()
  })

  it('非 in_review 卡片不显示通过 / 退回按钮', async () => {
    seedTasks([makeTask({ status: 'in_progress' })])
    const wrapper = await mountView()

    const buttons = taskCard(wrapper, '编写 API 文档').findAll('button').map((b) => b.text())
    expect(buttons).not.toContain('通过')
    expect(buttons).not.toContain('退回')
  })
})

describe('TasksView 阻塞任务（继续 / 重新开始）', () => {
  /** blocked + assigned with one done step (resume-eligible); latest run failed by default. */
  function blockedTask(overrides: Partial<Task> = {}): Task {
    return makeTask({
      id: 'task-b',
      title: '阻塞任务',
      status: 'blocked',
      steps: makeSteps([
        { title: '定位原因', status: 'done' },
        { title: '修复配置', status: 'in_progress' },
      ]),
      latest_run: makeRun({ id: 'run-b', status: 'failed', report: '', error: '上游 504' }),
      ...overrides,
    })
  }

  function buttonLabels(card: ReturnType<typeof taskCard>) {
    return card.findAll('button').map((b) => b.text())
  }

  it('有完成步骤 → 继续（主按钮）+ 重新开始；无完成步骤 → 只有重新开始', async () => {
    seedTasks([
      blockedTask(),
      blockedTask({
        id: 'task-b2',
        title: '无进度阻塞任务',
        steps: makeSteps([{ title: '定位原因', status: 'in_progress' }]),
      }),
      blockedTask({ id: 'task-b3', title: '无步骤阻塞任务', steps: undefined }),
    ])
    const wrapper = await mountView()

    const progressed = taskCard(wrapper, '阻塞任务')
    const resume = progressed.findAll('button').find((b) => b.text() === '继续')
    expect(resume).toBeDefined()
    expect(resume!.classes()).toContain('btn-primary')
    expect(buttonLabels(progressed)).toContain('重新开始')
    // 旧的「重试」已统一更名为「重新开始」
    expect(buttonLabels(progressed)).not.toContain('重试')

    for (const title of ['无进度阻塞任务', '无步骤阻塞任务']) {
      const labels = buttonLabels(taskCard(wrapper, title))
      expect(labels).not.toContain('继续')
      expect(labels).toContain('重新开始')
    }
  })

  it('未指派或非 blocked 的任务不显示继续 / 重新开始', async () => {
    seedTasks([
      blockedTask({ id: 'task-nb', title: '无负责人阻塞任务', assigned_to: undefined }),
      makeTask({ id: 'task-ip', title: '进行中任务', status: 'in_progress', steps: makeSteps() }),
    ])
    const wrapper = await mountView()

    for (const title of ['无负责人阻塞任务', '进行中任务']) {
      const labels = buttonLabels(taskCard(wrapper, title))
      expect(labels).not.toContain('继续')
      expect(labels).not.toContain('重新开始')
    }
  })

  it('继续（最新执行失败）→ 免确认直接 resumeTask，刷新后移回待处理列', async () => {
    seedTasks([blockedTask()])
    const wrapper = await mountView()

    seedTasks([blockedTask({ status: 'assigned' })])
    await taskCard(wrapper, '阻塞任务').findAll('button').find((b) => b.text() === '继续')!.trigger('click')
    await flushPromises()

    expect(wrapper.find('.modal').exists()).toBe(false)
    expect(api.resumeTask).toHaveBeenCalledWith('task-b')
    expect(api.restartTask).not.toHaveBeenCalled()
    expect(mockedListTasks.mock.calls.length).toBeGreaterThanOrEqual(2)
    expect(columnByLabel(wrapper, '待处理').text()).toContain('阻塞任务')
    expect(buttonLabels(taskCard(wrapper, '阻塞任务'))).not.toContain('继续')
  })

  it('继续（最新执行未失败 / 无执行）→ 先弹确认框，确认后才 resumeTask', async () => {
    seedTasks([blockedTask({ latest_run: undefined })])
    const wrapper = await mountView()

    await taskCard(wrapper, '阻塞任务').findAll('button').find((b) => b.text() === '继续')!.trigger('click')
    await flushPromises()

    const modal = wrapper.find('.modal')
    expect(modal.exists()).toBe(true)
    expect(modal.text()).toContain('继续任务')
    expect(api.resumeTask).not.toHaveBeenCalled()

    await wrapper.find('[data-testid="confirm-confirm"]').trigger('click')
    await flushPromises()

    expect(api.resumeTask).toHaveBeenCalledWith('task-b')
    expect(wrapper.find('.modal').exists()).toBe(false)
  })

  it('重新开始 → 确认框（取消不发请求；确认后 restartTask + 刷新）', async () => {
    seedTasks([blockedTask()])
    const wrapper = await mountView()

    const card = taskCard(wrapper, '阻塞任务')
    await card.findAll('button').find((b) => b.text() === '重新开始')!.trigger('click')
    await flushPromises()
    expect(wrapper.find('.modal').text()).toContain('重新开始任务')

    // 取消：关闭确认框，不发请求
    await wrapper.find('[data-testid="confirm-cancel"]').trigger('click')
    await flushPromises()
    expect(wrapper.find('.modal').exists()).toBe(false)
    expect(api.restartTask).not.toHaveBeenCalled()

    // 再次点击并确认
    seedTasks([blockedTask({ status: 'assigned' })])
    await taskCard(wrapper, '阻塞任务').findAll('button').find((b) => b.text() === '重新开始')!.trigger('click')
    await flushPromises()
    await wrapper.find('[data-testid="confirm-confirm"]').trigger('click')
    await flushPromises()

    expect(api.restartTask).toHaveBeenCalledTimes(1)
    expect(api.restartTask).toHaveBeenCalledWith('task-b')
    expect(api.resumeTask).not.toHaveBeenCalled()
    expect(columnByLabel(wrapper, '待处理').text()).toContain('阻塞任务')
  })

  it('继续失败 → 内联错误信息，按钮恢复可用', async () => {
    seedTasks([blockedTask()])
    mockedResumeTask.mockRejectedValueOnce(new Error('task is not blocked') as never)
    const wrapper = await mountView()

    await taskCard(wrapper, '阻塞任务').findAll('button').find((b) => b.text() === '继续')!.trigger('click')
    await flushPromises()

    const errored = taskCard(wrapper, '阻塞任务')
    expect(errored.text()).toContain('操作失败：task is not blocked')
    const again = errored.findAll('button').find((b) => b.text() === '继续')
    expect(again).toBeDefined()
    expect(again!.attributes('disabled')).toBeUndefined()
  })
})

describe('TasksView 已完成卡片（归档 / 撤销验收）', () => {
  it('completed：归档（直接，无确认）→ archiveTask(id) + 刷新后从看板消失', async () => {
    seedTasks([makeTask({ id: 'task-c', title: '部署测试环境', status: 'completed' })])
    const wrapper = await mountView()

    seedTasks([])
    await taskCard(wrapper, '部署测试环境').findAll('button').find((b) => b.text() === '归档')!.trigger('click')
    await flushPromises()

    expect(wrapper.find('.modal').exists()).toBe(false)
    expect(api.archiveTask).toHaveBeenCalledWith('task-c')
    expect(columnByLabel(wrapper, '已完成').text()).not.toContain('部署测试环境')
  })

  it('completed：撤销验收 → reviewTask(reopen) + 刷新，卡片移入待验证列', async () => {
    seedTasks([makeTask({ id: 'task-c', title: '部署测试环境', status: 'completed' })])
    const wrapper = await mountView()

    seedTasks([makeTask({ id: 'task-c', title: '部署测试环境', status: 'in_review' })])
    await taskCard(wrapper, '部署测试环境').findAll('button').find((b) => b.text() === '撤销验收')!.trigger('click')
    await flushPromises()

    expect(api.reviewTask).toHaveBeenCalledWith('task-c', 'reopen')
    expect(columnByLabel(wrapper, '待验证').text()).toContain('部署测试环境')
    expect(columnByLabel(wrapper, '已完成').text()).not.toContain('部署测试环境')
  })

  it('cancelled 卡片只有归档（无撤销验收）；未结束卡片无归档按钮', async () => {
    seedTasks([
      makeTask({ id: 'task-x', title: '已取消任务', status: 'cancelled' }),
      makeTask({ id: 'task-ip', title: '进行中任务', status: 'in_progress' }),
    ])
    const wrapper = await mountView()

    const cancelled = taskCard(wrapper, '已取消任务').findAll('button').map((b) => b.text())
    expect(cancelled).toContain('归档')
    expect(cancelled).not.toContain('撤销验收')

    const active = taskCard(wrapper, '进行中任务').findAll('button').map((b) => b.text())
    expect(active).not.toContain('归档')
    // 放弃并归档只在抽屉里提供
    expect(active).not.toContain('放弃并归档')
  })

  it('归档失败 → 内联错误信息', async () => {
    seedTasks([makeTask({ id: 'task-c', title: '部署测试环境', status: 'completed' })])
    mockedArchiveTask.mockRejectedValueOnce(new Error('HTTP 400') as never)
    const wrapper = await mountView()

    await taskCard(wrapper, '部署测试环境').findAll('button').find((b) => b.text() === '归档')!.trigger('click')
    await flushPromises()

    expect(taskCard(wrapper, '部署测试环境').text()).toContain('操作失败：HTTP 400')
  })
})

describe('TasksView 归档全部已完成（列头批量）', () => {
  it('逐个 archiveTask 已完成任务（不含已取消），仅一次静默刷新，并显示内联计数', async () => {
    seedTasks([
      makeTask({ id: 'task-c1', title: '已完成一', status: 'completed' }),
      makeTask({ id: 'task-c2', title: '已完成二', status: 'completed' }),
      makeTask({ id: 'task-x', title: '已取消任务', status: 'cancelled' }),
      makeTask({ id: 'task-ip', title: '进行中任务', status: 'in_progress' }),
    ])
    const wrapper = await mountView()
    mockedListTasks.mockClear()

    seedTasks([
      makeTask({ id: 'task-x', title: '已取消任务', status: 'cancelled' }),
      makeTask({ id: 'task-ip', title: '进行中任务', status: 'in_progress' }),
    ])
    const doneCol = columnByLabel(wrapper, '已完成')
    await doneCol.findAll('button').find((b) => b.text().includes('归档全部已完成'))!.trigger('click')
    await flushPromises()

    expect(mockedArchiveTask).toHaveBeenCalledTimes(2)
    expect(mockedArchiveTask).toHaveBeenCalledWith('task-c1')
    expect(mockedArchiveTask).toHaveBeenCalledWith('task-c2')
    expect(mockedListTasks).toHaveBeenCalledTimes(1)

    const col = columnByLabel(wrapper, '已完成')
    expect(col.text()).toContain('已归档 2 项')
    expect(col.text()).not.toContain('已完成一')
    expect(col.text()).toContain('已取消任务')
  })

  it('部分失败 → 计数 + 失败说明', async () => {
    seedTasks([
      makeTask({ id: 'task-c1', title: '已完成一', status: 'completed' }),
      makeTask({ id: 'task-c2', title: '已完成二', status: 'completed' }),
    ])
    mockedArchiveTask.mockResolvedValueOnce({} as never).mockRejectedValueOnce(new Error('HTTP 409') as never)
    const wrapper = await mountView()

    await columnByLabel(wrapper, '已完成').findAll('button').find((b) => b.text().includes('归档全部已完成'))!.trigger('click')
    await flushPromises()

    const text = columnByLabel(wrapper, '已完成').text()
    expect(text).toContain('已归档 1 项 · 失败 1 项')
    expect(text).toContain('HTTP 409')
  })

  it('没有已完成任务时按钮禁用', async () => {
    seedTasks([makeTask({ id: 'task-x', title: '已取消任务', status: 'cancelled' })])
    const wrapper = await mountView()

    const btn = columnByLabel(wrapper, '已完成').findAll('button').find((b) => b.text().includes('归档全部已完成'))
    expect(btn).toBeDefined()
    expect(btn!.attributes('disabled')).toBeDefined()
  })
})

describe('TasksView 已归档视图', () => {
  const archived = makeTask({
    id: 'task-a',
    title: '发布清单整理',
    status: 'completed',
    archived_at: '2026-09-02T10:00:00+08:00',
  })

  /** listTasks answers by board: archived opt → archived items, else active items. */
  function seedBoards(active: Task[], archivedItems: Task[]) {
    mockedListTasks.mockImplementation(async (_status?: string, opts?: { archived?: boolean }) =>
      ({ items: opts?.archived ? archivedItems : active, next_cursor: '', has_more: false }) as never,
    )
  }

  async function switchToArchived(wrapper: VueWrapper) {
    await wrapper.findAll('button').find((b) => b.text() === '已归档')!.trigger('click')
    await flushPromises()
  }

  it('切换「已归档」→ listTasks 带 archived 选项；卡片只读，显示归档于 + 恢复', async () => {
    seedBoards([makeTask({ id: 'task-ip', title: '进行中任务', status: 'in_progress' })], [archived])
    const wrapper = await mountView()
    expect(mockedListTasks).toHaveBeenLastCalledWith(undefined, undefined)
    expect(wrapper.text()).not.toContain('发布清单整理')

    await switchToArchived(wrapper)

    expect(mockedListTasks).toHaveBeenLastCalledWith(undefined, { archived: true })
    const card = taskCard(wrapper, '发布清单整理')
    expect(card.text()).toContain('归档于')
    const labels = card.findAll('button').map((b) => b.text())
    expect(labels).toContain('恢复')
    for (const action of ['归档', '撤销验收', '继续', '重新开始', '通过', '退回']) {
      expect(labels).not.toContain(action)
    }
    // 列头批量归档仅活动看板提供
    expect(wrapper.text()).not.toContain('归档全部已完成')
    expect(wrapper.text()).not.toContain('进行中任务')
  })

  it('已归档的 blocked / in_review 卡片同样只读', async () => {
    seedBoards(
      [],
      [
        makeTask({ id: 'task-ab', title: '归档阻塞任务', status: 'blocked', archived_at: '2026-09-02T10:00:00+08:00', steps: makeSteps() }),
        makeTask({ id: 'task-ar', title: '归档待验证任务', status: 'in_review', archived_at: '2026-09-02T10:00:00+08:00' }),
      ],
    )
    const wrapper = await mountView()
    await switchToArchived(wrapper)

    for (const title of ['归档阻塞任务', '归档待验证任务']) {
      const labels = taskCard(wrapper, title).findAll('button').map((b) => b.text())
      expect(labels).toContain('恢复')
      expect(labels).not.toContain('继续')
      expect(labels).not.toContain('重新开始')
      expect(labels).not.toContain('通过')
    }
  })

  it('恢复 → unarchiveTask + 刷新：卡片离开已归档视图；切回看板后回到原列', async () => {
    let archivedItems = [archived]
    let active: Task[] = []
    mockedListTasks.mockImplementation(async (_status?: string, opts?: { archived?: boolean }) =>
      ({ items: opts?.archived ? archivedItems : active, next_cursor: '', has_more: false }) as never,
    )
    mockedUnarchiveTask.mockImplementation(async () => {
      archivedItems = []
      active = [{ ...archived, archived_at: undefined }]
      return {} as never
    })
    const wrapper = await mountView()
    await switchToArchived(wrapper)

    await taskCard(wrapper, '发布清单整理').findAll('button').find((b) => b.text() === '恢复')!.trigger('click')
    await flushPromises()

    expect(api.unarchiveTask).toHaveBeenCalledWith('task-a')
    expect(wrapper.text()).not.toContain('发布清单整理')

    await wrapper.findAll('button').find((b) => b.text() === '看板')!.trigger('click')
    await flushPromises()
    expect(columnByLabel(wrapper, '已完成').text()).toContain('发布清单整理')
    // 回到活动看板：卡片不再显示归档于
    expect(taskCard(wrapper, '发布清单整理').text()).not.toContain('归档于')
  })

  it('发布清单整理的详情抽屉只读（无任何操作按钮）', async () => {
    seedBoards([], [archived])
    const wrapper = await mountView()
    await switchToArchived(wrapper)

    await taskCard(wrapper, '发布清单整理').findAll('button').find((b) => b.text().includes('发布清单整理'))!.trigger('click')
    await flushPromises()

    const drawer = wrapper.find('[aria-label="任务详情"]')
    expect(drawer.exists()).toBe(true)
    expect(drawer.text()).toContain('归档于')
    const labels = drawer.findAll('button').map((b) => b.text())
    for (const action of ['归档', '撤销验收', '放弃并归档', '恢复']) {
      expect(labels).not.toContain(action)
    }
  })
})

describe('TasksView SSE 实时刷新', () => {
  it('task.*（含 steps_updated）事件突发合并为一次重新拉取', async () => {
    const listeners = captureListeners()
    seedTasks([makeTask()])
    await mountView()
    mockedListTasks.mockClear()

    const dispatch = (type: string) => {
      for (const listener of listeners) listener({ type, timestamp: '' } as SSEEvent)
    }
    dispatch('task.created')
    dispatch('task.updated')
    dispatch('task.run_updated')
    dispatch('task.assigned')
    dispatch('task.completed')
    dispatch('task.steps_updated')

    await vi.waitFor(() => {
      expect(mockedListTasks).toHaveBeenCalledTimes(1)
    })
    await settle(400)
    expect(mockedListTasks).toHaveBeenCalledTimes(1)
  })

  it('run_updated 事件后拉取到新的 latest_run 并重渲染', async () => {
    const listeners = captureListeners()
    seedTasks([makeTask({ latest_run: makeRun({ status: 'succeeded' }) })])
    const wrapper = await mountView()

    seedTasks([makeTask({ latest_run: makeRun({ status: 'failed', report: '', error: '连接超时' }) })])
    for (const listener of listeners) {
      listener({ type: 'task.run_updated', timestamp: '', data: { run_id: 'run-1', task_id: 'task-1', status: 'failed' } } as SSEEvent)
    }

    await vi.waitFor(() => {
      expect(taskCard(wrapper, '编写 API 文档').text()).toContain('执行失败')
    })
  })

  it('steps_updated 事件后拉取到新步骤并渲染新进度文本', async () => {
    const listeners = captureListeners()
    seedTasks([makeTask({ steps: makeSteps() })])
    const wrapper = await mountView()
    expect(taskCard(wrapper, '编写 API 文档').text()).toContain('2/4 · 当前：补充示例')

    seedTasks([
      makeTask({
        steps: makeSteps([
          { title: '梳理接口清单', status: 'done' },
          { title: '编写文档初稿', status: 'done' },
          { title: '补充示例', status: 'done' },
          { title: '校对发布', status: 'in_progress' },
        ]),
      }),
    ])
    for (const listener of listeners) {
      listener({ type: 'task.steps_updated', timestamp: '', data: { task_id: 'task-1' } } as SSEEvent)
    }

    await vi.waitFor(() => {
      expect(taskCard(wrapper, '编写 API 文档').text()).toContain('3/4 · 当前：校对发布')
    })
  })

  it('无关事件不触发刷新', async () => {
    const listeners = captureListeners()
    seedTasks([makeTask()])
    await mountView()
    mockedListTasks.mockClear()

    for (const listener of listeners) listener({ type: 'room.message', timestamp: '' } as SSEEvent)
    await settle(450)

    expect(mockedListTasks).not.toHaveBeenCalled()
  })

  it('卸载后退订，事件不再触发刷新', async () => {
    const listeners = captureListeners()
    seedTasks([makeTask()])
    const wrapper = await mountView()
    mockedListTasks.mockClear()

    wrapper.unmount()
    for (const listener of listeners) listener({ type: 'task.run_updated', timestamp: '' } as SSEEvent)
    await settle(450)

    expect(mockedListTasks).not.toHaveBeenCalled()
  })
})
