import { test, expect } from '@playwright/test'
import { registerViaApi, randSuffix, TEST_PASSWORD } from './helpers'

/**
 * 注册回跳回归（task.md AC1 / 用户确认 v1）：
 * 「登录、注册和会话失效只回到有效站内页面」。
 * 基线缺陷（先红）：登录页→注册页的链接丢失 redirect 参数；注册成功固定回首页。
 * 期望链路：/tokens（未登录）→ /login?redirect=/tokens → 立即注册 →
 * /register?redirect=/tokens → 注册成功 → 回到 /tokens。
 */
test.describe('注册回跳（redirect 全程贯通）', () => {
  test('未登录 → 登录页 → 注册页均携带 redirect，注册成功回跳原目标页', async ({ page }) => {
    const username = `e2e${randSuffix()}`

    // --- 既有行为守卫（应绿）：受保护页跳登录并携带 redirect
    await page.goto('/tokens')
    await expect(page).toHaveURL(/\/login\?redirect=\/tokens/)

    // --- 断言（先红）：「立即注册」链接必须把 redirect 带到 /register
    await page.getByRole('link', { name: '立即注册' }).click()
    await expect(page).toHaveURL(/\/register\?redirect=\/tokens/)

    // --- 注册（UI 表单；限流时退避重试，与 helpers.registerViaUi 同策略）
    const inputs = page.locator('.el-form input')
    await inputs.nth(0).fill(username)
    await inputs.nth(1).fill(TEST_PASSWORD)
    await inputs.nth(2).fill(TEST_PASSWORD)
    const submitBtn = page.locator('.el-form').getByRole('button', { name: '注册' })
    // 限流按响应状态码判定并退避重试（避免仅凭短时展示的 el-message 漏判 429）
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
      await expect(page).toHaveURL(/\/tokens/, { timeout: 10000 }).catch(() => {})
      if (/\/tokens/.test(page.url())) break
      if (resp && resp.status() !== 200) break
    }

    // --- 断言（先红）：注册成功必须回跳 redirect 目标页 /tokens；基线实现固定回首页
    await expect(page).toHaveURL(/\/tokens/)
    await expect(page.getByRole('button', { name: '生成令牌' })).toBeVisible({ timeout: 8000 })
    await expect(page.locator('.user-name')).toContainText(username)
  })

  test('守卫（应绿）：登录成功后回跳 redirect 目标页', async ({ page }) => {
    const username = `e2e${randSuffix()}`
    await registerViaApi(page, username)
    // 清掉注册会话（API 登出，浏览器上下文共享 Cookie）
    const lo = await page.request.post('/api/v1/auth/logout')
    expect(lo.ok()).toBeTruthy()

    // 受保护页 → 登录页（带 redirect）→ 表单登录
    await page.goto('/tokens')
    await expect(page).toHaveURL(/\/login\?redirect=\/tokens/)
    const inputs = page.locator('.el-form input')
    await inputs.nth(0).fill(username)
    await inputs.nth(1).fill(TEST_PASSWORD)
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
      await expect(page).toHaveURL(/\/tokens/, { timeout: 10000 }).catch(() => {})
      if (/\/tokens/.test(page.url())) break
      break
    }

    await expect(page).toHaveURL(/\/tokens/, { timeout: 15000 })
    await expect(page.getByRole('button', { name: '生成令牌' })).toBeVisible({ timeout: 8000 })
  })
})
