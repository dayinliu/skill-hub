import { expect, type Page, type APIRequestContext } from '@playwright/test'
import { inflateRawSync, crc32 } from 'node:zlib'

/** 生成随机小写后缀（用户名/技能名片段），保证每条用例独立不依赖预置数据 */
export function randSuffix(len = 8): string {
  return Math.random().toString(36).slice(2, 2 + len).padEnd(len, '0')
}

export const TEST_PASSWORD = 'Passw0rd-e2e!'

/**
 * 通过 UI 注册用户（注册后自动登录）。
 * 后端对 register/login 有 IP 限流（burst 10，30/min），遇到 429 提示时等待重试。
 */
export async function registerViaUi(page: Page, username: string, password = TEST_PASSWORD): Promise<void> {
  await page.goto('/register')
  const inputs = page.locator('.el-form input')
  await inputs.nth(0).fill(username)
  await inputs.nth(1).fill(password)
  await inputs.nth(2).fill(password)
  // 顶栏也有「注册」按钮，须限定在表单内避免 strict mode violation
  const submitBtn = page.locator('.el-form').getByRole('button', { name: '注册' })
  // 后端对 register 有 IP 限流（burst 10，30/min）：以响应状态码判定 429 并退避重试，
  // 不再依赖有显示时长的 el-message（其 3s 消失与轮询窗口竞态会导致漏判）。
  for (let attempt = 0; attempt < 20; attempt++) {
    const [resp] = await Promise.all([
      page
        .waitForResponse((r) => r.url().includes('/api/v1/auth/register') && r.request().method() === 'POST', {
          timeout: 15000
        })
        .catch(() => null),
      submitBtn.click()
    ])
    if (resp && resp.status() === 429) {
      await page.waitForTimeout(2200)
      continue
    }
    if (resp && resp.status() !== 200) break
    // 成功 → 等待前端写入用户态并离开 /register
    const landed = await page
      .waitForFunction(
        (u) => {
          const el = document.querySelector('.user-name')
          return !!el && (el.textContent || '').includes(u) && !location.pathname.startsWith('/register')
        },
        username,
        { timeout: 8000 }
      )
      .then(() => true)
      .catch(() => false)
    if (landed) return
    break
  }
  await expect(page.locator('.user-name', { hasText: username })).toBeVisible({ timeout: 5000 })
  await expect(page).not.toHaveURL(/\/register$/)
}

/** 通过 API 注册（供非认证流用例快速建号），携带浏览器上下文共享 Cookie。
 *  后端 register 有 IP 限流（burst 10，30/min），并发跑全套时可能 429 → 退避重试若干次。 */
export async function registerViaApi(page: Page, username: string, password = TEST_PASSWORD): Promise<void> {
  let status = 0
  for (let i = 0; i < 6; i++) {
    const resp = await page.request.post('/api/v1/auth/register', {
      data: { username, password },
      failOnStatusCode: false
    })
    status = resp.status()
    if (status === 200) return
    if (status !== 429) break // 非 429 的失败重试无意义，直接走最终断言
    await page.waitForTimeout(2200)
  }
  expect(status, `注册 ${username} 应成功`).toBe(200)
}

/** 通过 UI 登录（限流自动重试） */
export async function loginViaUi(page: Page, username: string, password = TEST_PASSWORD): Promise<void> {
  await page.goto('/login')
  const inputs = page.locator('.el-form input')
  await inputs.nth(0).fill(username)
  await inputs.nth(1).fill(password)
  // 顶栏也有「登录」按钮，须限定在表单内避免 strict mode violation
  const submitBtn = page.locator('.el-form').getByRole('button', { name: '登录' })
  for (let attempt = 0; attempt < 20; attempt++) {
    const [resp] = await Promise.all([
      page
        .waitForResponse((r) => r.url().includes('/api/v1/auth/login') && r.request().method() === 'POST', {
          timeout: 15000
        })
        .catch(() => null),
      submitBtn.click()
    ])
    if (resp && resp.status() === 429) {
      await page.waitForTimeout(2200)
      continue
    }
    if (resp && resp.status() !== 200) break
    const landed = await page
      .waitForFunction(
        (u) => {
          const el = document.querySelector('.user-name')
          return !!el && (el.textContent || '').includes(u)
        },
        username,
        { timeout: 8000 }
      )
      .then(() => true)
      .catch(() => false)
    if (landed) return
    break
  }
  await expect(page.locator('.user-name', { hasText: username })).toBeVisible({ timeout: 5000 })
}

/** 通过 UI 顶部用户下拉菜单退出登录 */
export async function logoutViaUi(page: Page): Promise<void> {
  await page.locator('.user-name').hover()
  await page.getByRole('menuitem', { name: '退出登录' }).click()
  // 登出后回首页，顶栏出现 登录/注册 按钮
  await expect(page.getByRole('button', { name: '登录', exact: true })).toBeVisible({ timeout: 8000 })
}

