import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { mount, flushPromises, type VueWrapper } from '@vue/test-utils'
import { createRouter, createMemoryHistory } from 'vue-router'
import { createPinia, setActivePinia } from 'pinia'
import ElementPlus, { ElMessage } from 'element-plus'
import * as Icons from '@element-plus/icons-vue'
import Home from '@/views/Home.vue'
import { useAuthStore } from '@/stores/auth'
import type { Skill } from '@/api/skills'

const skillsMock = vi.hoisted(() => ({
  listSkills: vi.fn(),
  getCategories: vi.fn(),
  getTags: vi.fn()
}))

const interMock = vi.hoisted(() => ({
  myFavorites: vi.fn(),
  putFavorite: vi.fn(),
  deleteFavorite: vi.fn(),
  getRecommendations: vi.fn()
}))

vi.mock('@/api/skills', () => skillsMock)
vi.mock('@/api/interactions', () => interMock)

function makeSkill(id: number, overrides: Partial<Skill> = {}): Skill {
  return {
    id,
    owner: 'alice',
    name: `skill-${id}`,
    display_name: `技能${id}`,
    description: `描述${id}`,
    category: '开发工具',
    category_slug: 'dev',
    tags: ['t1'],
    visibility: 'public',
    latest_version: '1.0.0',
    download_count: 10 * id,
    version_count: 1,
    favorite_count: 0,
    rating_count: 0,
    rating_avg: null,
    created_at: '2026-01-01T00:00:00Z',
    updated_at: '2026-01-01T00:00:00Z',
    ...overrides
  }
}

function deferred<T>() {
  let resolve!: (v: T) => void
  let reject!: (e: unknown) => void
  const promise = new Promise<T>((res, rej) => {
    resolve = res
    reject = rej
  })
  return { promise, resolve, reject }
}

async function mountHome(initialUrl = '/', loggedIn = false) {
  const pinia = createPinia()
  setActivePinia(pinia)
  const auth = useAuthStore()
  auth.checked = true
  auth.user = loggedIn ? { id: 2, username: 'bob', role: 'user' } : null

  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/', name: 'home', component: Home },
      { path: '/login', name: 'login', component: { template: '<div />' } },
      { path: '/upload', component: { template: '<div />' } },
      { path: '/skills/:owner/:name', component: { template: '<div />' } }
    ]
  })
  await router.push(initialUrl)
  await router.isReady()
  const wrapper = mount(Home, {
    global: { plugins: [router, pinia, ElementPlus], components: { ...Icons } }
  })
  await flushPromises()
  return { wrapper, router }
}

