import { test, expect, emitSSE, waitSseConnected } from './fixtures'

test.describe('聊天', () => {
  test('/chat 无选中房间时显示空状态', async ({ page }) => {
    await page.goto('/chat')
    await expect(page.getByText('选择一个对话开始聊天')).toBeVisible()
  })

  test('侧栏列出成员与群聊，打开群聊查看历史消息', async ({ page }) => {
    await page.goto('/chat')
    await expect(page.getByText('选择一个对话开始聊天')).toBeVisible()

    // 成员区：三位 agent
    for (const name of ['艾达', '小明', '贝拉']) {
      await expect(page.getByRole('button', { name: new RegExp(name) }).first()).toBeVisible()
    }
    // 群聊区：产品讨论组
    await expect(page.getByRole('button', { name: /产品讨论组/ })).toBeVisible()

    // 打开群聊 → 头部显示房间名 + 成员数，历史消息渲染
    await page.getByRole('button', { name: /产品讨论组/ }).click()
    await expect(page).toHaveURL(/\/chat\/room-general$/)
    const main = page.getByRole('main')
    await expect(main.getByText('3 位成员')).toBeVisible()
    await expect(main.getByText('大家好，新的迭代开始了', { exact: true })).toBeVisible()
    await expect(main.getByText('收到！我先梳理一下需求', { exact: true })).toBeVisible()
  })

  test('发送消息：输入 → Enter → 用户气泡出现在聊天流', async ({ page, world }) => {
    await page.goto('/chat/room-general')

    const input = page.getByPlaceholder('输入消息... (Enter 发送, Shift+Enter 换行)')
    await input.fill('明天几点开评审会？')
    await input.press('Enter')

    await expect(page.getByRole('main').getByText('明天几点开评审会？', { exact: true })).toBeVisible()

    // POST 响应被 store 入列（sender_id = user）
    const sent = world.messages.find((m) => m.content === '明天几点开评审会？')
    expect(sent?.sender_id).toBe('user')
    expect(sent?.room_id).toBe('room-general')
  })

  test('流式回复全旅程：思考 → 流式气泡 → 定稿消息', async ({ page, request }) => {
    await page.goto('/chat/room-general')
    await waitSseConnected(request)

    // 用户发送消息，触发 agent 回复（SSE 阶段一：agent.thinking）
    await page.getByPlaceholder('输入消息... (Enter 发送, Shift+Enter 换行)').fill('帮我列个计划')
    await page.getByPlaceholder('输入消息... (Enter 发送, Shift+Enter 换行)').press('Enter')

    await emitSSE(request, {
      type: 'agent.thinking',
      timestamp: new Date().toISOString(),
      room_id: 'room-general',
      agent_id: 'agent-xiao',
      data: { agent_id: 'agent-xiao', room_id: 'room-general' },
    })
    await expect(page.getByText('正在思考').first()).toBeVisible()

    // 阶段二：stream.delta → 流式气泡出现部分内容
    await emitSSE(request, {
      type: 'stream.delta',
      timestamp: new Date().toISOString(),
      room_id: 'room-general',
      agent_id: 'agent-xiao',
      data: { message_id: 'msg-stream-e2e', delta: '好的，我先整理一个', block_type: 'text' },
    })
    await expect(page.getByText('好的，我先整理一个', { exact: true })).toBeVisible()

    // 阶段三：delta 续写 → stream.end → room.message 定稿
    await emitSSE(request, [
      {
        type: 'stream.delta',
        timestamp: new Date().toISOString(),
        room_id: 'room-general',
        agent_id: 'agent-xiao',
        data: { message_id: 'msg-stream-e2e', delta: '三步计划。', block_type: 'text' },
      },
      {
        type: 'stream.end',
        timestamp: new Date().toISOString(),
        room_id: 'room-general',
        data: { message_id: 'msg-stream-e2e', content: '好的，我先整理一个三步计划。' },
      },
      {
        type: 'room.message',
        timestamp: new Date().toISOString(),
        room_id: 'room-general',
        data: {
          id: 'msg-final-e2e',
          room_id: 'room-general',
          sender_id: 'agent-xiao',
          type: 'text',
          content: '好的，我先整理一个三步计划。',
          created_at: new Date().toISOString(),
        },
      },
    ])

    // 定稿消息以普通气泡渲染，流式条目已被 stream.end 清除
    await expect(page.getByText('好的，我先整理一个三步计划。', { exact: true })).toBeVisible()
  })

  test('其他房间来新消息 → 侧栏成员项出现未读徽标', async ({ page, request }) => {
    await page.goto('/chat')
    await expect(page.getByText('选择一个对话开始聊天')).toBeVisible()
    await waitSseConnected(request)

    // 给一个未打开的房间（DM 小明）推一条 agent 消息
    await emitSSE(request, {
      type: 'room.message',
      timestamp: new Date().toISOString(),
      room_id: 'room-direct-xiao',
      data: {
        id: 'msg-unread-e2e',
        room_id: 'room-direct-xiao',
        sender_id: 'agent-xiao',
        type: 'text',
        content: '有一条新消息',
        created_at: new Date().toISOString(),
      },
    })

    // 成员区小明的入口出现未读徽标「1」
    // （unread_count 是浏览器侧 store 状态，Node 侧 world 不可见，不做回流断言）
    const xiaoEntry = page.getByRole('button', { name: /小明/ }).first()
    await expect(xiaoEntry.locator('.bg-error')).toHaveText(/^1$/)
  })

  test('房间内搜索消息：输入关键词 → 命中结果列表', async ({ page }) => {
    await page.goto('/chat/room-general')

    await page.getByTitle('搜索消息').click()
    await page.getByPlaceholder('搜索消息内容...').fill('需求')
    await page.getByPlaceholder('搜索消息内容...').press('Enter')

    await expect(page.getByText('1 条结果')).toBeVisible()
    // 搜索结果行的消息正文（与聊天流里的气泡同名文本区分开）
    await expect(page.locator('div.line-clamp-2').filter({ hasText: '收到！我先梳理一下需求' })).toBeVisible()
  })

  test('直聊成员：从成员区点开小明 → 跳转到 DM 房间', async ({ page }) => {
    await page.goto('/chat')
    await expect(page.getByText('选择一个对话开始聊天')).toBeVisible()

    await page.getByRole('button', { name: /小明/ }).first().click()

    await expect(page).toHaveURL(/\/chat\/room-direct-xiao$/)
    // 直聊头部显示成员名与角色
    const main = page.getByRole('main')
    await expect(main.getByText('小明', { exact: true })).toBeVisible()
    await expect(main.getByText('工程师', { exact: true })).toBeVisible()
  })
})
