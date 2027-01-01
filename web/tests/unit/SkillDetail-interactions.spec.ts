import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { mount, flushPromises, type VueWrapper } from '@vue/test-utils'
import { createRouter, createMemoryHistory } from 'vue-router'
import { createPinia, setActivePinia } from 'pinia'
import ElementPlus, { ElMessage } from 'element-plus'
import * as Icons from '@element-plus/icons-vue'
import SkillDetail from '@/views/SkillDetail.vue'
import { useAuthStore } from '@/stores/auth'
import type { Skill } from '@/api/skills'

const skillsMock = vi.hoisted(() => ({
  getSkill: vi.fn(),
  getVersions: vi.fn(),
  getFiles: vi.fn(),
  getRaw: vi.fn(),
  getStats: vi.fn(),
  downloadUrl: vi.fn(),
  rollbackVersion: vi.fn()
}))

const interMock = vi.hoisted(() => ({
  getInteraction: vi.fn(),
  putFavorite: vi.fn(),
  deleteFavorite: vi.fn(),
  putRating: vi.fn(),
  getRecommendations: vi.fn()
}))

vi.mock('@/api/skills', () => skillsMock)
vi.mock('@/api/interactions', () => interMock)
vi.mock('@/components/MarkdownView.vue', () => ({ default: { render: () => null } }))
vi.mock('@/components/FileTree.vue', () => ({ default: { render: () => null } }))

function makeSkill(overrides: Partial<Skill> = {}): Skill {
  return {
    id: 1,
    owner: 'alice',
    name: 'demo',
    display_name: '示例技能',
    description: '技能简介',
    category: 'dev',
    category_slug: 'dev',
    tags: [],
    visibility: 'public',
    latest_version: '1.0.0',
    download_count: 12,
    version_count: 1,
    favorite_count: 3,
    rating_count: 2,
    rating_avg: 4,
    created_at: '2026-01-01T00:00:00Z',
    updated_at: '2026-01-01T00:00:00Z',
    ...overrides
  }
}

async function mountDetail(opts: { path?: string; user?: { id: number; username: string; role: string } | null; skill?: Skill; skillsByName?: Record<string, Skill>; getSkillImpl?: (o: string, n: string) => Promise<Skill> } = {}) {
  const pinia = createPinia()
  setActivePinia(pinia)
  const auth = useAuthStore()
  auth.checked = true
  auth.user = opts.user === undefined ? { id: 2, username: 'bob', role: 'user' } : opts.user
  skillsMock.getSkill.mockImplementation(
    opts.getSkillImpl ?? (async (_o: string, n: string) => opts.skillsByName?.[n] ?? opts.skill ?? makeSkill())
  )
  skillsMock.getVersions.mockResolvedValue([])
  skillsMock.getFiles.mockResolvedValue([])
  skillsMock.getRaw.mockResolvedValue('')
  skillsMock.getStats.mockResolvedValue({ total: 0, last30: [], by_version: [] })
  skillsMock.downloadUrl.mockImplementation((_o: string, _n: string, f: string) => `/api/v1/skills/o/n/download?format=${f}`)

  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/', component: { template: '<div />' } },
      { path: '/login', component: { template: '<div />' } },
      { path: '/skills/:owner/:name', name: 'skill-detail', component: SkillDetail }
    ]
  })
  await router.push(opts.path ?? '/skills/alice/demo')
  await router.isReady()
  const wrapper = mount(SkillDetail, {
    global: { plugins: [router, pinia, ElementPlus], components: { ...Icons } }
  })
  await flushPromises()
  return { wrapper, router }
}

