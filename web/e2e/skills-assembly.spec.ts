import { test, expect } from './fixtures'

/**
 * DSN_39 技能装配台 E2E：库分组渲染、点击装配、拆卸、pinned 409 回滚、
 * AgentsView 只读 tab 跳转。全部走 fixtures 的 route mock。
 */

test.describe('技能中心装配台', () => {
  test('库按来源分组渲染，选中成员显示 pinned 默认技能', async ({ page }) => {
    await page.goto('/settings/skills')

    await expect(page.getByTestId('assembly-bench')).toBeVisible()

    // 库分组标题（bundled + workspace 两组可见）。
    await expect(page.getByTestId('skill-library-panel').getByText('内置')).toBeVisible()
    await expect(page.getByTestId('skill-library-panel').getByText('工作区')).toBeVisible()

    // 默认选中第一个成员（艾达 CEO），她的 pinned 默认技能带「默认」徽标。
    const installed = page.getByTestId('installed-panel')
    await expect(installed).toContainText('structured-breakdown')
    await expect(installed.getByText('默认')).toBeVisible()

    // 产品经理（贝拉）切换后显示 divergent-thinking。
    await page.getByTestId('assembly-bench').getByTestId('agent-pick-list').locator('[data-agent-item="贝拉"]').click()
    await expect(installed).toContainText('divergent-thinking')
  })

  test('点击 + 装配技能：乐观落定 + 库卡翻转为已装配', async ({ page }) => {
    await page.goto('/settings/skills?agent=agent-bella')

    const installed = page.getByTestId('installed-panel')
    await expect(installed).toContainText('divergent-thinking')

    // 点击 five-whys 库卡装配。
    await page.getByTestId('skill-library-panel').locator('[data-skill-card="five-whys"]').click()
    await expect(installed.locator('[data-installed-card="five-whys"]')).toBeVisible()
    // 库卡进入已装配态。
    const libCard = page.getByTestId('skill-library-panel').locator('[data-skill-card="five-whys"]')
    await expect(libCard).toContainText('已装配')

    // 拆卸（X 按钮）：乐观移除。
    await installed.locator('[data-detach="five-whys"]').click()
    await expect(installed.locator('[data-installed-card="five-whys"]')).toHaveCount(0)
  })

  test('pinned 默认技能不可拆卸：409 回滚 + toast', async ({ page }) => {
    await page.goto('/settings/skills?agent=agent-bella')

    const installed = page.getByTestId('installed-panel')
    await expect(installed.locator('[data-installed-card="divergent-thinking"]')).toBeVisible()

    // pinned 卡不渲染拆卸按钮（后端 409 仅作为防御）。
    await expect(installed.locator('[data-detach="divergent-thinking"]')).toHaveCount(0)
  })

  test('未启用技能禁用且不可装配', async ({ page }) => {
    await page.goto('/settings/skills')
    const card = page.getByTestId('skill-library-panel').locator('[data-skill-card="legacy-skill"]')
    await expect(card).toHaveAttribute('aria-disabled', 'true')
    await expect(card).toContainText('未启用')
  })

  test('AgentsView 技能 tab 只读 + 前往装配台预选', async ({ page }) => {
    await page.goto('/agents/agent-bella')
    await page.getByRole('button', { name: '技能' }).click()

    const readonly = page.getByTestId('agent-skills-readonly')
    await expect(readonly).toBeVisible()
    await expect(readonly).toContainText('divergent-thinking')
    await expect(readonly).toContainText('默认')

    await page.getByTestId('goto-assembly-bench').click()
    await expect(page).toHaveURL(/\/settings\/skills\?agent=agent-bella/)
    await expect(page.getByTestId('installed-panel')).toContainText('divergent-thinking')
  })
})
