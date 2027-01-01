import { test, expect } from '@playwright/test'
import { makeSkillZip } from './fixtures/skillPackage'
import { registerViaApi, randSuffix, dismissWarningBox } from './helpers'

/**
 * 版本历史回滚标签回归：
 * 旧实现把回滚目标的内部数据库行 ID 直接渲染成「回滚自 13」；
 * 修复后应显示「回滚至 v<目标版本号>」（无法解析时兜底「回滚版本」）。
 */
test.describe('版本历史回滚标签', () => {
  test('回滚后新版本显示「回滚至 v<旧版本号>」，页面不出现裸数字 ID 文案', async ({ page }) => {
    const username = `e2e${randSuffix()}`
    const skillName = `e2e-rollback-${randSuffix()}`
    const v1 = '1.0.0'
    const v2 = '1.1.0'
    // 后端 handleRollback 无显式版本号时 bumpPatch(latest)：1.1.0 → 1.1.1
    const v3 = '1.1.1'

    await registerViaApi(page, username)

    // --- 发布两个版本（沿 skills.spec.ts 的上传流程）
    for (const v of [v1, v2]) {
      await page.goto('/upload')
      await page.setInputFiles('input[type="file"]', {
        name: `${skillName}-${v}.zip`,
        mimeType: 'application/zip',
        buffer: makeSkillZip({ name: skillName, version: v, description: '回滚标签 e2e 验证' })
      })
      const nameInput = page.getByPlaceholder('小写字母数字连字符，如 my-skill')
      await expect(nameInput).toHaveValue(skillName, { timeout: 10000 })
      await expect(page.getByPlaceholder('X.Y.Z，如 1.0.0')).toHaveValue(v)
      await page.getByRole('button', { name: '发布' }).click()
      await expect(page).toHaveURL(new RegExp(`/skills/${username}/${skillName}$`), { timeout: 20000 })
      // 若 git 镜像产生警告弹窗，关闭它（不阻塞断言）
      await dismissWarningBox(page)
      await expect(page.locator('.title-row .el-tag', { hasText: `v${v}` })).toBeVisible()
    }

    // --- 进入版本历史 tab，共 2 个版本
    await page.getByRole('tab', { name: /版本历史/ }).click()
    await expect(page.getByRole('tab', { name: /版本历史 \(2\)/ })).toBeVisible()

    // --- 旧版本 1.0.0 行点击「回滚到此版本」
    const oldRow = page.locator('.el-table__row', { hasText: 'v1.0.0' })
    await expect(oldRow).toBeVisible()
    await oldRow.getByRole('button', { name: '回滚到此版本' }).click()

    // --- 确认弹窗
    await expect(page.locator('.el-message-box')).toContainText(`确定回滚到 v${v1}？`)
    await page.getByRole('button', { name: '确定' }).click()

    // --- 断言 1：成功提示「已回滚，新版本 v1.1.1」（bumpPatch 生成）
    await expect(
      page.locator('.el-message', { hasText: `已回滚，新版本 v${v3}` })
    ).toBeVisible({ timeout: 10000 })

    // --- 断言 2：版本历史刷新后，新版本行带「回滚至 v1.0.0」标签
    await expect(page.getByRole('tab', { name: /版本历史 \(3\)/ })).toBeVisible({ timeout: 10000 })
    const newRow = page.locator('.el-table__row', { hasText: `v${v3}` })
    await expect(newRow).toBeVisible({ timeout: 10000 })
    await expect(newRow.locator('.el-tag', { hasText: `回滚至 v${v1}` })).toBeVisible()

    // --- 断言 3：不允许再出现「回滚自 + 裸数字 ID」文案
    await expect(page.getByText(/回滚自\s*\d/)).toHaveCount(0)

    // --- 附加：接口契约核对 —— versions 应返回 rollback_of_version 字符串而非裸 ID
    const resp = await page.request.get(`/api/v1/skills/${username}/${skillName}/versions`)
    expect(resp.ok()).toBe(true)
    const versions = (await resp.json()) as Array<{
      version: string
      is_rollback_of?: number | null
      rollback_of_version?: string | null
    }>
    const rb = versions.find((v) => v.version === v3)
    expect(rb, `版本 ${v3} 应存在于 versions 列表`).toBeTruthy()
    expect(rb!.rollback_of_version).toBe(v1)
    expect(typeof rb!.is_rollback_of === 'number' || rb!.is_rollback_of == null).toBe(true)
  })
})
