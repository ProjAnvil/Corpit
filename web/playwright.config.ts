import { defineConfig, devices } from '@playwright/test'

/**
 * 前端 E2E 测试配置。
 *
 * 架构：真实浏览器 + 真实前端代码（vite dev server），后端 API 在
 * page.route 网络层 mock（见 e2e/fixtures.ts）；SSE 走 vite 插件
 * e2eSSEServer 的真实常驻连接（vite.config.ts，CORPIT_E2E=1 门控）。
 *
 * 运行：bun run test:e2e（调试：bun run test:e2e -- --ui）
 */
export default defineConfig({
  testDir: './e2e',
  fullyParallel: true,
  forbidOnly: !!process.env.CI,
  retries: process.env.CI ? 1 : 0,
  workers: process.env.CI ? 2 : undefined,
  reporter: [['list'], ['html', { open: 'never' }]],
  use: {
    baseURL: 'http://localhost:5180',
    locale: 'zh-CN',
    timezoneId: 'Asia/Shanghai',
    trace: 'retain-on-failure',
    screenshot: 'only-on-failure',
  },
  projects: [
    {
      name: 'chromium',
      use: { ...devices['Desktop Chrome'] },
    },
  ],
  webServer: {
    command: 'CORPIT_E2E=1 bun run dev --port 5180 --strictPort',
    url: 'http://localhost:5180',
    reuseExistingServer: !process.env.CI,
    timeout: 60_000,
    stdout: 'ignore',
    stderr: 'pipe',
  },
})
