import { test, expect } from '@playwright/test'
import { makeSkillZip } from './fixtures/skillPackage'
import { registerViaApi, randSuffix, parseZipEntries, dismissWarningBox } from './helpers'

test.describe('技能全流程（发布 → 浏览 → 详情 → 下载）', () => {
  test('上传技能包发布后在首页可见，详情页可预览文件并可下载', async ({ page }) => {
    const username = `e2e${randSuffix()}`
    const skillName = `e2e-skill-${randSuffix()}`
    const version = '1.2.3'
    const description = 'e2e 全流程验证技能'
    const zip = makeSkillZip({ name: skillName, version, description, displayName: 'E2E 技能' })

    await registerViaApi(page, username)

    // --- 发布：进入上传页，注入内存构造的合法技能包
    await page.goto('/upload')
    await expect(page.locator('.page-h2')).toHaveText('上传技能')
    await page.setInputFiles('input[type="file"]', {
      name: `${skillName}.zip`,
      mimeType: 'application/zip',
      buffer: zip
    })

    // --- frontmatter 预填：名称/显示名/简介/版本号
    const nameInput = page.getByPlaceholder('小写字母数字连字符，如 my-skill')
    await expect(nameInput).toHaveValue(skillName, { timeout: 10000 })
    await expect(page.getByPlaceholder('留空则使用名称')).toHaveValue('E2E 技能')
    await expect(page.getByPlaceholder('技能简介')).toHaveValue(description)
    await expect(page.getByPlaceholder('X.Y.Z，如 1.0.0')).toHaveValue(version)

    // --- 提交发布 → 跳转详情页
    await page.getByRole('button', { name: '发布' }).click()
    await expect(page).toHaveURL(new RegExp(`/skills/${username}/${skillName}$`), { timeout: 20000 })

    await dismissWarningBox(page)

    // --- 详情页核心信息
    await expect(page.locator('.skill-h1')).toHaveText('E2E 技能')
    await expect(page.locator('.title-row .el-tag', { hasText: `v${version}` })).toBeVisible()
    await expect(page.locator('.meta-row')).toContainText(`${username} / ${skillName}`)
    // SKILL.md 渲染为说明页
    await expect(page.locator('.markdown-body h1')).toHaveText(skillName, { timeout: 10000 })

    // --- 文件树：包含包内两个文件，点击子目录文件可预览
    await page.getByRole('tab', { name: '文件' }).click()
    const treeNodes = page.locator('.file-label')
    await expect(treeNodes.filter({ hasText: 'SKILL.md' })).toBeVisible({ timeout: 10000 })
    await expect(treeNodes.filter({ hasText: 'guide.md' })).toBeVisible()
    await page.locator('.file-node', { hasText: 'guide.md' }).click()
    await expect(page.locator('.preview-title')).toHaveText('docs/guide.md', { timeout: 10000 })
    await expect(page.locator('.preview-panel')).toContainText('随包附带的子目录文档')

    // --- 首页浏览：卡片可见，点击卡片回到详情
    await page.goto('/')
    const card = page.locator('.skill-card', { hasText: skillName })
    await expect(card).toBeVisible({ timeout: 10000 })
    await card.click()
    await expect(page).toHaveURL(new RegExp(`/skills/${username}/${skillName}$`))

    // --- 下载 ZIP：真实点击触发的请求 + 响应内容校验（zip 结构、SKILL.md/子目录文件齐全）
    // 说明：部分受限 Windows 宿主上 Chromium 下载管理器会立即取消落盘（download.saveAs 报
    // canceled），因此拦截页面发出的真实下载请求用 route.fetch 读取服务端响应，保留对
    // Content-Disposition 文件名、HTTP 200 与 ZIP 结构/内容的全部断言（不放宽校验）。
    let captured: { status: number; headers: Record<string, string>; body: Buffer } | null = null
    const dlRegex = new RegExp(`/api/v1/skills/${username}/${skillName}/download\\?format=zip$`)
    await page.route(dlRegex, async (route) => {
      const resp = await route.fetch()
      captured = { status: resp.status(), headers: resp.headers(), body: await resp.body() }
      await route.fulfill({ response: resp })
    })
    await page.getByRole('button', { name: '下载 ZIP' }).click()
    await expect.poll(() => captured !== null, { timeout: 15000 }).toBe(true)
    await page.unroute(dlRegex)
    expect(captured!.status).toBe(200)
    const disposition = captured!.headers['content-disposition'] || ''
    expect(disposition).toContain(`filename="${username}-${skillName}-${version}.zip"`)
    const buf = captured!.body
    expect(buf.length).toBeGreaterThan(100)

    const entries = parseZipEntries(buf)
    expect([...entries.keys()].sort()).toEqual(['SKILL.md', 'docs/guide.md'])
    const skillMd = entries.get('SKILL.md')!.toString('utf8')
    expect(skillMd).toContain(`name: ${skillName}`)
    expect(entries.get('docs/guide.md')!.toString('utf8')).toContain('指南')
  })

  test('同一技能重复上传不同版本号 → 版本历史出现两个版本', async ({ page }) => {
    const username = `e2e${randSuffix()}`
    const skillName = `e2e-skill-${randSuffix()}`
    const zips = [
      { name: 'v0.1.0.zip', buffer: makeSkillZip({ name: skillName, version: '0.1.0', description: '首版' }) },
      { name: 'v0.2.0.zip', buffer: makeSkillZip({ name: skillName, version: '0.2.0', description: '次版' }) }
    ]

    await registerViaApi(page, username)

    for (const [i, z] of zips.entries()) {
      // 文件名形如 v0.1.0.zip，真正的版本号是 0.1.0（frontmatter 预填值）
      const v = z.name.replace(/\.zip$/, '').replace(/^v/, '')
      await page.goto('/upload')
      await page.setInputFiles('input[type="file"]', {
        name: `${skillName}-${z.name}`,
        mimeType: 'application/zip',
        buffer: z.buffer
      })
      const nameInput = page.getByPlaceholder('小写字母数字连字符，如 my-skill')
      await expect(nameInput).toHaveValue(skillName, { timeout: 10000 })
      await expect(page.getByPlaceholder('X.Y.Z，如 1.0.0')).toHaveValue(v)
      await page.getByRole('button', { name: '发布' }).click()
      await expect(page).toHaveURL(new RegExp(`/skills/${username}/${skillName}$`), { timeout: 20000 })
      await dismissWarningBox(page)
      // 第二次发布后 latest 应为 0.2.0
      await expect(page.locator('.title-row .el-tag', { hasText: `v${v}` })).toBeVisible()
    }

    // 版本历史 2 条
    await page.getByRole('tab', { name: /版本历史/ }).click()
    await expect(page.getByRole('tab', { name: /版本历史 \(2\)/ })).toBeVisible()
    await expect(page.locator('.el-table').filter({ hasText: '0.1.0' })).toBeVisible()
  })
})
