import { test, expect } from '@playwright/test'
import { makeSkillZip } from './fixtures/skillPackage'
import { registerViaApi, publishSkillViaUi, randSuffix } from './helpers'

/**
 * 搜索回归（task.md AC1 / 用户确认 v1）：
 * - 搜索条件 q/category/tags/sort/page 随 URL 恢复；
 * - 清空搜索后 URL 与列表同步清除；
 * - 空库提示发布，无匹配可重置（两种空态必须可区分）。
 * 基线缺陷（先红）：URL 的 sort 不被读取/展示；点击清除图标后 URL 残留 q；
 * 有筛选无结果时错误地显示空库文案且无重置入口。
 */
test.describe('搜索：URL 恢复 / 清空 / 无匹配重置', () => {
  /** 注册用户并发布一个可被 q 命中的技能（每条用例独立数据） */
  async function seedSkill(page: import('@playwright/test').Page) {
    const username = `e2e${randSuffix()}`
    const skillName = `e2e-find-${randSuffix()}`
    const description = `搜索回归验证 ${skillName}`
    await registerViaApi(page, username)
    await publishSkillViaUi(page, {
      username,
      skillName,
      version: '1.0.0',
      description,
      displayName: '搜索回归技能',
      zip: makeSkillZip({ name: skillName, version: '1.0.0', description, displayName: '搜索回归技能' })
    })
    return { username, skillName }
  }

  test('URL 恢复：?q=xxx&sort=downloads 直接访问与刷新后排序条件均生效', async ({ page }) => {
    const { skillName } = await seedSkill(page)

    // 带条件直达：q 命中该技能
    await page.goto(`/?q=${skillName}&sort=downloads`)
    const card = page.locator('.skill-card', { hasText: skillName })
    await expect(card).toBeVisible({ timeout: 10000 })

    // 断言（先红）：排序选择器必须反映 URL 的 sort=downloads，基线实现忽略 URL sort
    const sortSelect = page.locator('.filter-bar .el-select')
    await expect(sortSelect).toContainText('最多下载')

    // 刷新后条件原样恢复：输入框有 q，排序仍为最多下载
    await page.reload()
    await expect(page.locator('.hero-search input')).toHaveValue(skillName)
    await expect(sortSelect).toContainText('最多下载')
    await expect(card).toBeVisible({ timeout: 10000 })
  })

  test('清空搜索：点击清除图标后 URL 移除 q 且列表恢复全量', async ({ page }) => {
    const { skillName } = await seedSkill(page)

    await page.goto('/')
    const input = page.locator('.hero-search input')
    await input.fill(skillName)
    await input.press('Enter')
    await expect(page).toHaveURL(new RegExp(`q=${skillName}`))

    // 点击 el-input 的清除图标
    await input.hover()
    const clearIcon = page.locator('.hero-search .el-input__clear')
    await expect(clearIcon).toBeVisible()
    await clearIcon.click()

    // 断言（先红）：URL 上的 q 应被清除；基线实现点击清除后 URL 与筛选均不变
    await expect(page).not.toHaveURL(/q=/)
    await expect(page.locator('.skill-card', { hasText: skillName })).toBeVisible({ timeout: 10000 })
  })

  test('无匹配：已发布技能但搜索无结果 → 显示可重置的无匹配空态，而非空库文案', async ({ page }) => {
    const { skillName } = await seedSkill(page)
    // 确认库内确有技能（守卫：此时不是空库）
    await page.goto('/')
    await expect(page.locator('.skill-card', { hasText: skillName })).toBeVisible({ timeout: 10000 })

    // 搜索一个必然无匹配的词
    await page.locator('.hero-search input').fill(`zzz-无此技能-${randSuffix()}`)
    await page.locator('.hero-search input').press('Enter')

    // 断言（先红）1：带筛选无结果时不得显示「空库」文案
    await expect(page.locator('.home')).not.toContainText('还没有技能')
    // 断言（先红）2：必须提供重置入口（基线实现两者皆无）
    await expect(page.getByRole('button', { name: /重置/ })).toBeVisible()
  })
})
