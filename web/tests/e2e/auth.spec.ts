import { test, expect } from '@playwright/test'
import { registerViaApi, registerViaUi, loginViaUi, logoutViaUi, randSuffix, TEST_PASSWORD } from './helpers'

test.describe('认证流（注册/登录/登出）', () => {
  test('注册 → 自动登录 → 首页可见 → 登出 → 重新登录', async ({ page }) => {
    const username = `e2e${randSuffix()}`

    // --- 注册（UI 全流程，注册成功即自动登录）
    await registerViaUi(page, username)

    // --- 首页可见：logo、搜索框、顶栏用户名
    await expect(page).toHaveURL(/\/$/)
    await expect(page.locator('.logo')).toHaveText('skill-hub')
    await expect(page.locator('.search-input input')).toBeVisible()
    await expect(page.locator('.user-name')).toContainText(username)

    // --- 登出（顶栏用户下拉菜单）
    await logoutViaUi(page)
    await expect(page.locator('.user-name')).toHaveCount(0)
    await expect(page).toHaveURL(/\/$/)

    // --- 重新登录
    await loginViaUi(page, username)
    await expect(page.locator('.user-name')).toContainText(username)
  })

  test('错误密码登录提示错误', async ({ page }) => {
    const username = `e2e${randSuffix()}`
    await registerViaApi(page, username)
    // 清掉注册会话（API 登出，浏览器上下文共享 Cookie）
    const lo = await page.request.post('/api/v1/auth/logout')
    expect(lo.ok()).toBeTruthy()

    // --- UI 用错误密码登录（顶栏也有「登录」按钮，限定在表单内）
    await page.goto('/login')
    const inputs = page.locator('.el-form input')
    await inputs.nth(0).fill(username)
    await inputs.nth(1).fill('wrong-password-999')
    const submitBtn = page.locator('.el-form').getByRole('button', { name: '登录' })

    // 拦截器弹错误提示（后端统一文案，不泄露账号存在性）；并发触发 429 限流时退避重试
    const errMsg = page.locator('.el-message--error', { hasText: '用户名或密码错误' })
    for (let i = 0; i < 8; i++) {
      await submitBtn.click()
      const ok = await errMsg.waitFor({ state: 'visible', timeout: 3000 }).then(() => true).catch(() => false)
      if (ok) break
      if (await page.locator('.el-message', { hasText: '请求过于频繁' }).isVisible().catch(() => false)) {
        await page.waitForTimeout(2300)
      }
    }
    await expect(errMsg).toBeVisible({ timeout: 8000 })

    // 未登录态保持：仍在登录页，顶栏无用户名
    await expect(page).toHaveURL(/\/login/)
    await expect(page.locator('.user-name')).toHaveCount(0)
  })

  test('未登录访问受保护页面 /tokens 跳转 /login 并携带 redirect', async ({ page }) => {
    // 全新测试上下文，无会话 Cookie
    await page.goto('/tokens')
    // vue-router 的 query 序列化不编码 '/'（encodeURI 语义），实际跳转 URL 为 ?redirect=/tokens
    await expect(page).toHaveURL(/\/login\?redirect=\/tokens/)
    await expect(page.locator('.auth-title')).toContainText('登录 skill-hub')
    // 新拦截器行为：/auth/me 401 完全静默（会话探测），跳转过程中不弹错误提示
    await expect(page.locator('.el-message--error')).toHaveCount(0)
    // 登录页未提交前顶栏无用户名
    await expect(page.locator('.user-name')).toHaveCount(0)
  })

  test('登录后访问 /tokens 可进入令牌页', async ({ page }) => {
    const username = `e2e${randSuffix()}`
    await registerViaUi(page, username)
    await page.goto('/tokens')
    await expect(page.locator('.page-h2')).toHaveText('访问令牌')
    await expect(page.getByRole('button', { name: '生成令牌' })).toBeVisible()
  })
})
