import { test, expect } from '@playwright/test'
import { mkdirSync, statSync } from 'node:fs'
import { join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { getSeed, randTag, publishViaApi, patHeaders } from './seed'
import type { SeedAccount } from './global-setup'

const outDir = fileURLToPath(new URL('visual-screenshots/', import.meta.url))

async function openWithTheme(
  browser: import('@playwright/test').Browser,
  url: string,
  theme: 'light' | 'dark',
  viewport: { width: number; height: number },
  account?: SeedAccount
) {
  const ctx = await browser.newContext({ viewport })
  if (account) {
    await ctx.addCookies([
      { name: 'skillhub_sid', value: account.sid, domain: 'localhost', path: '/', httpOnly: true, sameSite: 'Lax' }
    ])
  }
  await ctx.addInitScript((t) => {
    try { localStorage.setItem('skillhub-theme', t) } catch {}
  }, theme)
  const page = await ctx.newPage()
  await page.goto(url)
  await expect(page.locator('html')).toHaveClass(theme === 'dark' ? /dark/ : /^(?!.*dark).*$/)
  await page.waitForLoadState('networkidle')
  await page.locator('.el-message').evaluateAll((els) => els.forEach((e) => e.remove())).catch(() => {})
  return { page, ctx }
}

test('L11 视觉验收截图：桌面 1440 与移动 375 明暗主题覆盖首页/详情/榜单等关键页', async ({ browser, request }) => {
  mkdirSync(outDir, { recursive: true })
  const seed = getSeed()
  const owner = seed.users[2]
  const tag = randTag(6)
  const catResp = await (await request.get('/api/v1/categories')).json()
  const catSlug = (Array.isArray(catResp) && catResp[0]?.slug) || ''

  const showcase = [
    { key: 'cli-review', displayName: '代码审查助手', desc: '自动审查代码变更，定位潜在缺陷并给出结构化修复建议。', rating: 5, extra: { version: '1.2.0', tags: ['cli', 'review'] } },
    { key: 'doc-flow', displayName: '文档整理专家', desc: '将零散会议记录整理为规范的项目文档与行动清单。', rating: 4, extra: { version: '1.0.3', tags: ['docs', 'office'] } },
    { key: 'data-insight', displayName: '数据洞察脚本', desc: '快速分析 CSV 数据分布，输出趋势结论与可视化摘要。', rating: 5, extra: { version: '2.0.0', tags: ['data', 'python'] } }
  ]

  let mainSkill: { owner: string; name: string } | null = null
  for (const [i, item] of showcase.entries()) {
    const name = `${item.key}-${tag}`
    const s = await publishViaApi(request, owner, {
      name,
      displayName: item.displayName,
      description: item.desc,
      version: item.extra.version,
      category: catSlug,
      tags: item.extra.tags
    })
    if (!mainSkill) mainSkill = { owner: s.owner, name: s.name }
    // 多用户评分形成均分与票数；作者不给自己技能评分（用其他种子账号）
    for (let v = 0; v < i + 1 && v < 2; v++) {
      const voter = seed.users[v]
      const r = await request.put(`/api/v1/skills/${s.owner}/${s.name}/rating`, {
        headers: patHeaders(voter),
        data: { score: item.rating }
      })
      expect(r.status()).toBe(200)
    }
    await request.get(`/api/v1/skills/${s.owner}/${s.name}/download?format=zip`)
  }

  expect(mainSkill).toBeTruthy()
  const detailUrl = `/skills/${mainSkill!.owner}/${mainSkill!.name}`
  const desktop = { width: 1440, height: 960 }
  const mobile = { width: 375, height: 812 }
  const shots: string[] = []

  async function snap(page: import('@playwright/test').Page, file: string) {
    const p = join(outDir, file)
    await page.screenshot({ path: p, fullPage: true, animations: 'disabled' })
    expect(statSync(p).size, `截图 ${p} 应非空`).toBeGreaterThan(10_000)
    shots.push(p)
  }

  // 桌面 1440 明/暗：首页、详情、榜单
  for (const theme of ['light', 'dark'] as const) {
    const h = await openWithTheme(browser, '/', theme, desktop)
    await expect(h.page.locator('.skill-card').first()).toBeVisible()
    await snap(h.page, `desktop-1440-${theme}-home.png`)
    await h.ctx.close()

    const d = await openWithTheme(browser, detailUrl, theme, desktop)
    await expect(d.page.locator('.skill-h1')).toBeVisible()
    await expect(d.page.locator('.markdown-body h1')).toBeVisible()
    await snap(d.page, `desktop-1440-${theme}-detail.png`)
    await d.ctx.close()

    const r = await openWithTheme(browser, '/rankings?metric=rating&period=all', theme, desktop)
    await expect(r.page.locator('.rank-table')).toBeVisible()
    await r.page.waitForLoadState('networkidle')
    await snap(r.page, `desktop-1440-${theme}-rankings.png`)
    await r.ctx.close()
  }

  // 桌面补充：个人中心（浅色）与暗色对话框（主题覆盖证据）
  {
    const a = await openWithTheme(browser, '/account', 'light', desktop, seed.admin)
    await expect(a.page.locator('.account-page')).toBeVisible()
    await snap(a.page, 'desktop-1440-light-account.png')
    await a.ctx.close()

    const dlgCtx = await openWithTheme(browser, `/skills/${mainSkill!.owner}/${mainSkill!.name}`, 'dark', desktop, seed.users[4])
    await dlgCtx.page.locator('.user-name').hover()
    await dlgCtx.page.getByRole('menuitem', { name: '修改密码' }).click()
    await expect(dlgCtx.page.locator('.el-dialog:visible')).toBeVisible()
    await snap(dlgCtx.page, 'desktop-1440-dark-dialog.png')
    await dlgCtx.ctx.close()
  }

  // 移动 375 明/暗：首页、详情、榜单
  for (const theme of ['light', 'dark'] as const) {
    const h = await openWithTheme(browser, '/', theme, mobile)
    await expect(h.page.locator('.skill-card').first()).toBeVisible()
    await snap(h.page, `mobile-375-${theme}-home.png`)
    await h.ctx.close()

    const d = await openWithTheme(browser, detailUrl, theme, mobile)
    await expect(d.page.locator('.skill-h1')).toBeVisible()
    await snap(d.page, `mobile-375-${theme}-detail.png`)
    await d.ctx.close()

    const r = await openWithTheme(browser, '/rankings?metric=rating&period=all', theme, mobile)
    await expect(r.page.locator('.rank-table')).toBeVisible()
    await r.page.waitForLoadState('networkidle')
    await snap(r.page, `mobile-375-${theme}-rankings.png`)
    await r.ctx.close()
  }

  expect(shots).toHaveLength(14)
  console.log('L11_SCREENSHOTS\n' + shots.join('\n'))
})
