import { defineConfig } from '@playwright/test'
import { mkdtempSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { randomBytes } from 'node:crypto'

// Playwright e2e：真实 Go 后端（每次运行全新系统临时数据目录）+ Vite dev server。
// 端口纪律：默认前端 15173（--strictPort）、后端 18080；本机 18080 可能被其他服务占用，
// 因此支持通过 SKILLHUB_E2E_WEB_PORT / SKILLHUB_E2E_API_PORT 指定隔离自定义端口（门禁脚本
// 会挑选空闲端口注入）。禁用其它常用开发端口；reuseExistingServer 全部 false，
// 绝不复用外部常驻服务；运行结束清理临时目录。
const VITE_PORT = Number(process.env.SKILLHUB_E2E_WEB_PORT || 15173)
const API_PORT = Number(process.env.SKILLHUB_E2E_API_PORT || 18080)

// 主进程与 worker 进程加载同一配置模块时共享同一个临时目录（worker 不另起新目录）。
const dataDir = process.env.SKILLHUB_E2E_DATA_DIR || mkdtempSync(join(tmpdir(), 'skillhub-e2e-data-'))
process.env.SKILLHUB_E2E_DATA_DIR = dataDir
process.env.E2E_DATA_DIR = dataDir
process.env.SKILLHUB_E2E_API_BASE = `http://localhost:${API_PORT}/api/v1`

// 预置环境管理员（不再依赖首注册提权）：每次运行随机生成，仅注入后端启动环境与
// global-setup 登录使用；主进程生成后写入 process.env，worker 进程继承同一组值。
const adminUsername =
  process.env.SKILLHUB_E2E_ADMIN_USERNAME || `wtadmin${randomBytes(4).toString('hex')}`
const adminPassword =
  process.env.SKILLHUB_E2E_ADMIN_PASSWORD || `E2e-${randomBytes(12).toString('hex')}`
process.env.SKILLHUB_E2E_ADMIN_USERNAME = adminUsername
process.env.SKILLHUB_E2E_ADMIN_PASSWORD = adminPassword

export default defineConfig({
  testDir: './tests/e2e',
  timeout: 90_000,
  expect: { timeout: 15_000 },
  retries: 0,
  workers: 3,
  forbidOnly: true,
  globalSetup: './tests/e2e/global-setup',
  globalTeardown: './tests/e2e/global-teardown',
  use: {
    baseURL: `http://localhost:${VITE_PORT}`,
    trace: 'retain-on-failure'
  },
  webServer: [
    {
      command: 'go run .',
      cwd: '../server',
      url: `http://localhost:${API_PORT}/api/v1/healthz`,
      reuseExistingServer: false,
      timeout: 120_000,
      env: {
        PORT: String(API_PORT),
        DATA_DIR: dataDir,
        GIN_MODE: 'test',
        BOOTSTRAP_ADMIN_USERNAME: adminUsername,
        BOOTSTRAP_ADMIN_PASSWORD: adminPassword
      }
    },
    {
      command: `npm run dev -- --port ${VITE_PORT} --strictPort`,
      url: `http://localhost:${VITE_PORT}`,
      reuseExistingServer: false,
      timeout: 120_000,
      env: {
        SKILLHUB_API: `http://localhost:${API_PORT}`
      }
    }
  ]
})