/** 打开 el-select 下拉并选择指定文本选项 */
export async function pickSelectOption(page: Page, triggerText: string, optionText: string): Promise<void> {
  await page.locator('.el-select', { hasText: triggerText }).first().click()
  await page.locator('.el-select-dropdown__item', { hasText: optionText }).first().click()
}

/**
 * 校验 zip buffer 有效性：本地文件头 PK\x03\x04，并按 zip 结构解出全部条目内容。
 * （Playwright 测试进程即 Node，可直接用内置 zlib 校验下载产物）
 */
export function parseZipEntries(buf: Buffer): Map<string, Buffer> {
  expect(buf.subarray(0, 4).toString('binary')).toBe('PK\x03\x04')
  // 从 End of Central Directory 定位条目
  const eocdSig = Buffer.from([0x50, 0x4b, 0x05, 0x06])
  const eocdIdx = buf.lastIndexOf(eocdSig)
  expect(eocdIdx).toBeGreaterThan(0)
  const entries = buf.readUInt16LE(eocdIdx + 10)
  const cdOffset = buf.readUInt32LE(eocdIdx + 16)
  const out = new Map<string, Buffer>()
  let p = cdOffset
  for (let i = 0; i < entries; i++) {
    expect(buf.readUInt32LE(p)).toBe(0x02014b50)
    const method = buf.readUInt16LE(p + 10)
    const compSize = buf.readUInt32LE(p + 20)
    const nameLen = buf.readUInt16LE(p + 28)
    const extraLen = buf.readUInt16LE(p + 30)
    const commentLen = buf.readUInt16LE(p + 32)
    const localOff = buf.readUInt32LE(p + 42)
    const name = buf.subarray(p + 46, p + 46 + nameLen).toString('utf8')
    const localNameLen = buf.readUInt16LE(localOff + 26)
    const localExtraLen = buf.readUInt16LE(localOff + 28)
    const dataStart = localOff + 30 + localNameLen + localExtraLen
    const raw = buf.subarray(dataStart, dataStart + compSize)
    const data = method === 0 ? raw : inflateRawSync(raw)
    // CRC 一致性校验
    expect(
      crc32(data),
      `zip 条目 ${name} CRC 应一致`
    ).toBe(buf.readUInt32LE(p + 16))
    out.set(name, data)
    p += 46 + nameLen + extraLen + commentLen
  }
  return out
}

/** 等待后端 healthz 就绪（webServer 已等待，这里用于诊断兜底） */
export async function expectBackendAlive(request: APIRequestContext): Promise<void> {
  const resp = await request.get('/api/v1/healthz', { failOnStatusCode: false })
  expect(resp.ok(), 'Go 后端应已就绪（healthz）').toBe(true)
}

/** 通过 UI 上传发布一个技能包（沿用 skills.spec.ts 已验证的流程），返回后停在详情页 */
export async function publishSkillViaUi(
  page: Page,
  opts: { username: string; skillName: string; version?: string; description?: string; displayName?: string; zip: Buffer }
): Promise<void> {
  await page.goto('/upload')
  await expect(page.locator('.page-h2')).toHaveText('上传技能')
  await page.setInputFiles('input[type="file"]', {
    name: `${opts.skillName}.zip`,
    mimeType: 'application/zip',
    buffer: opts.zip
  })
  const nameInput = page.getByPlaceholder('小写字母数字连字符，如 my-skill')
  await expect(nameInput).toHaveValue(opts.skillName, { timeout: 10000 })
  if (opts.displayName) {
    await expect(page.getByPlaceholder('留空则使用名称')).toHaveValue(opts.displayName)
  }
  if (opts.description) {
    await expect(page.getByPlaceholder('技能简介')).toHaveValue(opts.description)
  }
  if (opts.version) {
    await expect(page.getByPlaceholder('X.Y.Z，如 1.0.0')).toHaveValue(opts.version)
  }
  await page.getByRole('button', { name: '发布' }).click()
  await expect(page).toHaveURL(new RegExp(`/skills/${opts.username}/${opts.skillName}$`), { timeout: 30000 })
  await dismissWarningBox(page)
}

/** 关闭 git 镜像告警弹窗（如存在）；避免动画/遮罩期点击卡住 */
export async function dismissWarningBox(page: Page): Promise<void> {
  const box = page.locator('.el-message-box:visible').last()
  if (await box.isVisible().catch(() => false)) {
    try {
      await box.locator('.el-message-box__btns button').last().click({ timeout: 8000 })
    } catch {
      await page.keyboard.press('Escape').catch(() => {})
    }
    await box.waitFor({ state: 'hidden', timeout: 5000 }).catch(() => {})
  }
}