describe('SkillDetail 互动与 AC1 详情要素', () => {
  let wrapper: VueWrapper | undefined
  beforeEach(() => {
    vi.clearAllMocks()
    if (!(globalThis as Record<string, unknown>).ResizeObserver) {
      ;(globalThis as Record<string, unknown>).ResizeObserver = class {
        observe() {}
        unobserve() {}
        disconnect() {}
      }
    }
    interMock.getInteraction.mockResolvedValue({ favorited: false, rating: 0 })
    interMock.getRecommendations.mockResolvedValue({ items: null, total: 0, page: 1, size: 6 })
    vi.spyOn(ElMessage, 'success').mockImplementation(() => ({}) as never)
    vi.spyOn(ElMessage, 'info').mockImplementation(() => ({}) as never)
  })
  afterEach(() => {
    wrapper?.unmount()
    wrapper = undefined
    vi.restoreAllMocks()
  })

  it('CLI 一键安装、当前 origin Git、ZIP/TGZ、各 tab 与星级读屏标签齐全', async () => {
    const m = await mountDetail()
    wrapper = m.wrapper
    const boxes = wrapper.findAll('.command-box')
    expect(boxes[0].text()).toContain('skillhub install alice/demo')
    expect(boxes[1].text()).toContain(`git clone ${window.location.origin}/git/alice/demo.git`)
    expect(wrapper.find('a[href="/api/v1/skills/o/n/download?format=zip"]').exists()).toBe(true)
    expect(wrapper.find('a[href="/api/v1/skills/o/n/download?format=tgz"]').exists()).toBe(true)
    const tabs = wrapper.findAll('.el-tabs__item').map((t) => t.text())
    expect(tabs.some((t) => t === '说明')).toBe(true)
    expect(tabs.some((t) => t.startsWith('版本历史'))).toBe(true)
    expect(tabs).toEqual(expect.arrayContaining(['文件', '统计']))

    const rate = wrapper.find('.el-rate')
    expect(rate.exists()).toBe(true)
    expect(rate.attributes('role')).toBe('slider')
    expect(rate.attributes('aria-label')).toBeTruthy()
  })

  it('恢复个人互动状态：已收藏与已有评分回填', async () => {
    interMock.getInteraction.mockResolvedValue({ favorited: true, rating: 4 })
    const m = await mountDetail()
    wrapper = m.wrapper
    expect(wrapper.find('.fav-big').attributes('aria-pressed')).toBe('true')
    expect(wrapper.find('.fav-big').text()).toContain('已收藏')
    expect(wrapper.find('.el-rate').attributes('aria-valuenow')).toBe('4')
  })

  it('收藏/取消收藏更新计数与按钮态；评分提交整数并更新均分与人数', async () => {
    interMock.putFavorite.mockResolvedValue({ ok: true, favorited: true, favorite_count: 4 })
    interMock.deleteFavorite.mockResolvedValue({ ok: true, favorited: false, favorite_count: 3 })
    interMock.putRating.mockResolvedValue({ ok: true, score: 5, rating_count: 3, rating_avg: 4.67 })
    const m = await mountDetail()
    wrapper = m.wrapper

    await wrapper.find('.fav-big').trigger('click')
    await flushPromises()
    expect(interMock.putFavorite).toHaveBeenCalledWith('alice', 'demo')
    expect(wrapper.find('.meta-row').text()).toContain('♥ 4 人收藏')

    await wrapper.find('.fav-big').trigger('click')
    await flushPromises()
    expect(interMock.deleteFavorite).toHaveBeenCalledWith('alice', 'demo')

    const stars = wrapper.findAll('.el-rate__item')
    await stars[4].trigger('click')
    await flushPromises()
    expect(interMock.putRating).toHaveBeenCalledWith('alice', 'demo', 5)
    expect(wrapper.find('.meta-row').text()).toContain('4.7')
    expect(wrapper.find('.meta-row').text()).toContain('3 人评分')
  })

  it('评分失败回滚为 getInteraction 返回的服务端状态', async () => {
    interMock.getInteraction
      .mockResolvedValueOnce({ favorited: false, rating: 2 })
      .mockResolvedValueOnce({ favorited: false, rating: 2 })
    interMock.putRating.mockRejectedValue(new Error('400'))
    const m = await mountDetail()
    wrapper = m.wrapper
    await wrapper.findAll('.el-rate__item')[4].trigger('click')
    await flushPromises()
    expect(interMock.putRating).toHaveBeenCalledWith('alice', 'demo', 5)
    expect(wrapper.find('.el-rate').attributes('aria-valuenow')).toBe('2')
  })

  it('作者本人看到禁自评提示且不渲染星级；未登录提示登录评分', async () => {
    const author = await mountDetail({ user: { id: 1, username: 'alice', role: 'user' } })
    wrapper = author.wrapper
    expect(wrapper.text()).toContain('作者不能为自己的技能评分')
    expect(wrapper.find('.el-rate').exists()).toBe(false)
    wrapper.unmount()

    const anon = await mountDetail({ user: null })
    wrapper = anon.wrapper
    expect(wrapper.text()).toContain('登录后可为技能评分')
    await wrapper.find('.fav-big').trigger('click')
    await flushPromises()
    expect(interMock.putFavorite).not.toHaveBeenCalled()
    expect(anon.router.currentRoute.value.path).toBe('/login')
    expect(anon.router.currentRoute.value.query.redirect).toBe('/skills/alice/demo')
  })

  it('推荐列表处理 items:null 不崩溃；点击推荐卡片刷新为新技能上下文', async () => {
    const nextSkill = makeSkill({ id: 2, owner: 'carol', name: 'next-one', display_name: '下一个技能' })
    interMock.getRecommendations.mockResolvedValue({ items: [nextSkill], total: 1, page: 1, size: 6 })
    const m = await mountDetail({ skillsByName: { demo: makeSkill(), 'next-one': nextSkill } })
    wrapper = m.wrapper
    expect(wrapper.find('.rec-section').exists()).toBe(true)
    expect(wrapper.find('.rec-section').text()).toContain('下一个技能')

    await wrapper.find('.rec-section .skill-card').trigger('click')
    await vi.waitFor(() => {
      expect(m.router.currentRoute.value.fullPath).toBe('/skills/carol/next-one')
      expect(interMock.getRecommendations).toHaveBeenLastCalledWith({ skill_id: 2, size: 6 })
      expect(wrapper.find('.skill-h1').text()).toBe('下一个技能')
      expect(wrapper.findAll('.command-box')[0].text()).toContain('skillhub install carol/next-one')
    })
  })

  it('推荐接口返回 items:null 时正常展示详情且隐藏推荐区', async () => {
    interMock.getRecommendations.mockResolvedValue({ items: null, total: 0, page: 1, size: 6 })
    const m = await mountDetail()
    wrapper = m.wrapper
    expect(wrapper.find('.skill-h1').text()).toBe('示例技能')
    expect(wrapper.find('.rec-section').exists()).toBe(false)
  })

  it('作者查看自身私密技能隐藏收藏按钮（showFav=false），公开技能仍显示', async () => {
    const priv = await mountDetail({
      user: { id: 1, username: 'alice', role: 'user' },
      skill: makeSkill({ visibility: 'private' })
    })
    wrapper = priv.wrapper
    expect(wrapper.find('.skill-h1').text()).toBe('示例技能')
    expect(wrapper.text()).toContain('私有')
    expect(wrapper.find('.fav-big').exists()).toBe(false)
    wrapper.unmount()

    const pub = await mountDetail({
      user: { id: 1, username: 'alice', role: 'user' },
      skill: makeSkill({ visibility: 'public' })
    })
    wrapper = pub.wrapper
    expect(wrapper.find('.fav-big').exists()).toBe(true)
  })

  it('loadSeq 过期响应守卫：慢 getSkill 返回后不得覆盖新路由详情', async () => {
    let resolveSlow!: (s: Skill) => void
    const slowPromise = new Promise<Skill>((r) => { resolveSlow = r })
    const nextSkill = makeSkill({ id: 2, owner: 'carol', name: 'next-one', display_name: '后发新技能' })
    const m = await mountDetail({
      getSkillImpl: (_o, n) => (n === 'demo' ? slowPromise : Promise.resolve(nextSkill))
    })
    wrapper = m.wrapper

    await m.router.push('/skills/carol/next-one')
    await vi.waitFor(() => {
      expect(wrapper.find('.skill-h1').text()).toBe('后发新技能')
    })

    resolveSlow(makeSkill({ id: 1, display_name: '先发的过期慢技能' }))
    await flushPromises()
    expect(wrapper.find('.skill-h1').text()).toBe('后发新技能')
    expect(wrapper.text()).not.toContain('先发的过期慢技能')
  })

  it('loadSeq 过期子资源守卫：旧技能 getInteraction 迟到不得覆盖新技能的收藏与评分态', async () => {
    let resolveOldInter!: (v: { favorited: boolean; rating: number }) => void
    const oldInter = new Promise<{ favorited: boolean; rating: number }>((r) => { resolveOldInter = r })
    const nextSkill = makeSkill({ id: 2, owner: 'carol', name: 'next-one', display_name: '互动隔离技能' })
    interMock.getInteraction.mockImplementation((o: string, n: string) =>
      o === 'alice' && n === 'demo'
        ? oldInter
        : Promise.resolve({ favorited: false, rating: 2 })
    )
    const m = await mountDetail({
      skillsByName: { demo: makeSkill(), 'next-one': nextSkill }
    })
    wrapper = m.wrapper

    await m.router.push('/skills/carol/next-one')
    await vi.waitFor(() => {
      expect(wrapper.find('.skill-h1').text()).toBe('互动隔离技能')
      expect(wrapper.find('.el-rate').attributes('aria-valuenow')).toBe('2')
    })
    expect(wrapper.find('.fav-big').attributes('aria-pressed')).toBe('false')

    resolveOldInter({ favorited: true, rating: 5 })
    await flushPromises()
    expect(wrapper.find('.skill-h1').text()).toBe('互动隔离技能')
    expect(wrapper.find('.fav-big').attributes('aria-pressed')).toBe('false')
    expect(wrapper.find('.el-rate').attributes('aria-valuenow')).toBe('2')
  })
})
