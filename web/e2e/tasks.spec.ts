import { test, expect } from './fixtures'

test.describe('任务看板', () => {
  test('四列渲染任务并按状态归类', async ({ page }) => {
    await page.goto('/tasks')

    // 列头计数：待处理 1 / 进行中 1 / 审核中 0 / 已完成 1
    await expect(page.getByText('待处理', { exact: true })).toBeVisible()
    await expect(page.getByText('进行中', { exact: true }).first()).toBeVisible()
    await expect(page.getByText('审核中', { exact: true })).toBeVisible()
    await expect(page.getByText('已完成', { exact: true })).toBeVisible()

    // 任务卡：标题、优先级徽标、负责人
    await expect(page.getByText('编写 API 文档')).toBeVisible()
    await expect(page.getByText('设计登录页改版方案')).toBeVisible()
    await expect(page.getByText('高', { exact: true })).toBeVisible()
    await expect(page.getByText('小明', { exact: true }).first()).toBeVisible()

    // 审核中列空态
    await expect(page.getByText('暂无任务').first()).toBeVisible()
  })

  test('点击带上下文房间的任务卡 → 跳转到对应聊天', async ({ page }) => {
    await page.goto('/tasks')

    await page.getByText('编写 API 文档').click()

    await expect(page).toHaveURL(/\/chat\/room-general$/)
    await expect(page.getByRole('main').getByText('产品讨论组', { exact: true })).toBeVisible()
  })
})
