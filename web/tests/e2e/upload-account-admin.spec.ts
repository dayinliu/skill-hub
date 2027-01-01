import { test, expect, type Page } from '@playwright/test'
import { makeSkillZip } from './fixtures/skillPackage'
import { dismissWarningBox } from './helpers'
import { getSeed, randTag, attachSession, publishViaApi } from './seed'

function publishButton(page: Page) {
  return page.locator('.publish-row').getByRole('button', { name: '发布', exact: true })
}

test.describe('AC1 发布向导、个人中心与后台管理', () => {
  test('发布三步：frontmatter 预填、元数据修改不丢包、失败保留现场可重试、防重复提交', async ({ page }) => {
    const seed = getSeed()
    const u = seed.users[3]
    await attachSession(page, u)
    const tag = randTag()
    const skillName = `up-${tag}`
    const zip = makeSkillZip({ name: skillName, version: '2.1.0', description: '包内原始简介', displayName: '上传显示名' })

    let postCount = 0
    await page.route('**/api/v1/skills', async (route) => {
      if (route.request().method() !== 'POST') return route.continue()
      postCount += 1
      if (postCount === 1) {
        // 首次模拟慢失败：给双击窗口，验证 loading 期间防重复提交
        await new Promise((r) => setTimeout(r, 1200))
        return route.fulfill({
          status: 500,
          contentType: 'application/json',
          body: JSON.stringify({ code: 'internal', message: '模拟发布失败' })
        })
      }
      return route.continue()
    })

    await page.goto('/upload')
    await expect(page.locator('.page-h2')).toHaveText('上传技能')
    const stepTitles = await page.locator('.el-step__title').allInnerTexts()
    expect(stepTitles).toEqual(['选择技能包', '填写元数据', '预览确认'])

    await page.setInputFiles('input[type="file"]', {
      name: `${skillName}.zip`,
      mimeType: 'application/zip',
      buffer: zip
    })
    await expect(page.getByPlaceholder('小写字母数字连字符，如 my-skill')).toHaveValue(skillName)
    await expect(page.getByPlaceholder('X.Y.Z，如 1.0.0')).toHaveValue('2.1.0')
    await expect(page.getByPlaceholder('留空则使用名称')).toHaveValue('上传显示名')

    // 切回元数据区修改字段 → 预览确认同步更新且文件仍在
    const customDesc = `修改后的简介 ${tag}`
    await page.getByPlaceholder('技能简介').fill(customDesc)
    await page.getByPlaceholder('多个标签用英文逗号分隔，如 cli,tools').fill('cli,e2e')
    const preview = page.locator('.preview-grid')
    await expect(preview).toContainText(`${skillName}.zip`)
    await expect(preview).toContainText(customDesc)
    await expect(preview).toContainText('cli,e2e')
    await expect(page.locator('.publish-row')).not.toContainText('请先在第一步选择技能包')

    // 首次点击后按钮进入 loading，再次鼠标点击不产生第二个请求
    const btn = publishButton(page)
    await btn.click()
    const box = await btn.boundingBox()
    expect(box).toBeTruthy()
    await page.waitForTimeout(150)
    if (box) {
      await page.mouse.click(box.x + box.width / 2, box.y + box.height / 2)
      await page.mouse.click(box.x + box.width / 2, box.y + box.height / 2)
    }
    await expect(page.getByText('发布失败，请检查信息或网络后重试')).toBeVisible({ timeout: 15000 })
    expect(postCount).toBe(1)

    // 失败现场保留：文件与自定义简介仍在
    await expect(preview).toContainText(`${skillName}.zip`)
    await expect(preview).toContainText(customDesc)
    expect(new URL(page.url()).pathname).toBe('/upload')

    // 重试成功 → 真实后端发布并跳详情
    await btn.click()
    await expect(page).toHaveURL(new RegExp(`/skills/${u.username}/${skillName}$`), { timeout: 40000 })
    await dismissWarningBox(page)
    await expect(page.locator('.skill-h1')).toBeVisible()
    expect(postCount).toBe(2)
  })

  test('发布表单浏览器真实校验拦截非法元数据；选择私有可见性发布后前台不展示', async ({ page, request }) => {
    const seed = getSeed()
    const u = seed.users[3]
    await attachSession(page, u)
    const tag = randTag()
    const skillName = `priv-up-${tag}`

    let postCount = 0
    await page.route('**/api/v1/skills', async (route) => {
      if (route.request().method() === 'POST') postCount += 1
      return route.continue()
    })

    await page.goto('/upload')
    await page.setInputFiles('input[type="file"]', {
      name: `${skillName}.zip`,
      mimeType: 'application/zip',
      buffer: makeSkillZip({ name: skillName, version: '1.0.0', description: '初始描述' })
    })
    await expect(page.getByPlaceholder('小写字母数字连字符，如 my-skill')).toHaveValue(skillName)

    await page.getByPlaceholder('小写字母数字连字符，如 my-skill').fill('Invalid_Name')
    await page.getByPlaceholder('X.Y.Z，如 1.0.0').fill('not-semver')
    await publishButton(page).click()
    await expect(page.locator('.el-form-item__error').filter({ hasText: /只能包含小写字母|版本号需为/ }).first()).toBeVisible()
    expect(postCount).toBe(0)
    expect(new URL(page.url()).pathname).toBe('/upload')

    // 恢复合法字段并选私有
    await page.getByPlaceholder('小写字母数字连字符，如 my-skill').fill(skillName)
    await page.getByPlaceholder('X.Y.Z，如 1.0.0').fill('1.0.0')
    await page.locator('.upload-form .el-radio', { hasText: '私有' }).click()
    await expect(page.locator('.preview-grid')).toContainText('私有')
    await publishButton(page).click()
    await expect(page).toHaveURL(new RegExp(`/skills/${u.username}/${skillName}$`), { timeout: 40000 })
    await dismissWarningBox(page)
    await expect(page.locator('.title-row')).toContainText('私有')
    expect(postCount).toBe(1)

    const list = await (await request.get(`/api/v1/skills?q=${skillName}`)).json()
    expect((list.items || []).some((s: { name: string }) => s.name === skillName)).toBe(false)
  })

  test('个人中心整合发布/收藏/令牌/改密：四分区可用、改密拦截不一致、改密后旧会话失效新密码可登录', async ({ browser, page, request }) => {
    const seed = getSeed()
    // users[5] 专用于本用例改密，不与其他并行用例共享会话
    const u = seed.users[5]
    const skillName = `acc-skill-${randTag()}`
    await publishViaApi(request, u, { name: skillName, displayName: `个人中心技能${skillName}` })

    await attachSession(page, u)
    await page.goto('/account')
    await expect(page.locator('.account-page > .page-h2')).toHaveText('个人中心')
    for (const label of ['我的发布', '我的收藏', '访问令牌', '修改密码']) {
      await expect(page.locator('.account-tabs .el-tabs__item', { hasText: label })).toBeVisible()
    }

    await expect(page.locator('.my-skills')).toContainText(skillName)
    await page.locator('.account-tabs .el-tabs__item', { hasText: '我的收藏' }).click()
    await expect(page.locator('.favorites-panel').first()).toBeVisible()

    // 令牌 tab：真实生成令牌并展示一次性明文弹窗
    await page.locator('.account-tabs .el-tabs__item', { hasText: '访问令牌' }).click()
    const tokensPanel = page.locator('.tokens-page').last()
    await expect(tokensPanel.getByRole('button', { name: '生成令牌' })).toBeVisible()
    const tokenName = `ui-tok-${randTag(5)}`
    await page.getByPlaceholder('令牌名称，如 my-laptop').last().fill(tokenName)
    await tokensPanel.getByRole('button', { name: '生成令牌' }).click()
    const tokenDlg = page.locator('.el-dialog:visible', { hasText: '令牌已生成' })
    await expect(tokenDlg).toBeVisible()
    await expect(tokenDlg.locator('.token-box')).not.toBeEmpty()
    await tokenDlg.locator('.el-dialog__headerbtn').click().catch(async () => {
      await page.keyboard.press('Escape')
    })
    await expect(tokenDlg).toBeHidden()

    // 改密 tab：先验证两次新密码不一致在真实浏览器被拦截（不发请求）
    await page.locator('.account-tabs .el-tabs__item', { hasText: '修改密码' }).click()
    await page.locator('.pwd-block').getByRole('button', { name: '修改密码' }).click()
    const pwdDlg = page.locator('.el-dialog:visible', { hasText: '确认修改' })
    await expect(pwdDlg).toBeVisible()

    let pwdPosts = 0
    await page.route('**/api/v1/auth/password', async (route) => {
      pwdPosts += 1
      return route.continue()
    })

    const newPassword = `NewPass-${randTag(6)}!`
    let inputs = pwdDlg.locator('input')
    await inputs.nth(0).fill(u.password)
    await inputs.nth(1).fill(newPassword)
    await inputs.nth(2).fill('Mismatch999!')
    await pwdDlg.getByRole('button', { name: '确认修改' }).click()
    await expect(pwdDlg).toContainText('两次输入的新密码不一致')
    expect(pwdPosts).toBe(0)

    // 修正确认密码后提交成功 → 会话清理并回登录页，新密码可登录
    await pwdDlg.locator('input').nth(2).fill(newPassword)
    await pwdDlg.getByRole('button', { name: '确认修改' }).click()
    await expect(page).toHaveURL(/\/login$/, { timeout: 15000 })
    expect(pwdPosts).toBe(1)
    await expect(page.locator('.user-name')).toHaveCount(0)
    expect((await page.request.get('/api/v1/auth/me')).status()).toBe(401)

    // 新密码重新登录
    await page.locator('.el-form input').nth(0).fill(u.username)
    await page.locator('.el-form input').nth(1).fill(newPassword)
    await page.locator('.el-form').getByRole('button', { name: '登录', exact: true }).click()
    await expect(page.locator('.user-name')).toContainText(u.username, { timeout: 15000 })
    void browser
  })

  test('后台：非管理员拦截、概览数据、用户与技能分页筛选相互独立、危险操作显示目标并受控执行', async ({ browser, page }) => {
    const seed = getSeed()

    // 非管理员访问 /admin → 守卫重定向首页
    const normalCtx = await browser.newContext()
    await normalCtx.addCookies([{ name: 'skillhub_sid', value: seed.users[0].sid, domain: 'localhost', path: '/', httpOnly: true }])
    // 普通用户访问管理 API 必须 403（预置管理员存在时普通注册用户仍无管理权限）
    const apiBase = process.env.SKILLHUB_E2E_API_BASE || 'http://localhost:18080/api/v1'
    const deniedStats = await normalCtx.request.get(`${apiBase}/admin/stats`)
    expect(deniedStats.status()).toBe(403)
    const normalPage = await normalCtx.newPage()
    await normalPage.goto('/admin')
    await expect(normalPage).toHaveURL(/\/$/)
    await normalCtx.close()

    await attachSession(page, seed.admin)

    const userRequests: URL[] = []
    const skillRequests: URL[] = []
    const statusCalls: Array<{ url: string; body: unknown }> = []
    const deleteSkillIds: string[] = []

    await page.route('**/api/v1/admin/**', async (route) => {
      const req = route.request()
      const url = new URL(req.url())
      const path = url.pathname
      const method = req.method()

      if (method === 'GET' && path === '/api/v1/admin/users') {
        userRequests.push(url)
        const pageNo = Number(url.searchParams.get('page') || 1)
        const q = url.searchParams.get('q') || ''
        const items = Array.from({ length: 10 }, (_, i) => ({
          id: pageNo * 100 + i,
          username: q ? `uq-${q}-${i}` : `user-p${pageNo}-${i}`,
          role: 'user',
          disabled: false,
          created_at: '2026-01-01T00:00:00Z',
          skill_count: 1,
          download_count: i
        }))
        return route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ items, total: 25, page: pageNo, size: 10 }) })
      }

      if (method === 'GET' && path === '/api/v1/admin/skills') {
        skillRequests.push(url)
        const pageNo = Number(url.searchParams.get('page') || 1)
        const visibility = url.searchParams.get('visibility') || ''
        const q = url.searchParams.get('q') || ''
        const tag = visibility || 'all'
        const items = Array.from({ length: 10 }, (_, i) => ({
          id: pageNo * 1000 + i + (visibility === 'private' ? 50000 : 0),
          owner: 'ownerA',
          name: `sk-${tag}${q ? '-' + q : ''}-p${pageNo}-${i}`,
          display_name: '合成技能',
          description: 'mock',
          visibility: visibility || (i % 2 === 0 ? 'public' : 'private'),
          download_count: i,
          version_count: 1,
          created_at: '2026-01-01T00:00:00Z',
          updated_at: '2026-01-01T00:00:00Z',
          deleted_at: null
        }))
        return route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ items, total: 25, page: pageNo, size: 10 }) })
      }

      if (method === 'POST' && /^\/api\/v1\/admin\/users\/\d+\/status$/.test(path)) {
        statusCalls.push({ url: path, body: req.postDataJSON() })
        return route.fulfill({ status: 200, contentType: 'application/json', body: '{"ok":true}' })
      }

      if (method === 'DELETE' && /^\/api\/v1\/admin\/skills\/\d+$/.test(path)) {
        deleteSkillIds.push(path.split('/').pop() || '')
        return route.fulfill({ status: 200, contentType: 'application/json', body: '{"ok":true}' })
      }

      return route.continue()
    })

    await page.goto('/admin')
    await expect(page.locator('.admin-page > .page-head .page-h2')).toHaveText('管理后台')
    await expect(page.locator('.stat-card')).toHaveCount(4)
    const stats = await (await page.request.get('/api/v1/admin/stats')).json()
    await expect(page.locator('.stat-card').nth(0).locator('.stat-num')).toHaveText(String(stats.users))

    // ---- 用户 tab 翻第 2 页 ----
    await page.locator('.admin-tabs .el-tabs__item', { hasText: '用户' }).click()
    await expect(page.locator('.el-tab-pane:visible .el-table__row', { hasText: 'user-p1-0' }).first()).toBeVisible()
    await page.locator('.el-tab-pane:visible .el-pager li', { hasText: '2' }).first().click()
    await expect(page.locator('.el-tab-pane:visible .el-table__row', { hasText: 'user-p2-0' }).first()).toBeVisible()
    expect(userRequests.some((u) => u.searchParams.get('page') === '2')).toBe(true)

    // ---- 技能 tab 翻第 3 页再筛私有（技能筛选回第 1 页） ----
    await page.locator('.admin-tabs .el-tabs__item', { hasText: '技能' }).click()
    await expect(page.locator('.el-tab-pane:visible .el-table__row', { hasText: 'sk-all-p1-0' }).first()).toBeVisible()
    await page.locator('.el-tab-pane:visible .el-pager li', { hasText: '3' }).first().click()
    await expect(page.locator('.el-tab-pane:visible .el-table__row', { hasText: 'sk-all-p3-0' }).first()).toBeVisible()

    await page.locator('.el-tab-pane:visible .el-select').click()
    await page.locator('.el-select-dropdown__item:visible', { hasText: '私有' }).first().click()
    await expect(page.locator('.el-tab-pane:visible .el-table__row', { hasText: 'sk-private-p1-0' }).first()).toBeVisible()
    expect(skillRequests.some((u) => u.searchParams.get('visibility') === 'private' && u.searchParams.get('page') === '1')).toBe(true)

    // ---- 回到用户 tab：用户页码仍是 2（未被技能分页/筛选改动）；用户筛选回 1 不影响技能可见性筛选 ----
    await page.locator('.admin-tabs .el-tabs__item', { hasText: '用户' }).click()
    await expect(page.locator('.el-tab-pane:visible .el-pager li.is-active')).toHaveText('2')
    await expect(page.locator('.el-tab-pane:visible .el-table__row', { hasText: 'user-p2-0' }).first()).toBeVisible()

    // 取消危险确认：显示目标用户名，不发请求
    const urow = page.locator('.el-tab-pane:visible .el-table__row', { hasText: 'user-p2-3' }).first()
    await urow.getByRole('button', { name: '禁用', exact: true }).click()
    const msgBox = page.locator('.el-message-box:visible')
    await expect(msgBox).toContainText('user-p2-3')
    await msgBox.getByRole('button', { name: '取消', exact: true }).click()
    await expect(msgBox).toBeHidden()
    expect(statusCalls).toHaveLength(0)

    // 用户筛选 q → 用户页码回 1
    await page.getByPlaceholder('按用户名筛选').fill('needle')
    await page.getByPlaceholder('按用户名筛选').press('Enter')
    await expect(page.locator('.el-tab-pane:visible .el-table__row', { hasText: 'uq-needle-0' }).first()).toBeVisible()
    expect(userRequests[userRequests.length - 1].searchParams.get('page')).toBe('1')
    expect(userRequests[userRequests.length - 1].searchParams.get('q')).toBe('needle')

    // 技能 tab 保留 visibility=private 筛选；技能下架确认框包含 owner/name
    await page.locator('.admin-tabs .el-tabs__item', { hasText: '技能' }).click()
    await expect(page.locator('.el-tab-pane:visible .el-select')).toContainText('私有')
    await expect(page.locator('.el-tab-pane:visible .el-table__row', { hasText: 'sk-private-p1-0' }).first()).toBeVisible()

    const srow = page.locator('.el-tab-pane:visible .el-table__row', { hasText: 'sk-private-p1-0' }).first()
    await srow.getByRole('button', { name: '下架', exact: true }).click()
    await expect(msgBox).toContainText('ownerA/sk-private-p1-0')
    await msgBox.getByRole('button', { name: '取消', exact: true }).click()
    await expect(msgBox).toBeHidden()
    expect(deleteSkillIds).toHaveLength(0)

    // 确认执行 → 命中对应合成行 ID（sk-private-p1-0 的 id = 1000 + 0 + 50000 = 51000）
    await srow.getByRole('button', { name: '下架', exact: true }).click()
    await msgBox.getByRole('button', { name: '确定', exact: true }).click()
    await expect.poll(() => deleteSkillIds).toEqual(['51000'])

    // 回到用户 tab 确认执行一次禁用 → status 接口收到对应目标 id 与 disabled=true
    await page.locator('.admin-tabs .el-tabs__item', { hasText: '用户' }).click()
    await expect(page.locator('.el-tab-pane:visible .el-table__row', { hasText: 'uq-needle-0' }).first()).toBeVisible()
    await page.locator('.el-tab-pane:visible .el-table__row', { hasText: 'uq-needle-2' }).first().getByRole('button', { name: '禁用', exact: true }).click()
    await msgBox.getByRole('button', { name: '确定', exact: true }).click()
    await expect.poll(() => statusCalls.length).toBe(1)
    expect(statusCalls[0].url).toBe('/api/v1/admin/users/102/status')
    expect(statusCalls[0].body).toEqual({ disabled: true })
  })
})
