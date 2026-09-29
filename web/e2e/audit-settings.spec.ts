import { test, expect } from './fixtures'

test.describe('审计日志与设置', () => {
  test('审计页渲染 harness 概览与日志列表', async ({ page }) => {
    await page.goto('/audit')

    await expect(page.getByText('审计日志')).toBeVisible()
    await expect(page.getByText('2 条')).toBeVisible()
    // Harness 四格概览
    await expect(page.getByText('落点观察')).toBeVisible()
    await expect(page.getByText('验收拦截')).toBeVisible()
    // 过滤器渲染（option 在闭合 select 中不可见，断言 select 本体）
    await expect(page.locator('select').first()).toBeVisible()
  })

  test('设置页重定向到组织概览，菜单分组完整', async ({ page }) => {
    await page.goto('/settings')

    await expect(page).toHaveURL(/\/settings\/org$/)
    // 分组：组织 / AI / 偏好设置
    await expect(page.getByText('组织', { exact: true }).first()).toBeVisible()
    await expect(page.getByText('偏好设置')).toBeVisible()
    // 常用子页入口
    for (const item of ['概览', '模型服务', '记忆引擎', '安全', '外观', '语言']) {
      await expect(page.getByRole('button', { name: new RegExp(item) }).first()).toBeVisible()
    }
  })

  test('设置子页导航：组织 → 模型服务', async ({ page }) => {
    await page.goto('/settings/org')

    await page.getByRole('button', { name: /模型服务/ }).first().click()
    await expect(page).toHaveURL(/\/settings\/providers$/)
  })
})
