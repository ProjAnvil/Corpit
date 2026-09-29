import { test, expect } from './fixtures'

test.describe('概览仪表盘', () => {
  test('KPI 行渲染 fixture 数据派生的指标', async ({ page }) => {
    await page.goto('/dashboard')

    // KPI #1：Agent 总数 = 3（艾达/小明/贝拉）
    await expect(page.getByText('3', { exact: true }).first()).toBeVisible()

    // KPI #2：活跃 Agent = 1 / 3（艾达 thinking，其余 idle），副信息含 idle/active 计数
    await expect(page.getByText('1 / 3', { exact: true })).toBeVisible()
    await expect(page.getByText('idle: 2', { exact: true })).toBeVisible()
    await expect(page.getByText('active: 1', { exact: true })).toBeVisible()

    // KPI #3：房间总数 = 2（1 群聊 + 1 DM）
    await expect(page.getByText('1 群聊')).toBeVisible()
    await expect(page.getByText('1 DM')).toBeVisible()

    // Hero：公司名
    await expect(page.getByText('星尘科技')).toBeVisible()

    // 可视化行：状态环图（svg）渲染
    await expect(page.locator('svg').first()).toBeVisible()
  })

  test('CTA「查看团队」跳转到成员页', async ({ page }) => {
    await page.goto('/dashboard')

    await page.getByTestId('cta-team').click()
    await expect(page).toHaveURL(/\/agents$/)
    await expect(page.getByText('选择一位成员')).toBeVisible()
  })

  test('创建群聊全流程：填表 → 提交 → 跳转新房间', async ({ page, world }) => {
    await page.goto('/dashboard')

    await page.getByTestId('cta-create').click()
    const dialog = page.locator('.modal')
    await expect(dialog).toBeVisible()

    // 填写群聊名称 + 选择两位成员
    await dialog.getByPlaceholder('例如：Sprint 23 规划').fill('新项目群')
    await dialog.getByText('小明', { exact: true }).click()
    await dialog.getByText('贝拉', { exact: true }).click()

    await dialog.locator('.modal-action').getByRole('button', { name: '创建群聊' }).click()

    // 跳转到新房间路由（world 内新房间 id 为 room-100）
    await expect(page).toHaveURL(new RegExp(`/chat/${world.rooms.find((r) => r.name === '新项目群')?.id}$`))
    await expect(page.getByRole('main').getByText('新项目群', { exact: true })).toBeVisible()

    // 后端收到了正确的创建请求体
    expect(world.createRoomRequests).toHaveLength(1)
    expect(world.createRoomRequests[0]).toMatchObject({
      name: '新项目群',
      agent_ids: ['agent-xiao', 'agent-bella'],
      scheduler_type: 'event_driven',
    })
  })
})
