import { test, expect } from '@playwright/test'
import { getSeed, randTag, newSessionContext, publishViaApi } from './seed'

function luminance(rgb: string): number {
  const m = rgb.match(/rgba?\((\d+),\s*(\d+),\s*(\d+)/)
  if (!m) throw new Error(`无法解析 rgb 颜色: ${rgb}`)
  const [, r, g, b] = m.map(Number)
  return r * 0.299 + g * 0.587 + b * 0.114
}

function isDarkBg(rgb: string): boolean {
  return luminance(rgb) < 60
}

async function expectNoHorizontalOverflow(page: import('@playwright/test').Page) {
  const metrics = await page.evaluate(() => ({
    docScrollWidth: document.documentElement.scrollWidth,
    bodyScrollWidth: document.body.scrollWidth,
    innerWidth: window.innerWidth
  }))
  expect(metrics.docScrollWidth).toBeLessThanOrEqual(375)
  expect(metrics.bodyScrollWidth).toBeLessThanOrEqual(375)
}

async function loginViaForm(page: import('@playwright/test').Page, username: string, password: string) {
  await page.locator('.el-form input').nth(0).fill(username)
  await page.locator('.el-form input').nth(1).fill(password)
  const btn = page.locator('.el-form').getByRole('button', { name: '登录' })
  for (let attempt = 0; attempt < 20; attempt++) {
    if (new URL(page.url()).pathname !== '/login') return
    const [resp] = await Promise.all([
      page
        .waitForResponse((r) => r.url().includes('/api/v1/auth/login') && r.request().method() === 'POST', {
          timeout: 15000
        })
        .catch(() => null),
      btn.click()
    ])
    if (resp && resp.status() === 429) {
      await page.waitForTimeout(2200)
      continue
    }
    break
  }
  await expect(page).not.toHaveURL(/\/login/)
}

test.describe('AC1 主题、响应式、无障碍与详情体验', () => {
  test('主题默认跟随系统深浅，手动切换持久化到 localStorage 与 html.dark，支持键盘操作', async ({ page }) => {
    await page.emulateMedia({ colorScheme: 'dark' })
    await page.goto('/')
    await expect(page.locator('html')).toHaveClass(/dark/)
    expect(await page.locator('body').evaluate((el) => getComputedStyle(el).backgroundColor)).toBe('rgb(16, 24, 22)')

    const themeBtn = page.locator('.theme-btn')
    await expect(themeBtn).toHaveAttribute('aria-label', /跟随系统/)

    await themeBtn.focus()
    await page.keyboard.press('Enter')
    await expect(page.locator('html')).not.toHaveClass(/dark/)
    expect(await page.evaluate(() => localStorage.getItem('skillhub-theme'))).toBe('light')
    await expect(themeBtn).toHaveAttribute('aria-label', /浅色/)
    expect(await page.locator('body').evaluate((el) => getComputedStyle(el).backgroundColor)).toBe('rgb(246, 248, 247)')

    await page.reload()
    await expect(page.locator('html')).not.toHaveClass(/dark/)
    await expect(themeBtn).toHaveAttribute('aria-label', /浅色/)

    await themeBtn.focus()
    await page.keyboard.press('Space')
    await expect(page.locator('html')).toHaveClass(/dark/)
    expect(await page.evaluate(() => localStorage.getItem('skillhub-theme'))).toBe('dark')
    await page.reload()
    await expect(page.locator('html')).toHaveClass(/dark/)

    await page.locator('.theme-btn').click()
    expect(await page.evaluate(() => localStorage.getItem('skillhub-theme'))).toBe('auto')
    // auto 模式运行时系统偏好实时切换：无需 reload 即切换 html.dark
    await page.emulateMedia({ colorScheme: 'light' })
    await expect(page.locator('html')).not.toHaveClass(/dark/)
    await page.emulateMedia({ colorScheme: 'dark' })
    await expect(page.locator('html')).toHaveClass(/dark/)
    await page.emulateMedia({ colorScheme: 'light' })
    await page.reload()
    await expect(page.locator('html')).not.toHaveClass(/dark/)
  })

  test('响应式布局：宽屏三列、768px 折叠导航可用、375px 单列且无横向溢出', async ({ page }) => {
    const seed = getSeed()
    for (let i = 0; i < 4; i++) {
      await publishViaApi(page.request, seed.users[2], { name: `grid-${i}-${randTag()}` })
    }

    await page.setViewportSize({ width: 1280, height: 900 })
    await page.goto('/')
    await expect(page.locator('.skill-card').nth(3)).toBeVisible()
    await expect(page.locator('.nav-links')).toBeVisible()
    await expect(page.locator('.nav-burger')).toBeHidden()
    await expect(page.getByRole('textbox', { name: '搜索技能' })).toHaveCount(1)

    const wideBoxes = await page.locator('.skill-card').evaluateAll((els) =>
      els.slice(0, 4).map((e) => {
        const r = e.getBoundingClientRect()
        return { x: r.x, y: r.y, w: r.width }
      })
    )
    expect(Math.abs(wideBoxes[0].y - wideBoxes[1].y)).toBeLessThan(4)
    expect(Math.abs(wideBoxes[1].y - wideBoxes[2].y)).toBeLessThan(4)
    expect(wideBoxes[3].y).toBeGreaterThan(wideBoxes[0].y + 20)
    expect(Math.abs(wideBoxes[1].x - wideBoxes[0].x - wideBoxes[0].w)).toBeLessThan(40)

    await page.setViewportSize({ width: 768, height: 900 })
    await expect(page.locator('.nav-links')).toBeHidden()
    await expect(page.locator('.nav-burger')).toBeVisible()
    await page.locator('.nav-burger button[aria-label="打开菜单"]').click()
    const menu = page.locator('.el-dropdown-menu:visible')
    await expect(menu).toContainText('探索')
    await expect(menu).toContainText('排行榜')
    await menu.getByText('排行榜', { exact: true }).click()
    await expect(page).toHaveURL(/\/rankings/)

    await page.setViewportSize({ width: 375, height: 812 })
    await page.goto('/')
    await expect(page.locator('.skill-card').first()).toBeVisible()
    await expect(page.locator('.nav-burger')).toBeVisible()
    const mobileBoxes = await page.locator('.skill-card').evaluateAll((els) =>
      els.slice(0, 2).map((e) => {
        const r = e.getBoundingClientRect()
        return { x: r.x, y: r.y, w: r.width }
      })
    )
    expect(Math.abs(mobileBoxes[0].x - mobileBoxes[1].x)).toBeLessThan(3)
    expect(mobileBoxes[1].y).toBeGreaterThan(mobileBoxes[0].y + 20)
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(375)

    const cardHref = await page.locator('.skill-card').first().locator('.skill-meta').innerText()
    const [o, n] = cardHref.trim().split(/\s*\/\s*/)
    await page.goto(`/skills/${o}/${n}`)
    await expect(page.locator('.skill-h1')).toBeVisible()
    await expect(page.locator('.cmd-hero')).toBeVisible()
    await expectNoHorizontalOverflow(page)

    // 详情命令区 375px 单列纵向堆叠（主安装命令在上，Git 命令在下）
    const cmdGrid = await page.locator('.cmd-hero').evaluate((el) => getComputedStyle(el).gridTemplateColumns)
    expect(cmdGrid.trim().split(/\s+/)).toHaveLength(1)
    const mainBox = await page.locator('.cmd-hero-main').boundingBox()
    const sideBox = await page.locator('.cmd-hero-side').boundingBox()
    expect(mainBox && sideBox && sideBox.y > mainBox.y).toBeTruthy()

    // 折叠导航按钮在 375px 可点击展开菜单（顶栏收紧后无横向溢出）
    await page.locator('.nav-burger button[aria-label="打开菜单"]').click()
    await expect(page.locator('.el-dropdown-menu:visible')).toContainText('探索')
    await page.keyboard.press('Escape')
    await expectNoHorizontalOverflow(page)
  })

  test('非首页榜单 375px 严格无横向溢出，平均分/下载数与票数核心列可见不裁切', async ({ page, request }) => {
    const seed = getSeed()
    const author = seed.users[0]
    const voter = seed.users[1]
    const s = await publishViaApi(request, author, { name: `mob-rank-${randTag()}` })
    await request.get(`/api/v1/skills/${s.owner}/${s.name}/download?format=zip`)
    const rateResp = await request.put(`/api/v1/skills/${s.owner}/${s.name}/rating`, {
      headers: { Authorization: `Bearer ${voter.pat}` },
      data: { score: 5 }
    })
    expect(rateResp.status()).toBe(200)

    await page.setViewportSize({ width: 375, height: 812 })
    for (const metric of ['rating', 'downloads'] as const) {
      await page.goto(`/rankings?metric=${metric}&period=all`)
      await expect(page.locator('.rank-table')).toBeVisible()
      await expect(page.locator('.rank-table .rank-value').first()).toBeVisible()
      await expectNoHorizontalOverflow(page)

      // 次要列在移动端隐藏
      await expect(page.locator('.el-table__header th', { hasText: '分类' })).toHaveCount(0)
      await expect(page.locator('.el-table__header th', { hasText: '窗口内最新活动' })).toHaveCount(0)

      const metricLabel = metric === 'rating' ? '平均分' : '下载次数'
      const tableBox = await page.locator('.rank-table').boundingBox()
      expect(tableBox).toBeTruthy()
      for (const label of ['排名', '技能', metricLabel, '票数']) {
        const th = page.locator('.el-table__header th', { hasText: label }).first()
        await expect(th).toBeVisible()
        const box = await th.boundingBox()
        expect(box, `${metric} 表头「${label}」应可测量`).toBeTruthy()
        expect(box!.x, `${metric} 表头「${label}」左缘不应越界`).toBeGreaterThanOrEqual(0)
        expect(box!.x + box!.width, `${metric} 表头「${label}」右缘不应超出 375 或表格`).toBeLessThanOrEqual(375)
        expect(box!.x + box!.width).toBeLessThanOrEqual(tableBox!.x + tableBox!.width + 1)
      }
      await expect(page.locator('.el-table__header th', { hasText: metricLabel }).first()).toBeVisible()
      const valueBox = await page.locator('.rank-table .rank-value').first().boundingBox()
      expect(valueBox && valueBox.x + valueBox.width <= 375).toBe(true)

      const innerOverflow = await page.locator('.rank-table .el-table__inner-wrapper').evaluate(
        (el) => el.scrollWidth - el.clientWidth
      )
      expect(innerOverflow).toBeLessThanOrEqual(1)
    }
  })

  test('暗色实心主按钮、激活单选与背景激活分页计算文字颜色为深色（亮度<60，非白色）', async ({ browser, request }) => {
    const seed = getSeed()
    const listResp = await (await request.get('/api/v1/skills?page=1&size=12')).json()
    const total = Number(listResp.total || 0)
    const need = Math.max(0, Math.min(13, 13 - total))
    const tag = randTag(6)
    let mainSkill = { owner: seed.users[0].username, name: '' }
    for (let i = 0; i < need; i++) {
      const s = await publishViaApi(request, seed.users[0], { name: `dark-pg-${tag}-${i}` })
      mainSkill = { owner: s.owner, name: s.name }
    }
    if (!mainSkill.name) {
      const s = await publishViaApi(request, seed.users[0], { name: `dark-pg-one-${tag}` })
      mainSkill = { owner: s.owner, name: s.name }
    }

    const ctx = await newSessionContext(browser)
    await ctx.addInitScript(() => {
      try { localStorage.setItem('skillhub-theme', 'dark') } catch {}
    })
    const dp = await ctx.newPage()
    await dp.setViewportSize({ width: 1440, height: 960 })

    // 1) 激活分页（背景分页激活项）
    await dp.goto('/')
    await expect(dp.locator('html')).toHaveClass(/dark/)
    const activePage = dp.locator('.el-pagination.is-background .el-pager li.is-active').first()
    await expect(activePage).toBeVisible()
    const pageColor = await activePage.evaluate((el) => getComputedStyle(el).color)
    expect.soft(luminance(pageColor), `激活分页文字色应深色，实际 ${pageColor}`).toBeLessThan(60)
    expect.soft(pageColor, '激活分页文字色不应为纯白').not.toBe('rgb(255, 255, 255)')

    // 2) 激活单选按钮（两组：metric / period 的激活项全部核验）
    await dp.goto('/rankings?metric=rating&period=all')
    await expect(dp.locator('html')).toHaveClass(/dark/)
    const activeRadios = dp.locator('.el-radio-button.is-active .el-radio-button__inner')
    await expect(activeRadios.first()).toBeVisible()
    expect.soft(await activeRadios.count()).toBeGreaterThanOrEqual(2)
    const radioColors = await activeRadios.evaluateAll((els) => els.map((e) => getComputedStyle(e).color))
    for (const c of radioColors) {
      expect.soft(luminance(c), `激活单选文字色应深色，实际 ${c}`).toBeLessThan(60)
      expect.soft(c, '激活单选文字色不应为纯白').not.toBe('rgb(255, 255, 255)')
    }

    // 3) 暗色实心主按钮（详情页「下载 ZIP」基础态与 hover 态）
    await dp.goto(`/skills/${mainSkill.owner}/${mainSkill.name}`)
    await expect(dp.locator('html')).toHaveClass(/dark/)
    const primaryBtn = dp.locator('.head-actions .el-button--primary').first()
    await expect(primaryBtn).toBeVisible()
    const btnColor = await primaryBtn.evaluate((el) => getComputedStyle(el).color)
    expect.soft(luminance(btnColor), `暗色主按钮文字色应深色，实际 ${btnColor}`).toBeLessThan(60)
    expect.soft(btnColor, '暗色主按钮文字色不应为纯白').not.toBe('rgb(255, 255, 255)')
    await primaryBtn.hover()
    const hoverColor = await primaryBtn.evaluate((el) => getComputedStyle(el).color)
    expect.soft(luminance(hoverColor), `暗色主按钮 hover 文字色应深色，实际 ${hoverColor}`).toBeLessThan(60)
    expect.soft(hoverColor, '暗色主按钮 hover 文字色不应为纯白').not.toBe('rgb(255, 255, 255)')

    await ctx.close()
  })

  test('键盘可操作：分类 chip 按钮聚焦 Enter 筛选、卡片标题链接 Enter 进详情、logo Enter 回首页', async ({ page, request }) => {
    const seed = getSeed()
    await publishViaApi(request, seed.users[0], { name: `kbd-${randTag()}` })
    await page.goto('/')
    await expect(page.locator('.skill-card').first()).toBeVisible()

    const chips = page.locator('.chips .chip')
    expect(await chips.count()).toBeGreaterThanOrEqual(2)
    expect(await chips.nth(0).evaluate((el) => el.tagName)).toBe('BUTTON')
    const targetChip = chips.nth(1)
    await targetChip.focus()
    expect(await targetChip.evaluate((el) => document.activeElement === el)).toBe(true)
    await page.keyboard.press('Enter')
    await expect(targetChip).toHaveAttribute('aria-pressed', 'true')
    expect(page.url()).toContain('category=')

    // 清空筛选回到无筛选态，确保卡片标题链接稳定定位
    await page.goto('/')
    const titleLink = page.locator('.skill-card .skill-title').first()
    await expect(titleLink).toBeVisible()
    expect(await titleLink.evaluate((el) => el.tagName)).toBe('A')
    await titleLink.focus()
    await page.keyboard.press('Enter')
    await expect(page).toHaveURL(/\/skills\/[^/]+\/[^/]+$/)
    await expect(page.locator('.skill-h1')).toBeVisible()

    const logo = page.locator('.logo')
    await logo.focus()
    await page.keyboard.press('Enter')
    await expect(page).toHaveURL(/\/$/)
  })

  test('暗色主题覆盖代码/表格/对话框，焦点可见，复制失败可手选，Git 使用当前 origin', async ({ browser, page, request }) => {
    const seed = getSeed()
    const owner = seed.users[0]
    const tag = randTag()
    const skill = await publishViaApi(request, owner, {
      name: `dark-${tag}`,
      displayName: `暗色验证技能${tag}`
    })

    const ctx = await newSessionContext(browser, owner)
    await ctx.addInitScript(() => {
      try { localStorage.setItem('skillhub-theme', 'dark') } catch {}
    })
    const dpage = await ctx.newPage()
    await dpage.goto(`/skills/${skill.owner}/${skill.name}`)
    await expect(dpage.locator('html')).toHaveClass(/dark/)
    await expect(dpage.locator('.skill-h1')).toBeVisible()

    // Markdown 代码块暗色背景
    await expect(dpage.locator('.markdown-body pre').first()).toBeVisible()
    const preBg = await dpage.locator('.markdown-body pre').first().evaluate((el) => getComputedStyle(el).backgroundColor)
    expect(preBg).toBe('rgb(17, 28, 25)')

    // 表格暗色背景（版本历史 tab）
    await dpage.getByRole('tab', { name: /版本历史/ }).click()
    const tableBg = await dpage.locator('.el-table').first().evaluate((el) => getComputedStyle(el).backgroundColor)
    expect(isDarkBg(tableBg), `表格背景应为深色，实际 ${tableBg}`).toBe(true)

    // 对话框暗色背景（个人中心/顶栏入口的修改密码对话框）
    await dpage.locator('.user-name').hover()
    await dpage.getByRole('menuitem', { name: '修改密码' }).click()
    const dlg = dpage.locator('.el-dialog:visible')
    await expect(dlg).toBeVisible()
    const dlgBg = await dlg.evaluate((el) => getComputedStyle(el).backgroundColor)
    expect(isDarkBg(dlgBg), `对话框背景应为深色，实际 ${dlgBg}`).toBe(true)
    await dlg.getByRole('button', { name: '取消', exact: true }).click()
    await expect(dlg).toBeHidden()

    // 键盘 Tab 到首个可交互元素时焦点可见（全局 2px outline）
    await dpage.keyboard.press('Tab')
    for (let i = 0; i < 8; i++) {
      const ok = await dpage.evaluate(() => {
        const el = document.activeElement
        return el && (el.tagName === 'BUTTON' || el.tagName === 'A')
      })
      if (ok) break
      await dpage.keyboard.press('Tab')
    }
    const outline = await dpage.evaluate(() => {
      const cs = getComputedStyle(document.activeElement as Element)
      return { width: cs.outlineWidth, style: cs.outlineStyle }
    })
    expect(outline.style).not.toBe('none')
    expect(parseFloat(outline.width)).toBeGreaterThanOrEqual(2)

    // Git 使用当前 window.location.origin；CLI 命令与 ZIP/TGZ 齐全
    const origin = await dpage.evaluate(() => window.location.origin)
    expect(origin).toBe(new URL(dpage.url()).origin)
    const boxes = dpage.locator('.cmd-hero .command-box')
    await expect(boxes.nth(0).locator('.command-text')).toHaveText(`skillhub install ${owner.username}/${skill.name}`)
    await expect(boxes.nth(1).locator('.command-text')).toHaveText(`git clone ${origin}/git/${owner.username}/${skill.name}.git`)
    await expect(dpage.locator('.footer-cmd .command-text')).toHaveText(`git clone ${origin}/git/hub.git`)

    // 复制失败（clipboard 拒绝 + execCommand 失败）→ 提示手选且命令文本可被选中
    await dpage.evaluate(() => {
      Object.defineProperty(navigator, 'clipboard', {
        value: { writeText: () => Promise.reject(new Error('denied')) },
        configurable: true
      })
      document.execCommand = () => false
    })
    await boxes.nth(0).locator('.copy-btn').click()
    await expect(dpage.locator('.el-message--error')).toContainText('手动选择')
    const selected = await boxes.nth(0).locator('.command-text').evaluate((el) => {
      const range = document.createRange()
      range.selectNodeContents(el)
      const sel = window.getSelection()!
      sel.removeAllRanges()
      sel.addRange(range)
      return sel.toString()
    })
    expect(selected).toBe(`skillhub install ${owner.username}/${skill.name}`)
    await ctx.close()
  })

  test('登录/注册仅回跳有效站内地址；会话失效 401 跳登录且不重放写操作', async ({ browser, page, baseURL }) => {
    const seed = getSeed()
    const u = seed.users[4]

    // 外部绝对 URL、协议相对 URL、反斜杠路径与认证循环页均回落首页
    for (const bad of [
      'https://evil.example.com/phish',
      '//evil.example.com/phish',
      '/\\evil.example.com/phish',
      '/login',
      '/register'
    ]) {
      const ctx = await newSessionContext(browser)
      const lpage = await ctx.newPage()
      await lpage.goto(`/login?redirect=${encodeURIComponent(bad)}`)
      await loginViaForm(lpage, u.username, u.password)
      const url = new URL(lpage.url())
      // 前端端口由 SKILLHUB_E2E_WEB_PORT 决定（隔离端口模式不再固定 15173）
      expect(url.host).toBe(new URL(baseURL || page.url()).host)
      expect(url.pathname).toBe('/')
      await ctx.close()
    }

    // 有效站内 redirect=/account 登录后正常到达
    const okCtx = await newSessionContext(browser)
    const okPage = await okCtx.newPage()
    await okPage.goto('/login?redirect=/account')
    await loginViaForm(okPage, u.username, u.password)
    await expect(okPage).toHaveURL(/\/account$/)
    await okCtx.close()

    // 会话失效（PUT favorite 返回 401）→ 跳登录携带 redirect，原写请求只发 1 次不重放
    // 用真实公开技能保证 fav-big 存在，只拦截 favorite PUT
    const seedOwner = seed.users[0]
    const skill = await publishViaApi(page.request, seedOwner, { name: `nofavreplay-${randTag()}` })
    const s2Ctx = await newSessionContext(browser, u)
    let replayPutCount = 0
    await s2Ctx.route('**/api/v1/skills/**/favorite', async (route) => {
      if (route.request().method() !== 'PUT') return route.continue()
      replayPutCount += 1
      await route.fulfill({
        status: 401,
        contentType: 'application/json',
        body: JSON.stringify({ code: 'unauthorized', message: '登录状态已失效' })
      })
    })
    const s2Page = await s2Ctx.newPage()
    await s2Page.goto(`/skills/${skill.owner}/${skill.name}`)
    await expect(s2Page.locator('.fav-big')).toBeVisible()
    await s2Page.locator('.fav-big').click()
    await expect(s2Page).toHaveURL(new RegExp(`/login\\?redirect=/skills/${skill.owner}/${skill.name}`))
    await s2Page.waitForTimeout(800)
    expect(replayPutCount).toBe(1)
    // 401 已同步清空 auth.user：顶栏不再残留用户名，访问受保护路由被守卫拦回登录页
    await expect(s2Page.locator('.user-name')).toHaveCount(0)
    // SPA 内点击受保护导航（不整页 reload 触发 /auth/me 重新探测），验证内存 auth.user 已清、守卫拦回登录页
    await s2Page.locator('a.nav-link[href="/favorites"]').click()
    await expect(s2Page).toHaveURL(/\/login\?redirect=\/favorites/)
    await expect(s2Page.locator('.user-name')).toHaveCount(0)
    expect(replayPutCount).toBe(1)
    await s2Ctx.close()
  })
})
