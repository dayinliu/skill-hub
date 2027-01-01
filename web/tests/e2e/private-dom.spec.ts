import { test, expect } from '@playwright/test'
import { getSeed, randTag, newSessionContext, publishViaApi, setSkillMetaApi } from './seed'

/**
 * 私有技能浏览器 DOM 不可见（E2E 数据面补充）：
 * 覆盖公共广场、搜索（q/tags）、榜单、推荐、收藏页、直接详情 URL 与公共 API；
 * 非作者登录态与匿名态均不可见，作者凭有效会话可读。
 */
test.describe('AC2 私有技能隔离与浏览器 DOM 不可见', () => {
  test('公开转私后立即从广场/搜索/榜单/推荐/收藏/他人详情 DOM 消失，作者仍可读', async ({ browser, page, request }) => {
    const seed = getSeed()
    const owner = seed.users[0]
    const other = seed.users[1]
    const tag = randTag()
    const name = `priv-flip-${tag}`
    const displayName = `私有机密标题${tag}`
    const secretDesc = `内部私有机密说明${tag}`
    const uniqueTag = `privtag${tag}`

    const skill = await publishViaApi(page.request, owner, {
      name,
      displayName,
      description: secretDesc,
      tags: [uniqueTag]
    })

    // 非作者先收藏并评分，确保转私前确实进入过其收藏列表与互动状态
    const favPut = await request.put(`/api/v1/skills/${owner.username}/${name}/favorite`, {
      headers: { Authorization: `Bearer ${other.pat}` }
    })
    expect(favPut.status()).toBe(200)
    const ratePut = await request.put(`/api/v1/skills/${owner.username}/${name}/rating`, {
      headers: { Authorization: `Bearer ${other.pat}` },
      data: { score: 5 }
    })
    expect(ratePut.status()).toBe(200)

    // 非作者收藏页转私前可见（正向对照）
    const otherCtx = await newSessionContext(browser, other)
    const otherPage = await otherCtx.newPage()
    await otherPage.goto('/favorites')
    await expect(otherPage.locator('.favorites-panel')).toContainText(displayName)

    // 作者将技能转为私有（后端立即从公共数据、收藏展示与公共镜像移除）
    await setSkillMetaApi(request, owner, skill, { visibility: 'private' })

    // ---- 非作者登录态浏览器 DOM ----
    await Promise.all([
      otherPage.waitForResponse((r) => r.url().includes('/api/v1/my/favorites')),
      otherPage.goto('/favorites')
    ])
    await otherPage.waitForLoadState('networkidle')
    await expect(otherPage.locator('.favorites-panel .skill-card', { hasText: name })).toHaveCount(0)
    await expect(otherPage.locator('.favorites-panel')).not.toContainText(displayName)
    expect(await otherPage.locator('body').innerText()).not.toContain(secretDesc)
    const myFavJson = await (await otherPage.request.get('/api/v1/my/favorites')).json()
    expect((myFavJson.items || []).some((s: { id: number }) => s.id === skill.id)).toBe(false)

    await otherPage.goto('/')
    await expect(otherPage.locator('.home')).toBeVisible()
    await otherPage.locator('.home .hero-search input').fill(name)
    await otherPage.locator('.home .hero-search input').press('Enter')
    await expect(otherPage).toHaveURL(new RegExp(`q=${name}`))
    await expect(otherPage.locator('.no-match')).toBeVisible()
    await expect(otherPage.locator('.skill-card', { hasText: name })).toHaveCount(0)
    expect(await otherPage.locator('body').innerText()).not.toContain(displayName)

    // 标签筛选不泄露（直接按 URL tags 过滤，不依赖前 40 个标签选项展示）
    await otherPage.goto(`/?tags=${uniqueTag}`)
    await expect(otherPage.locator('.no-match')).toBeVisible()
    await expect(otherPage.locator('.skill-card', { hasText: name })).toHaveCount(0)
    expect(await otherPage.locator('body').innerText()).not.toContain(displayName)

    // 榜单（下载榜与评分榜、总榜）不泄露
    for (const metric of ['downloads', 'rating']) {
      await otherPage.goto(`/rankings?metric=${metric}&period=all`)
      await otherPage.waitForLoadState('networkidle')
      await expect(otherPage.locator('.rankings-page')).toBeVisible()
      expect(await otherPage.locator('body').innerText()).not.toContain(displayName)
      expect(await otherPage.locator('body').innerText()).not.toContain(name)
    }

    // 推荐 API 与广场热门推荐区不泄露
    const recJson = await (await otherPage.request.get('/api/v1/recommendations?size=50')).json()
    expect((recJson.items || []).some((s: { id: number }) => s.id === skill.id)).toBe(false)
    await otherPage.goto('/')
    await otherPage.waitForLoadState('networkidle')
    await expect(otherPage.locator('.skill-card', { hasText: name })).toHaveCount(0)
    expect(await otherPage.locator('body').innerText()).not.toContain(displayName)

    // 直接详情 URL：页面只给通用空态，不渲染任何私有标题/简介；互动接口 404
    await otherPage.goto(`/skills/${owner.username}/${name}`)
    await expect(otherPage.locator('.detail')).toContainText('技能不存在或为私有')
    await expect(otherPage.locator('.skill-h1')).toHaveCount(0)
    expect(await otherPage.locator('body').innerText()).not.toContain(displayName)
    expect(await otherPage.locator('body').innerText()).not.toContain(secretDesc)
    expect((await otherPage.request.get(`/api/v1/skills/${owner.username}/${name}`)).status()).toBe(404)
    expect((await otherPage.request.put(`/api/v1/skills/${owner.username}/${name}/favorite`)).status()).toBe(404)
    expect((await otherPage.request.put(`/api/v1/skills/${owner.username}/${name}/rating`, { data: { score: 5 } })).status()).toBe(404)

    // ---- 匿名态浏览器 DOM 与公共列表 API ----
    const anonCtx = await newSessionContext(browser)
    const anonPage = await anonCtx.newPage()
    await anonPage.goto(`/?q=${name}`)
    await expect(anonPage.locator('.no-match')).toBeVisible()
    await expect(anonPage.locator('.skill-card', { hasText: name })).toHaveCount(0)
    expect(await anonPage.locator('body').innerText()).not.toContain(displayName)

    await anonPage.goto(`/skills/${owner.username}/${name}`)
    await expect(anonPage.locator('.detail')).toContainText('技能不存在或为私有')
    await expect(anonPage.locator('.skill-h1')).toHaveCount(0)
    expect(await anonPage.locator('body').innerText()).not.toContain(displayName)

    const listJson = await (await request.get(`/api/v1/skills?q=${name}`)).json()
    expect((listJson.items || []).some((s: { id: number }) => s.id === skill.id)).toBe(false)
    expect((await request.get(`/api/v1/skills/${owner.username}/${name}`)).status()).toBe(404)
    expect((await request.get(`/api/v1/skills/${owner.username}/${name}/files`)).status()).toBe(404)

    // ---- 作者本人凭有效会话可读私有详情与私有列表 ----
    const authorCtx = await newSessionContext(browser, owner)
    const authorPage = await authorCtx.newPage()
    await authorPage.goto(`/skills/${owner.username}/${name}`)
    await expect(authorPage.locator('.skill-h1')).toHaveText(displayName)
    await expect(authorPage.locator('.title-row')).toContainText('私有')
    await expect(authorPage.locator('.desc-row')).toContainText(secretDesc)
    await expect(authorPage.locator('.markdown-body')).toContainText(name)

    await authorPage.goto('/my')
    await expect(authorPage.locator('.my-skills')).toContainText(name)

    await otherCtx.close()
    await anonCtx.close()
    await authorCtx.close()
  })

  test('直接以私有可见性发布的技能从不进入公共 DOM，作者可见', async ({ browser, request }) => {
    const seed = getSeed()
    const owner = seed.users[2]
    const viewer = seed.users[3]
    const tag = randTag()
    const name = `priv-born-${tag}`
    const displayName = `原生私有显示名${tag}`

    await publishViaApi(request, owner, {
      name,
      displayName,
      description: `原生私有描述${tag}`,
      visibility: 'private'
    })

    const vCtx = await newSessionContext(browser, viewer)
    const vPage = await vCtx.newPage()
    await vPage.goto(`/?q=${name}`)
    await expect(vPage.locator('.no-match')).toBeVisible()
    expect(await vPage.locator('body').innerText()).not.toContain(displayName)
    await vPage.goto('/rankings?metric=downloads&period=all')
    await vPage.waitForLoadState('networkidle')
    expect(await vPage.locator('body').innerText()).not.toContain(displayName)
    await vCtx.close()

    const aCtx = await newSessionContext(browser, owner)
    const aPage = await aCtx.newPage()
    await aPage.goto(`/skills/${owner.username}/${name}`)
    await expect(aPage.locator('.skill-h1')).toHaveText(displayName)
    await expect(aPage.locator('.title-row')).toContainText('私有')
    await aCtx.close()
  })
})
