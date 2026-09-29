import { test, expect } from './fixtures'

test.describe('应用壳与导航', () => {
  test('根路径重定向到概览页，导航栏完整渲染', async ({ page }) => {
    await page.goto('/')

    await expect(page).toHaveURL(/\/dashboard$/)
    // NavRail 七个主导航 + 底部设置（exact 排除 CTA「查看团队」等同类文案）
    for (const label of ['概览', '聊天', '团队', '任务', '关系', '思考', '日志', '设置']) {
      await expect(page.getByRole('button', { name: label, exact: true })).toBeVisible()
    }
    // 概览页主内容挂载（KPI 行出现）
    await expect(page.getByText('Agent 总数')).toBeVisible()
  })

  test('导航栏切换各主页面', async ({ page }) => {
    await page.goto('/dashboard')

    await page.getByRole('button', { name: '团队', exact: true }).click()
    await expect(page).toHaveURL(/\/agents$/)
    await expect(page.getByText('选择一位成员')).toBeVisible()

    await page.getByRole('button', { name: '任务', exact: true }).click()
    await expect(page).toHaveURL(/\/tasks$/)
    await expect(page.getByText('任务看板')).toBeVisible()

    await page.getByRole('button', { name: '日志', exact: true }).click()
    await expect(page).toHaveURL(/\/audit$/)
    await expect(page.getByText('审计日志')).toBeVisible()

    await page.getByRole('button', { name: '设置', exact: true }).click()
    await expect(page).toHaveURL(/\/settings\/org$/)
  })

  test('聊天路由显示成员/群聊侧栏，其他路由不显示', async ({ page }) => {
    await page.goto('/chat')
    await expect(page.getByText('选择一个对话开始聊天')).toBeVisible()
    await expect(page.getByText('成员', { exact: true })).toBeVisible()
    await expect(page.getByText('群聊', { exact: true })).toBeVisible()

    await page.goto('/tasks')
    await expect(page.getByText('任务看板')).toBeVisible()
    await expect(page.getByText('成员', { exact: true })).toHaveCount(0)
  })

  test('页面标题为 Corpit', async ({ page }) => {
    await page.goto('/dashboard')
    await expect(page).toHaveTitle('Corpit')
  })
})