describe('Home 广场搜索 / URL / 过期响应 / 收藏', () => {
  let wrapper: VueWrapper | undefined

  beforeEach(() => {
    vi.clearAllMocks()
    localStorage.clear()
    if (!(globalThis as Record<string, unknown>).ResizeObserver) {
      ;(globalThis as Record<string, unknown>).ResizeObserver = class {
        observe() {}
        unobserve() {}
        disconnect() {}
      }
    }
    skillsMock.getCategories.mockResolvedValue([{ id: 1, slug: 'dev', name: '开发工具' }])
    skillsMock.getTags.mockResolvedValue([{ id: 1, name: 't1' }, { id: 2, name: 't2' }])
    skillsMock.listSkills.mockResolvedValue({ items: [makeSkill(1)], total: 1, page: 1, size: 12 })
    interMock.myFavorites.mockResolvedValue({ items: [], total: 0, page: 1, size: 100 })
    interMock.getRecommendations.mockResolvedValue({ items: [makeSkill(99, { name: 'rec-skill', display_name: '热门技能' })], total: 1, page: 1, size: 6 })
    vi.spyOn(ElMessage, 'info').mockImplementation(() => ({}) as never)
    vi.spyOn(ElMessage, 'success').mockImplementation(() => ({}) as never)
  })

  afterEach(async () => {
    wrapper?.unmount()
    wrapper = undefined
    vi.restoreAllMocks()
  })

  it('URL 恢复 q/category/tags/sort/page 并透传给列表接口，兼容 items:null', async () => {
    skillsMock.listSkills.mockResolvedValue({ items: null, total: 0, page: 2, size: 12 })
    const m = await mountHome('/?q=go&category=dev&tags=t1,t2&sort=downloads&page=2')
    wrapper = m.wrapper
    expect(skillsMock.listSkills).toHaveBeenCalledWith({
      query: 'go',
      category: 'dev',
      tags: 't1,t2',
      sort: 'downloads',
      page: 2,
      size: 12
    })
    expect(wrapper.find('.hero-search input').element).toHaveProperty('value', 'go')
    expect(wrapper.find('.filter-bar .el-select').text()).toContain('最多下载')
    const checked = wrapper.findAll('.el-check-tag').filter((t) => t.classes('is-checked')).map((t) => t.text())
    expect(checked).toEqual(['t1', 't2'])
    expect(wrapper.find('.no-match').exists()).toBe(true)
    expect(wrapper.text()).toContain('未找到匹配的技能')
    expect(wrapper.text()).not.toContain('还没有技能')
  })

  it('无筛选且空库（items:null）→ 空库文案与发布入口，展示热门推荐', async () => {
    skillsMock.listSkills.mockResolvedValue({ items: null, total: 0, page: 1, size: 12 })
    const m = await mountHome('/')
    wrapper = m.wrapper
    expect(wrapper.text()).toContain('还没有技能，快来上传第一个吧')
    expect(wrapper.find('.hot-section').exists()).toBe(true)
    expect(wrapper.find('.hot-section').text()).toContain('热门推荐')
    expect(wrapper.findAll('.hot-item').map((a) => a.attributes('href'))).toContain('/skills/alice/rec-skill')
    expect(wrapper.find('.pager').exists()).toBe(false)
  })

  it('无匹配空态点击「重置筛选」清空 URL 并恢复全量列表', async () => {
    skillsMock.listSkills
      .mockResolvedValueOnce({ items: [], total: 0, page: 1, size: 12 })
      .mockResolvedValue({ items: [makeSkill(1)], total: 1, page: 1, size: 12 })
    const m = await mountHome('/?q=no-such')
    wrapper = m.wrapper
    await wrapper.find('.no-match button').trigger('click')
    await flushPromises()
    expect(m.router.currentRoute.value.fullPath).toBe('/')
    expect(wrapper.text()).toContain('技能1')
  })

  it('page=2 时切分类/排序/标签/搜索均回到第一页（URL 移除 page）', async () => {
    skillsMock.listSkills.mockResolvedValue({ items: [makeSkill(1)], total: 40, page: 1, size: 12 })
    const m = await mountHome('/?page=2')
    wrapper = m.wrapper

    const devChip = wrapper.findAll('.chip').find((c) => c.text() === '开发工具')!
    await devChip.trigger('click')
    await flushPromises()
    expect(m.router.currentRoute.value.query).toEqual({ category: 'dev' })

    await m.router.push('/?page=2&sort=downloads')
    await flushPromises()
    await wrapper.findAll('.chip').find((c) => c.text() === '全部')!.trigger('click')
    await flushPromises()
    expect(m.router.currentRoute.value.query).toEqual({ sort: 'downloads' })

    await m.router.push('/?page=2')
    await flushPromises()
    const input = wrapper.find('.hero-search input')
    await input.setValue('new-q')
    await input.trigger('keyup.enter')
    await flushPromises()
    expect(m.router.currentRoute.value.query).toEqual({ q: 'new-q' })
    expect(skillsMock.listSkills).toHaveBeenLastCalledWith(expect.objectContaining({ query: 'new-q', page: 1 }))
  })

  it('过期响应不得覆盖后发先至的最新列表', async () => {
    const slow = deferred<{ items: Skill[]; total: number; page: number; size: number }>()
    skillsMock.listSkills
      .mockResolvedValueOnce({ items: [makeSkill(1, { display_name: '初始技能' })], total: 1, page: 1, size: 12 })
      .mockReturnValueOnce(slow.promise)
      .mockResolvedValueOnce({ items: [makeSkill(2, { display_name: '最新技能' })], total: 1, page: 1, size: 12 })
    const m = await mountHome('/')
    wrapper = m.wrapper

    await m.router.push('/?q=slow')
    await m.router.push('/?q=fast')
    await flushPromises()
    expect(wrapper.text()).toContain('最新技能')

    slow.resolve({ items: [makeSkill(3, { display_name: '过期技能' })], total: 1, page: 1, size: 12 })
    await flushPromises()
    expect(wrapper.text()).toContain('最新技能')
    expect(wrapper.text()).not.toContain('过期技能')
  })

  it('加载失败显示可重试空态，点击重试后恢复', async () => {
    skillsMock.listSkills
      .mockRejectedValueOnce(new Error('network'))
      .mockResolvedValue({ items: [makeSkill(5)], total: 1, page: 1, size: 12 })
    const m = await mountHome('/')
    wrapper = m.wrapper
    expect(wrapper.find('.load-error').exists()).toBe(true)
    const retryBtn = wrapper.find('.load-error').findAll('button').find((b) => b.text() === '重试')!
    await retryBtn.trigger('click')
    await flushPromises()
    expect(wrapper.find('.load-error').exists()).toBe(false)
    expect(wrapper.text()).toContain('技能5')
  })

  it('未登录点击卡片收藏跳登录并携带 redirect，不发收藏请求', async () => {
    const m = await mountHome('/?q=skill', false)
    wrapper = m.wrapper
    await wrapper.find('.skill-card .fav-btn').trigger('click')
    await flushPromises()
    expect(interMock.putFavorite).not.toHaveBeenCalled()
    expect(m.router.currentRoute.value.path).toBe('/login')
    expect(m.router.currentRoute.value.query.redirect).toBe('/?q=skill')
  })

  it('登录后收藏调用 putFavorite 并同步爱心状态；已收藏可取消', async () => {
    interMock.putFavorite.mockResolvedValue({ ok: true, favorited: true, favorite_count: 1 })
    interMock.deleteFavorite.mockResolvedValue({ ok: true, favorited: false, favorite_count: 0 })
    const m = await mountHome('/', true)
    wrapper = m.wrapper
    const favBtn = wrapper.find('.skill-card .fav-btn')
    await favBtn.trigger('click')
    await flushPromises()
    expect(interMock.putFavorite).toHaveBeenCalledWith('alice', 'skill-1')
    expect(wrapper.find('.skill-card .fav-btn').attributes('aria-label')).toBe('取消收藏')

    await wrapper.find('.skill-card .fav-btn').trigger('click')
    await flushPromises()
    expect(interMock.deleteFavorite).toHaveBeenCalledWith('alice', 'skill-1')
    expect(wrapper.find('.skill-card .fav-btn').attributes('aria-label')).toBe('收藏')
  })

  it('.chip 为原生 button、可聚焦（tabIndex=0）且键盘激活语义（点击/Enter 语义）更新筛选与 aria-pressed', async () => {
    const m = await mountHome('/')
    wrapper = m.wrapper
    const chips = wrapper.findAll('.chips .chip')
    expect(chips.length).toBeGreaterThanOrEqual(2)
    for (const c of chips) {
      expect(c.element.tagName).toBe('BUTTON')
      expect(c.attributes('type')).toBe('button')
      expect((c.element as HTMLButtonElement).tabIndex).toBe(0)
      expect(c.attributes('aria-pressed')).toBeDefined()
      expect(c.attributes('disabled')).toBeUndefined()
    }
    const allChip = chips[0]
    expect(allChip.attributes('aria-pressed')).toBe('true')
    const devChip = chips.find((c) => c.text() === '开发工具')!
    await devChip.trigger('focus')
    await devChip.trigger('click')
    await flushPromises()
    expect(m.router.currentRoute.value.query.category).toBe('dev')
    const activeDev = wrapper.findAll('.chips .chip').find((c) => c.text() === '开发工具')!
    expect(activeDev.classes('active')).toBe(true)
    expect(activeDev.attributes('aria-pressed')).toBe('true')
  })

  it('首页收藏成功回写卡片 favorite_count；put/delete 失败经 favRev 复位爱心不卡在乐观态', async () => {
    interMock.putFavorite.mockRejectedValueOnce(new Error('500'))
    const m = await mountHome('/', true)
    wrapper = m.wrapper
    expect(wrapper.find('.skill-card .fav-btn').attributes('aria-label')).toBe('收藏')
    expect(wrapper.find('.skill-card .foot-fav').text()).toContain('0')

    // 收藏请求失败：本地乐观翻转后须由 favRev 复位回 false
    await wrapper.find('.skill-card .fav-btn').trigger('click')
    await flushPromises()
    await vi.waitFor(() => {
      expect(wrapper.find('.skill-card .fav-btn').attributes('aria-label')).toBe('收藏')
    })
    expect(wrapper.find('.skill-card .foot-fav').text()).toContain('0')

    // 收藏成功：favorite_count 回写到卡片底部计数
    interMock.putFavorite.mockResolvedValueOnce({ ok: true, favorited: true, favorite_count: 9 })
    await wrapper.find('.skill-card .fav-btn').trigger('click')
    await flushPromises()
    expect(wrapper.find('.skill-card .fav-btn').attributes('aria-label')).toBe('取消收藏')
    await vi.waitFor(() => {
      expect(wrapper.find('.skill-card .foot-fav').text()).toContain('9')
    })

    // 取消收藏失败且服务端仍为已收藏：乐观态 false 被 favRev 复位回 true，计数不被改坏
    interMock.deleteFavorite.mockRejectedValueOnce(new Error('500'))
    interMock.myFavorites.mockResolvedValue({ items: [makeSkill(1, { favorite_count: 9 })], total: 1, page: 1, size: 100 })
    await wrapper.find('.skill-card .fav-btn').trigger('click')
    await flushPromises()
    await vi.waitFor(() => {
      expect(wrapper.find('.skill-card .fav-btn').attributes('aria-label')).toBe('取消收藏')
    })
    expect(wrapper.find('.skill-card .foot-fav').text()).toContain('9')
  })
})
