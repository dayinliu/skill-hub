import { test, expect } from '@playwright/test'
import { getSeed, randTag, newSessionContext, publishViaApi, patHeaders } from './seed'

test.describe('AC2 收藏、评分、榜单与推荐（真实 Go 后端）', () => {
  test('收藏/取消收藏：公共字段零票兼容、收藏持久化、收藏页移除、卡片爱心独立于详情', async ({ browser, page }) => {
    const seed = getSeed()
    const owner = seed.users[0]
    const fan = seed.users[1]
    const tag = randTag()
    const skillName = `fav-${tag}`
    await publishViaApi(page.request, owner, { name: skillName, displayName: `收藏目标${tag}` })

    const detailResp = await page.request.get(`/api/v1/skills/${owner.username}/${skillName}`)
    expect(detailResp.ok()).toBeTruthy()
    const detailJson = await detailResp.json()
    expect(detailJson.favorite_count).toBe(0)
    expect(detailJson.rating_count).toBe(0)
    expect(detailJson.rating_avg).toBeNull()

    // 未登录点击详情收藏 → 跳登录携带 redirect，不产生收藏
    await page.goto(`/skills/${owner.username}/${skillName}`)
    await expect(page.locator('.fav-big')).toBeVisible()
    await page.locator('.fav-big').click()
    await expect(page).toHaveURL(new RegExp(`/login\\?redirect=/skills/${owner.username}/${skillName}`))
    expect((await (await page.request.get(`/api/v1/skills/${owner.username}/${skillName}`)).json()).favorite_count).toBe(0)

    // 登录用户详情收藏 → 刷新保持 → 我的收藏页可见
    const fanCtx = await newSessionContext(browser, fan)
    const fanPage = await fanCtx.newPage()
    await fanPage.goto(`/skills/${owner.username}/${skillName}`)
    await fanPage.locator('.fav-big').click()
    await expect(fanPage.locator('.fav-big')).toHaveAttribute('aria-pressed', 'true')
    await expect(fanPage.locator('.meta-row')).toContainText('♥ 1 人收藏')
    await fanPage.reload()
    await expect(fanPage.locator('.fav-big')).toHaveAttribute('aria-pressed', 'true')
    const inter = await (await fanPage.request.get(`/api/v1/skills/${owner.username}/${skillName}/interaction`)).json()
    expect(inter.favorited).toBe(true)
    expect(inter.rating).toBeNull()

    await fanPage.goto('/favorites')
    const favCard = fanPage.locator('.favorites-panel .skill-card', { hasText: skillName })
    await expect(favCard).toBeVisible()
    await favCard.locator('.fav-btn').click()
    await expect(favCard).toHaveCount(0)
    await expect(fanPage.locator('.favorites-panel')).toContainText('还没有收藏的技能')

    // 广场卡片收藏按钮独立于详情跳转：点击爱心不离开列表，点击卡片才进详情
    await fanPage.goto(`/?q=${skillName}`)
    const homeCard = fanPage.locator('.skill-card', { hasText: skillName })
    await expect(homeCard).toBeVisible()
    await homeCard.locator('.fav-btn').click()
    await expect(homeCard.locator('.fav-btn')).toHaveAttribute('aria-label', '取消收藏')
    expect(new URL(fanPage.url()).pathname).toBe('/')
    expect(new URL(fanPage.url()).searchParams.get('q')).toBe(skillName)
    await expect(async () => {
      const s = await (await fanPage.request.get(`/api/v1/skills/${owner.username}/${skillName}`)).json()
      expect(s.favorite_count).toBe(1)
    }).toPass()

    await homeCard.click()
    await expect(fanPage).toHaveURL(new RegExp(`/skills/${owner.username}/${skillName}$`))
    await fanCtx.close()
  })

  test('评分：星级读屏标签、UI 投票与键盘改票、多人票数均分、自评禁止与整数范围、PAT 兼容', async ({ browser, page, request }) => {
    const seed = getSeed()
    const owner = seed.users[0]
    const voter1 = seed.users[1]
    const voter2 = seed.users[2]
    const tag = randTag()
    const skillName = `rate-${tag}`
    await publishViaApi(page.request, owner, { name: skillName })
    const skillPath = `/api/v1/skills/${owner.username}/${skillName}`

    // 匿名写互动被拒 401；PAT 可收藏
    const anonFav = await request.put(`${skillPath}/favorite`)
    expect(anonFav.status()).toBe(401)
    const patFav = await request.put(`${skillPath}/favorite`, { headers: patHeaders(voter2) })
    expect(patFav.status()).toBe(200)
    expect((await patFav.json()).favorited).toBe(true)
    await request.delete(`${skillPath}/favorite`, { headers: patHeaders(voter2) })

    const v1Ctx = await newSessionContext(browser, voter1)
    const v1Page = await v1Ctx.newPage()
    await v1Page.goto(`/skills/${owner.username}/${skillName}`)
    const rate = v1Page.locator('.el-rate')
    await expect(rate).toBeVisible()
    await expect(rate).toHaveAttribute('role', 'slider')
    const ariaLabel = await rate.getAttribute('aria-label')
    expect(ariaLabel && ariaLabel.trim().length).toBeTruthy()

    // 鼠标评 4 星 → 键盘右箭头改票为 5 星，人数保持 1
    await v1Page.locator('.el-rate__item').nth(3).click()
    await expect(v1Page.locator('.meta-row')).toContainText('★ 4.0（1 人评分）')
    await rate.focus()
    await v1Page.keyboard.press('ArrowRight')
    await expect(v1Page.locator('.meta-row')).toContainText('★ 5.0（1 人评分）')
    await expect(rate).toHaveAttribute('aria-valuenow', '5')
    const st = await (await v1Page.request.get(`${skillPath}/interaction`)).json()
    expect(st.rating).toBe(5)

    // 第二人投 3 星 → 票数 2、均分 (5+3)/2=4.0
    const r2 = await request.put(`${skillPath}/rating`, { headers: patHeaders(voter2), data: { score: 3 } })
    expect(r2.status()).toBe(200)
    const r2Body = await r2.json()
    expect(r2Body.rating_count).toBe(2)
    expect(r2Body.rating_avg).toBe(4)
    await v1Page.reload()
    await expect(v1Page.locator('.meta-row')).toContainText('★ 4.0（2 人评分）')

    // 非整数与越界分数 400
    for (const score of [0, 2.5, 6]) {
      const bad = await request.put(`${skillPath}/rating`, { headers: patHeaders(voter2), data: { score } })
      expect(bad.status()).toBe(400)
    }

    // 作者本人页面无星级、显示禁自评提示；API 自评 403
    const ownerCtx = await newSessionContext(browser, owner)
    const ownerPage = await ownerCtx.newPage()
    await ownerPage.goto(`/skills/${owner.username}/${skillName}`)
    await expect(ownerPage.locator('.rate-row')).toContainText('作者不能为自己的技能评分')
    await expect(ownerPage.locator('.el-rate')).toHaveCount(0)
    const selfPut = await ownerPage.request.put(`${skillPath}/rating`, { data: { score: 4 } })
    expect(selfPut.status()).toBe(403)

    await v1Ctx.close()
    await ownerCtx.close()
  })

  test('排行榜：metric/period 切换、UTC 左闭右开时间范围、票数列与排序', async ({ browser, page, request }) => {
    const seed = getSeed()
    const owner = seed.users[0]
    const v1 = seed.users[1]
    const v2 = seed.users[2]
    const tag = randTag()
    const nameA = `rk-a-${tag}`
    const nameB = `rk-b-${tag}`
    const skillA = await publishViaApi(page.request, owner, { name: nameA, displayName: `榜首甲${tag}` })
    const skillB = await publishViaApi(page.request, owner, { name: nameB, displayName: `榜次乙${tag}` })
    void skillB

    for (const voter of [v1, v2]) {
      const r = await request.put(`/api/v1/skills/${owner.username}/${nameA}/rating`, {
        headers: patHeaders(voter),
        data: { score: 5 }
      })
      expect(r.status()).toBe(200)
    }
    const rb = await request.put(`/api/v1/skills/${owner.username}/${nameB}/rating`, {
      headers: patHeaders(v1),
      data: { score: 3 }
    })
    expect(rb.status()).toBe(200)

    // 产生一次下载事件供下载榜查询
    const dl = await request.get(`/api/v1/skills/${owner.username}/${nameA}/download?format=zip`)
    expect(dl.ok()).toBeTruthy()

    await page.goto('/rankings')
    await expect(page.locator('.page-h2')).toHaveText('排行榜')

    await page.locator('.el-radio-button', { hasText: '评分榜' }).click()
    await expect(page).toHaveURL(/metric=rating/)
    await expect(page.locator('.range-note')).toContainText('左闭右开')
    await expect(page.locator('.range-note')).toContainText('UTC')

    const rowA = page.locator('.rank-table .el-table__row', { hasText: nameA })
    const rowB = page.locator('.rank-table .el-table__row', { hasText: nameB })
    await expect(rowA).toBeVisible()
    await expect(rowB).toBeVisible()
    await expect(rowA).toContainText('★ 5.00')
    await expect(rowB).toContainText('★ 3.00')
    await expect(rowA.locator('td').nth(4)).toHaveText('2')
    await expect(rowB.locator('td').nth(4)).toHaveText('1')
    const idxA = await page.locator('.rank-table .el-table__row').evaluateAll(
      (rows, n) => rows.findIndex((r) => r.textContent?.includes(n)),
      nameA
    )
    const idxB = await page.locator('.rank-table .el-table__row').evaluateAll(
      (rows, n) => rows.findIndex((r) => r.textContent?.includes(n)),
      nameB
    )
    expect(idxA).toBeGreaterThanOrEqual(0)
    expect(idxB).toBeGreaterThan(idxA)
    void skillA

    // period 切换 → URL 同步；总榜显示累计范围
    await page.locator('.el-radio-button', { hasText: '近 30 天' }).click()
    await expect(page).toHaveURL(/period=30d/)
    await page.locator('.el-radio-button', { hasText: '总榜' }).click()
    await expect(page).toHaveURL(/period=all/)
    await expect(page.locator('.range-note')).toHaveText('统计范围：累计总榜')

    // 切回下载榜：下载次数列头与数值展示
    await page.locator('.el-radio-button', { hasText: '下载榜' }).click()
    await expect(page).toHaveURL(/metric=downloads/)
    await expect(page.locator('.el-table__header')).toContainText('下载次数')
    const dlApi = await (await request.get('/api/v1/rankings?metric=downloads&period=all&limit=50')).json()
    expect(dlApi.metric).toBe('downloads')
    expect(dlApi.period).toBe('all')
    expect(dlApi.from).toBeNull()
    expect(dlApi.to).toBeNull()
    const found = (dlApi.items as Array<{ id: number; value: number }>).find((x) => x.id === skillA.id)
    expect(found).toBeTruthy()
    expect(found!.value).toBeGreaterThanOrEqual(1)
  })

  test('推荐：排除当前与已收藏、仅公开技能、items/total/page/size 契约与跳转刷新上下文、广场热门推荐', async ({ browser, page }) => {
    const seed = getSeed()
    const owner = seed.users[0]
    const viewer = seed.users[3]
    const tag = randTag()
    const catResp = await (await page.request.get('/api/v1/categories')).json()
    const catSlug = (Array.isArray(catResp) && catResp[0]?.slug) || ''

    const base = await publishViaApi(page.request, owner, {
      name: `rec-base-${tag}`,
      displayName: `基准技能${tag}`,
      category: catSlug,
      tags: ['rec-shared', `rt-${tag}`]
    })
    await publishViaApi(page.request, owner, {
      name: `rec-cand-${tag}`,
      displayName: `同类候选${tag}`,
      category: catSlug,
      tags: ['rec-shared', `rt-${tag}`]
    })
    const favTarget = await publishViaApi(page.request, owner, {
      name: `rec-fav-${tag}`,
      displayName: `已收藏排除${tag}`,
      category: catSlug,
      tags: ['rec-shared']
    })

    const favResp = await page.request.put(`/api/v1/skills/${owner.username}/${favTarget.name}/favorite`, {
      headers: patHeaders(viewer)
    })
    expect(favResp.status()).toBe(200)

    // API 契约：排除当前与已收藏，携带分页信封
    const recResp = await page.request.get(`/api/v1/recommendations?skill_id=${base.id}&page=1&size=20`, {
      headers: patHeaders(viewer)
    })
    expect(recResp.ok()).toBeTruthy()
    const recData = await recResp.json()
    expect(recData.total).toEqual(expect.any(Number))
    expect(recData.page).toBe(1)
    expect(recData.size).toBe(20)
    const items = (recData.items || []) as Array<{ id: number; visibility: string }>
    expect(items.every((s) => s.visibility === 'public')).toBe(true)
    expect(items.some((s) => s.id === base.id)).toBe(false)
    expect(items.some((s) => s.id === favTarget.id)).toBe(false)

    // 详情页推荐区跳转：上下文（标题、CLI 命令）同步刷新为新技能
    const ctx = await newSessionContext(browser, viewer)
    const vpage = await ctx.newPage()
    await vpage.goto(`/skills/${base.owner}/${base.name}`)
    const recSection = vpage.locator('.rec-section')
    await expect(recSection).toBeVisible()
    await expect(recSection).not.toContainText(favTarget.display_name)

    const firstRec = recSection.locator('.skill-card').first()
    await expect(firstRec).toBeVisible()
    const targetHref = `/skills/${base.owner}/` // 从卡片 meta 读取精确 owner/name
    const metaText = await firstRec.locator('.skill-meta').innerText()
    const [recOwner, recName] = metaText.trim().split(/\s*\/\s*/)
    void targetHref
    await firstRec.click()
    await expect(vpage).toHaveURL(new RegExp(`/skills/${recOwner}/${recName}$`))
    await expect(vpage.locator('.command-box').first()).toContainText(`skillhub install ${recOwner}/${recName}`)
    await expect(vpage.locator('.skill-h1')).not.toHaveText(`基准技能${tag}`)

    // 广场热门推荐区（无筛选时展示）
    await vpage.goto('/')
    await expect(vpage.locator('.hot-section')).toBeVisible()
    await expect(vpage.locator('.hot-section .hot-item').first()).toBeVisible()
    await ctx.close()
  })
})
