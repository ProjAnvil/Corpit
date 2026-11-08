import { test, expect, emitSSE, waitSseConnected } from './fixtures'
import type { Task, TaskStep } from '../src/types'

/** 列容器（列头也是 .card，任务卡用标题过滤）。 */
function taskCard(page: import('@playwright/test').Page, title: string) {
  return page.locator('.card').filter({ hasText: title })
}

/** 「待处理」/「进行中」等列头的所在列容器。 */
function columnOf(page: import('@playwright/test').Page, label: string) {
  return page
    .getByText(label, { exact: true })
    .first()
    .locator('xpath=ancestor::div[contains(@class, "min-w-[280px]")]')
}

/** 卡片标题按钮（点击打开详情抽屉）。 */
function titleButton(page: import('@playwright/test').Page, title: string) {
  return taskCard(page, title).getByRole('button', { name: `查看任务「${title}」` })
}

test.describe('任务看板', () => {
  test('四列渲染任务并按状态归类', async ({ page }) => {
    await page.goto('/tasks')

    // 列头计数：待处理 1 / 进行中 1 / 待验证 1 / 已完成 1
    await expect(page.getByText('待处理', { exact: true })).toBeVisible()
    await expect(page.getByText('进行中', { exact: true }).first()).toBeVisible()
    await expect(page.getByText('待验证', { exact: true })).toBeVisible()
    await expect(page.getByText('已完成', { exact: true })).toBeVisible()

    // 任务卡：标题、优先级徽标、负责人
    await expect(page.getByText('编写 API 文档')).toBeVisible()
    await expect(page.getByText('设计登录页改版方案')).toBeVisible()
    await expect(page.getByText('高', { exact: true })).toBeVisible()
    await expect(page.getByText('小明', { exact: true }).first()).toBeVisible()

    // 待验证列包含待审核任务
    await expect(columnOf(page, '待验证').getByText('整理竞品调研笔记')).toBeVisible()
  })

  test('房间图标按钮跳转到对应聊天（整卡点击不再导航）', async ({ page }) => {
    await page.goto('/tasks')
    await expect(page.getByText('任务看板')).toBeVisible()

    const card = taskCard(page, '编写 API 文档')
    await card.getByRole('button', { name: /进入房间/ }).click()

    await expect(page).toHaveURL(/\/chat\/room-general$/)
    await expect(page.getByRole('main').getByText('产品讨论组', { exact: true })).toBeVisible()
  })

  test('卡片渲染步骤进度行（k/n · 当前步骤）', async ({ page }) => {
    await page.goto('/tasks')
    await expect(page.getByText('任务看板')).toBeVisible()

    // task-1：2 done + 1 in_progress
    const card = taskCard(page, '编写 API 文档')
    await expect(card.getByText('2/4 · 当前：补充示例', { exact: true })).toBeVisible()

    // 待验证任务步骤全完成 → "n/n 已完成"
    const reviewCard = taskCard(page, '整理竞品调研笔记')
    await expect(reviewCard.getByText('2/2 已完成', { exact: true })).toBeVisible()
  })

  test('标题点击打开详情抽屉；结果文本在抽屉内可展开收起，URL 保持 /tasks', async ({ page }) => {
    await page.goto('/tasks')
    // 断言路由视图就绪（避免初始导航未完成的竞态）
    await expect(page.getByText('任务看板')).toBeVisible()

    const card = taskCard(page, '编写 API 文档')
    await expect(card.getByText('执行完成', { exact: true })).toBeVisible()
    // 结果文本移入抽屉：卡片正面不再渲染报告
    await expect(card.getByText('已完成 v1 接口文档初稿')).toHaveCount(0)

    // 标题点击打开抽屉，URL 保持 /tasks
    await titleButton(page, '编写 API 文档').click()
    const drawer = page.getByRole('dialog', { name: '任务详情' })
    await expect(drawer).toBeVisible()
    await expect(page).toHaveURL(/\/tasks$/)

    // 抽屉内容：状态、负责人、步骤全表、报告文本、最近活动
    //（步骤表里也有 sr-only 的「进行中」，状态断言取徽标那一个）
    await expect(drawer.locator('span.badge', { hasText: '进行中' }).first()).toBeVisible()
    await expect(drawer.getByText('小明', { exact: true })).toBeVisible()
    await expect(drawer.getByText('补充示例')).toBeVisible()
    await expect(drawer.getByText('校对发布')).toBeVisible()
    await expect(drawer.getByText('已完成 v1 接口文档初稿')).toBeVisible()
    await expect(drawer.getByText('读取 internal/api/handler.go', { exact: true })).toBeVisible()

    // 展开切换：展开 → 收起（点击不触发导航，URL 保持 /tasks）
    await drawer.getByRole('button', { name: '展开' }).click()
    await expect(drawer.getByRole('button', { name: '收起' })).toBeVisible()
    await expect(page).toHaveURL(/\/tasks$/)
    await drawer.getByRole('button', { name: '收起' }).click()
    await expect(drawer.getByRole('button', { name: '展开' })).toBeVisible()

    // ESC 关闭抽屉
    await page.keyboard.press('Escape')
    await expect(drawer).toHaveCount(0)
  })

  test('待验证卡片「通过」→ POST /tasks/:id/review 且移入已完成列', async ({ page, world }) => {
    await page.goto('/tasks')
    await expect(page.getByText('任务看板')).toBeVisible()

    const card = taskCard(page, '整理竞品调研笔记')
    await expect(columnOf(page, '待验证').getByText('整理竞品调研笔记')).toBeVisible()

    // 捕获审核发出的 POST 请求
    const reviewPosts: string[] = []
    page.on('request', (req) => {
      if (req.method() === 'POST' && req.url().includes('/api/v1/tasks/task-review/review')) {
        reviewPosts.push(req.postData() ?? '')
      }
    })

    await card.getByRole('button', { name: '通过', exact: true }).click()

    // 卡片移入「已完成」列；审核按钮随状态消失
    await expect(columnOf(page, '已完成').getByText('整理竞品调研笔记')).toBeVisible()
    await expect(columnOf(page, '待验证').getByText('整理竞品调研笔记')).toHaveCount(0)
    await expect(card.getByRole('button', { name: '通过', exact: true })).toHaveCount(0)

    // POST 请求确实携带 approve；world 中任务已完成（以页面 UI 为准的双重校验）
    expect(reviewPosts).toHaveLength(1)
    expect(reviewPosts[0]).toContain('approve')
    expect(world.tasks.find((t) => t.id === 'task-review')!.status).toBe('completed')
  })

  test('SSE task.run_updated 推送后看板自动刷新为新执行状态', async ({ page, request, world }) => {
    await page.goto('/tasks')
    await expect(page.getByText('任务看板')).toBeVisible()
    const card = taskCard(page, '编写 API 文档')
    await expect(card.getByText('执行完成', { exact: true })).toBeVisible()
    await waitSseConnected(request)

    // Node 侧变更 world（路由 mock 每次请求都读取它），再经 SSE 触发前端重新拉取
    const task = world.tasks.find((t) => t.id === 'task-1')!
    task.latest_run = {
      id: 'run-1b',
      task_id: 'task-1',
      agent_id: 'agent-xiao',
      status: 'failed',
      report: '',
      error: '连接超时，执行失败于第 3 步',
      started_at: '2026-09-01T09:30:00+08:00',
      finished_at: '2026-09-01T09:31:00+08:00',
    }

    await emitSSE(request, {
      type: 'task.run_updated',
      timestamp: new Date().toISOString(),
      data: { run_id: 'run-1b', task_id: 'task-1', agent_id: 'agent-xiao', status: 'failed' },
    })

    // 防抖 ~300ms 后刷新：新徽标出现，旧徽标消失
    await expect(card.getByText('执行失败', { exact: true })).toBeVisible()
    await expect(card.getByText('执行完成', { exact: true })).toHaveCount(0)

    // 错误说明在抽屉里（结果文本已从卡片正面移入）
    await titleButton(page, '编写 API 文档').click()
    const drawer = page.getByRole('dialog', { name: '任务详情' })
    await expect(drawer.getByText('连接超时，执行失败于第 3 步', { exact: true })).toBeVisible()
  })

  test('SSE task.steps_updated 触发刷新并渲染新步骤文本', async ({ page, request, world }) => {
    await page.goto('/tasks')
    await expect(page.getByText('任务看板')).toBeVisible()
    const card = taskCard(page, '编写 API 文档')
    await expect(card.getByText('2/4 · 当前：补充示例', { exact: true })).toBeVisible()
    await waitSseConnected(request)

    // Node 侧推进步骤：补充示例 → done，校对发布 → in_progress
    const task = world.tasks.find((t) => t.id === 'task-1')!
    const steps: TaskStep[] = [
      { title: '梳理接口清单', status: 'done', updated_at: '2026-09-01T09:12:00+08:00', run_id: 'run-1' },
      { title: '编写文档初稿', status: 'done', updated_at: '2026-09-01T09:16:00+08:00', run_id: 'run-1' },
      { title: '补充示例', status: 'done', updated_at: '2026-09-01T09:22:00+08:00', run_id: 'run-1' },
      { title: '校对发布', status: 'in_progress', updated_at: '2026-09-01T09:23:00+08:00', run_id: 'run-1' },
    ]
    task.steps = steps

    await emitSSE(request, {
      type: 'task.steps_updated',
      timestamp: new Date().toISOString(),
      data: { task_id: 'task-1', agent_id: 'agent-xiao', steps },
    })

    // 防抖 ~300ms 后刷新：新进度文本出现，旧文本消失
    await expect(card.getByText('3/4 · 当前：校对发布', { exact: true })).toBeVisible()
    await expect(card.getByText('2/4 · 当前：补充示例', { exact: true })).toHaveCount(0)
  })

  test('阻塞卡片「继续」→ POST /tasks/:id/resume 并移回待处理列（失败后无需确认）', async ({ page, world }) => {
    const blocked: Task = {
      id: 'task-blocked',
      title: '修复登录超时缺陷',
      assigned_to: 'agent-bella',
      created_by: 'user',
      status: 'blocked',
      priority: 2,
      created_at: '2026-09-01T09:00:00+08:00',
      updated_at: '2026-09-01T09:00:00+08:00',
      latest_run: {
        id: 'run-b1',
        task_id: 'task-blocked',
        agent_id: 'agent-bella',
        status: 'failed',
        report: '',
        error: '上游服务 504',
        started_at: '2026-09-01T09:40:00+08:00',
        finished_at: '2026-09-01T09:41:00+08:00',
      },
      steps: [
        { title: '定位超时原因', status: 'done', result: '网关 504 导致连接超时', updated_at: '2026-09-01T09:40:30+08:00', run_id: 'run-b1' },
        { title: '修复网关配置', status: 'in_progress', updated_at: '2026-09-01T09:40:50+08:00', run_id: 'run-b1' },
      ],
    }
    world.tasks.push(blocked)

    await page.goto('/tasks')
    await expect(page.getByText('任务看板')).toBeVisible()

    const card = taskCard(page, '修复登录超时缺陷')
    // 初始在「进行中」列（blocked 归入进行中）；有完成步骤 → 继续（主按钮）+ 重新开始
    await expect(columnOf(page, '进行中').getByText('修复登录超时缺陷')).toBeVisible()
    await expect(card.getByRole('button', { name: '继续', exact: true })).toBeVisible()
    await expect(card.getByRole('button', { name: '重新开始', exact: true })).toBeVisible()

    // 捕获继续发出的 POST 请求
    const resumePosts: string[] = []
    page.on('request', (req) => {
      if (req.method() === 'POST' && req.url().includes('/api/v1/tasks/task-blocked/resume')) {
        resumePosts.push(req.postData() ?? '')
      }
    })

    // 最新执行已失败 → 继续是显而易见的恢复动作，不弹确认框
    //（ConfirmDialog 的 <dialog> 无可访问名称，按 .modal 定位）
    await card.getByRole('button', { name: '继续', exact: true }).click()
    await expect(page.locator('dialog.modal')).toHaveCount(0)

    // 卡片移入「待处理」列（assigned 归入待处理），阻塞按钮随状态消失
    await expect(columnOf(page, '待处理').getByText('修复登录超时缺陷')).toBeVisible()
    await expect(columnOf(page, '进行中').getByText('修复登录超时缺陷')).toHaveCount(0)

    // POST /resume 确实发出（route mock 已把 world 中的任务置回 assigned）
    expect(resumePosts).toHaveLength(1)
    expect(world.tasks.find((t) => t.id === 'task-blocked')!.status).toBe('assigned')
  })

  test('阻塞卡片「重新开始」→ 确认框 → POST /tasks/:id/restart 且步骤清零', async ({ page, world }) => {
    const blocked: Task = {
      id: 'task-blocked',
      title: '修复登录超时缺陷',
      assigned_to: 'agent-bella',
      created_by: 'user',
      status: 'blocked',
      priority: 2,
      created_at: '2026-09-01T09:00:00+08:00',
      updated_at: '2026-09-01T09:00:00+08:00',
      latest_run: {
        id: 'run-b1',
        task_id: 'task-blocked',
        agent_id: 'agent-bella',
        status: 'interrupted',
        report: '',
        error: '应用重启，执行被中断',
        started_at: '2026-09-01T09:40:00+08:00',
        finished_at: '2026-09-01T09:41:00+08:00',
      },
      steps: [
        { title: '定位超时原因', status: 'done', result: '网关 504 导致连接超时', updated_at: '2026-09-01T09:40:30+08:00', run_id: 'run-b1' },
        { title: '修复网关配置', status: 'pending', updated_at: '2026-09-01T09:40:00+08:00', run_id: 'run-b1' },
      ],
    }
    world.tasks.push(blocked)

    await page.goto('/tasks')
    await expect(page.getByText('任务看板')).toBeVisible()

    const card = taskCard(page, '修复登录超时缺陷')
    await expect(columnOf(page, '进行中').getByText('修复登录超时缺陷')).toBeVisible()

    const restartPosts: string[] = []
    page.on('request', (req) => {
      if (req.method() === 'POST' && req.url().includes('/api/v1/tasks/task-blocked/restart')) {
        restartPosts.push(req.postData() ?? '')
      }
    })

    // 点击「重新开始」先弹确认框，未确认前不发请求
    //（ConfirmDialog 的 <dialog> 无可访问名称，按 .modal + 标题文本定位）
    await card.getByRole('button', { name: '重新开始', exact: true }).click()
    const dialog = page.locator('dialog.modal', { hasText: '重新开始任务' })
    await expect(dialog).toBeVisible()
    expect(restartPosts).toHaveLength(0)

    await dialog.getByTestId('confirm-confirm').click()
    await expect(dialog).toHaveCount(0)

    // 卡片移入「待处理」列；world 中步骤进度被清零（全部重做）
    await expect(columnOf(page, '待处理').getByText('修复登录超时缺陷')).toBeVisible()
    await expect(columnOf(page, '进行中').getByText('修复登录超时缺陷')).toHaveCount(0)

    expect(restartPosts).toHaveLength(1)
    const after = world.tasks.find((t) => t.id === 'task-blocked')!
    expect(after.status).toBe('assigned')
    expect(after.steps!.map((s) => s.status)).toEqual(['pending', 'pending'])
  })

  test('「归档全部已完成」归档已完成卡片并从看板消失（world 变更 + 计数）', async ({ page, world }) => {
    await page.goto('/tasks')
    await expect(page.getByText('任务看板')).toBeVisible()

    // task-3 已完成，在「已完成」列
    await expect(columnOf(page, '已完成').getByText('部署测试环境')).toBeVisible()

    await columnOf(page, '已完成').getByRole('button', { name: '归档全部已完成' }).click()

    // 归档后从活动看板消失，列头显示内联计数
    await expect(columnOf(page, '已完成').getByText('部署测试环境')).toHaveCount(0)
    await expect(columnOf(page, '已完成').getByText('已归档 1 项', { exact: true })).toBeVisible()

    // route mock 已把 world 中的任务标记归档（archived_at）
    const archived = world.tasks.find((t) => t.id === 'task-3')!
    expect(archived.archived_at).toBeTruthy()
  })

  test('已归档视图列出归档任务（只读 + 归档于 + 恢复），恢复后回到看板', async ({ page, world }) => {
    // 直接在 world 中预置一个已归档任务
    world.tasks.find((t) => t.id === 'task-3')!.archived_at = '2026-09-02T10:00:00+08:00'

    await page.goto('/tasks')
    await expect(page.getByText('任务看板')).toBeVisible()

    // 活动看板排除已归档任务
    await expect(taskCard(page, '部署测试环境')).toHaveCount(0)

    // 切换到已归档视图
    await page.getByRole('button', { name: '已归档', exact: true }).click()
    const card = taskCard(page, '部署测试环境')
    await expect(card).toBeVisible()
    await expect(card.getByText(/^归档于/)).toBeVisible()

    // 只读：无审核 / 归档 / 撤销验收等操作按钮，仅保留「恢复」
    await expect(card.getByRole('button', { name: '撤销验收' })).toHaveCount(0)
    await expect(card.getByRole('button', { name: '归档', exact: true })).toHaveCount(0)
    await expect(card.getByRole('button', { name: '归档全部已完成' })).toHaveCount(0)

    const unarchivePosts: string[] = []
    page.on('request', (req) => {
      if (req.method() === 'POST' && req.url().includes('/api/v1/tasks/task-3/unarchive')) {
        unarchivePosts.push(req.postData() ?? '')
      }
    })

    await card.getByRole('button', { name: '恢复', exact: true }).click()

    // 恢复后从已归档视图消失
    await expect(taskCard(page, '部署测试环境')).toHaveCount(0)
    expect(unarchivePosts).toHaveLength(1)

    // 切回看板：任务回到「已完成」列（状态不变）
    await page.getByRole('button', { name: '看板', exact: true }).click()
    await expect(columnOf(page, '已完成').getByText('部署测试环境')).toBeVisible()
    expect(world.tasks.find((t) => t.id === 'task-3')!.archived_at).toBeUndefined()
  })

  test('已完成卡片「撤销验收」→ POST review reopen 且移回待验证列', async ({ page, world }) => {
    await page.goto('/tasks')
    await expect(page.getByText('任务看板')).toBeVisible()

    const card = taskCard(page, '部署测试环境')
    await expect(columnOf(page, '已完成').getByText('部署测试环境')).toBeVisible()

    const reviewPosts: string[] = []
    page.on('request', (req) => {
      if (req.method() === 'POST' && req.url().includes('/api/v1/tasks/task-3/review')) {
        reviewPosts.push(req.postData() ?? '')
      }
    })

    await card.getByRole('button', { name: '撤销验收' }).click()

    // completed → in_review：卡片移入「待验证」列
    await expect(columnOf(page, '待验证').getByText('部署测试环境')).toBeVisible()
    await expect(columnOf(page, '已完成').getByText('部署测试环境')).toHaveCount(0)

    expect(reviewPosts).toHaveLength(1)
    expect(reviewPosts[0]).toContain('reopen')
    expect(world.tasks.find((t) => t.id === 'task-3')!.status).toBe('in_review')
  })
})
