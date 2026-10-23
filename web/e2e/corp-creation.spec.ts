import { test, expect } from './fixtures'

test.describe('新建公司', () => {
  test('选模板 → 填名称 → 创建 → 切换到新公司', async ({ page, world }) => {
    await page.goto('/settings/org')
    await expect(page.getByRole('heading', { name: '概览' })).toBeVisible()

    // 切换前：初始公司的 3 名员工 / 2 个部门
    await expect(page.getByTestId('stat-agent-count')).toHaveText('3')
    await expect(page.getByTestId('stat-department-count')).toHaveText('2')

    await page.getByRole('button', { name: '新建公司' }).click()

    const dialog = page.locator('.modal')
    await expect(dialog.getByRole('heading', { name: '新建公司' })).toBeVisible()

    // 五个模板卡片，it-studio（软件工作室）带「默认」标记
    const templates = dialog.getByRole('radio')
    await expect(templates).toHaveCount(5)
    await expect(templates.filter({ hasText: '软件工作室' }).getByText('默认')).toBeVisible()

    // 选中独立游戏工作室后，使命自动跟随模板
    await templates.filter({ hasText: '独立游戏工作室' }).click()
    await expect(dialog.locator('textarea')).toHaveValue('用一支小而精的团队，做出让人记住的独立游戏')

    await dialog.getByPlaceholder('例如：星尘科技').fill('像素熔炉')
    await dialog.locator('.modal-action').getByRole('button', { name: '创建公司' }).click()

    // 对话框关闭 + 成功提示
    await expect(page.locator('.modal')).toHaveCount(0)
    await expect(page.getByRole('status')).toContainText('公司已创建并切换')

    // 顶栏/公司信息卡换成新公司（world.corp 被 switch 换掉了）
    await expect(page.getByText('像素熔炉')).toBeVisible()
    expect(world.corp.name).toBe('像素熔炉')
    expect(world.corp.mission).toBe('用一支小而精的团队，做出让人记住的独立游戏')

    // 创建请求带上了选中的模板 id
    expect(world.createCorpRequests).toHaveLength(1)
    expect(world.createCorpRequests[0]).toMatchObject({
      name: '像素熔炉',
      template_id: 'game-studio',
    })

    // 组织树切成新公司的（模板预置 5 人 / 4 部门），而不是旧公司那一拨
    await expect(page.getByTestId('stat-agent-count')).toHaveText('5')
    await expect(page.getByTestId('stat-department-count')).toHaveText('4')
  })

  test('模板卡片可用键盘选择，Esc 关闭对话框', async ({ page }) => {
    await page.goto('/settings/org')

    await page.getByRole('button', { name: '新建公司' }).click()
    const dialog = page.locator('.modal')
    const templates = dialog.getByRole('radio')
    await expect(templates).toHaveCount(5)

    // 键盘可达：聚焦卡片后用空格键选中
    const target = templates.filter({ hasText: '独立游戏工作室' })
    await target.focus()
    await expect(target).toHaveAttribute('aria-checked', 'false')
    await page.keyboard.press('Space')
    await expect(target).toHaveAttribute('aria-checked', 'true')
    await expect(dialog.locator('textarea')).toHaveValue('用一支小而精的团队，做出让人记住的独立游戏')

    await page.keyboard.press('Escape')
    await expect(page.locator('.modal')).toHaveCount(0)
  })

  test('公司名为空时拦截创建并提示校验错误', async ({ page, world }) => {
    await page.goto('/settings/org')

    await page.getByRole('button', { name: '新建公司' }).click()
    const dialog = page.locator('.modal')
    await expect(dialog.getByRole('radio')).toHaveCount(5)

    await dialog.locator('.modal-action').getByRole('button', { name: '创建公司' }).click()

    // 校验错误出现，对话框不关闭，也没有发出创建请求
    await expect(dialog.getByText('请输入公司名称')).toBeVisible()
    await expect(dialog).toBeVisible()
    expect(world.createCorpRequests).toHaveLength(0)
    expect(world.corp.name).toBe('星尘科技')
  })
})
