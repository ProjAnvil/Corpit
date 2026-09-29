import { test, expect } from './fixtures'

test.describe('成员管理', () => {
  test('成员页侧栏按部门分组展示', async ({ page }) => {
    await page.goto('/agents')

    // 路由视图就绪（排除 router 初始导航未完成的竞态）后侧栏为分组模式
    await expect(page.getByText('选择一位成员')).toBeVisible()
    const sidebar = page.getByRole('complementary')
    await expect(sidebar.getByText('工程部', { exact: true })).toBeVisible()
    await expect(sidebar.getByText('产品部', { exact: true })).toBeVisible()
  })

  test('选择成员 → 详情页渲染档案与设置页签', async ({ page }) => {
    await page.goto('/agents')
    // 等路由视图挂载，避免点击落在初始导航前的 chat 模式侧栏上
    await expect(page.getByText('选择一位成员')).toBeVisible()

    await page.getByRole('button', { name: /小明/ }).first().click()
    await expect(page).toHaveURL(/\/agents\/agent-xiao$/)

    const main = page.getByRole('main')
    // 头部：名字 + 角色 + 部门（页面下方 strong 标签也会出现成员名，取首个）
    await expect(main.getByText('小明', { exact: true }).first()).toBeVisible()
    await expect(main.getByText('工程师', { exact: true }).first()).toBeVisible()
    await expect(main.getByText('工程部', { exact: true }).first()).toBeVisible()

    // 设置页签导航
    for (const tab of ['简介', '性格特征', '工具权限', '外部技能', '模型设置', '权限审批']) {
      await expect(page.getByRole('button', { name: tab, exact: true })).toBeVisible()
    }
  })

  test('切到「性格特征」页签渲染人设表单', async ({ page }) => {
    await page.goto('/agents/agent-xiao')
    await expect(page.getByRole('main').getByText('小明', { exact: true }).first()).toBeVisible()

    await page.getByRole('button', { name: '性格特征', exact: true }).click()
    // persona 文本域回填 mock 的人设
    await expect(page.getByPlaceholder(/严谨细致的代码审查者/)).toHaveValue('认真负责，沟通清晰')
  })

  test('成员侧栏搜索过滤', async ({ page }) => {
    await page.goto('/agents')
    await expect(page.getByText('选择一位成员')).toBeVisible()

    await page.getByPlaceholder('搜索...').fill('贝拉')
    await expect(page.getByRole('button', { name: /贝拉/ })).toHaveCount(1)
    await expect(page.getByRole('button', { name: /艾达/ })).toHaveCount(0)
  })
})
