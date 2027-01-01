import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { mount, flushPromises, type VueWrapper } from '@vue/test-utils'
import { createRouter, createMemoryHistory } from 'vue-router'
import ElementPlus, { ElMessage } from 'element-plus'
import * as Icons from '@element-plus/icons-vue'
import FavoritesPanel from '@/components/FavoritesPanel.vue'
import type { Skill } from '@/api/skills'

const interMock = vi.hoisted(() => ({
  myFavorites: vi.fn(),
  putFavorite: vi.fn(),
  deleteFavorite: vi.fn()
}))

vi.mock('@/api/interactions', () => interMock)

function favSkill(id: number): Skill {
  return {
    id,
    owner: 'alice',
    name: `fav-${id}`,
    display_name: `收藏技能${id}`,
    description: 'desc',
    category: 'dev',
    category_slug: 'dev',
    tags: [],
    visibility: 'public',
    latest_version: '1.0.0',
    download_count: 1,
    version_count: 1,
    created_at: '2026-01-01T00:00:00Z',
    updated_at: '2026-01-01T00:00:00Z'
  }
}

async function mountPanel() {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: '/', component: { template: '<div />' } }, { path: '/skills/:owner/:name', component: { template: '<div />' } }]
  })
  await router.push('/')
  await router.isReady()
  return mount(FavoritesPanel, { global: { plugins: [router, ElementPlus], components: { ...Icons } } })
}

describe('FavoritesPanel 我的收藏（分页 / items:null / 取消收藏）', () => {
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
    vi.spyOn(ElMessage, 'success').mockImplementation(() => ({}) as never)
  })
  afterEach(() => {
    wrapper?.unmount()
    wrapper = undefined
    vi.restoreAllMocks()
  })

  it('items:null 且 total=0 显示空收藏态与去广场入口', async () => {
    interMock.myFavorites.mockResolvedValue({ items: null, total: 0, page: 1, size: 12 })
    wrapper = await mountPanel()
    await flushPromises()
    expect(interMock.myFavorites).toHaveBeenCalledWith({ page: 1, size: 12 })
    expect(wrapper.text()).toContain('还没有收藏的技能')
    expect(wrapper.findAll('button').some((b) => b.text() === '去广场看看')).toBe(true)
  })

  it('分页翻页触发对应 page 拉取，取消收藏调用 DELETE 并刷新列表', async () => {
    interMock.myFavorites
      .mockResolvedValueOnce({ items: [favSkill(1)], total: 25, page: 1, size: 12 })
      .mockResolvedValueOnce({ items: [favSkill(13)], total: 25, page: 2, size: 12 })
      .mockResolvedValue({ items: [], total: 0, page: 2, size: 12 })
    interMock.deleteFavorite.mockResolvedValue({ ok: true, favorited: false, favorite_count: 0 })

    wrapper = await mountPanel()
    await flushPromises()
    expect(wrapper.text()).toContain('收藏技能1')

    const page2 = wrapper.findAll('.el-pager li').find((li) => li.text() === '2')!
    await page2.trigger('click')
    await flushPromises()
    expect(interMock.myFavorites).toHaveBeenLastCalledWith({ page: 2, size: 12 })
    expect(wrapper.text()).toContain('收藏技能13')

    await wrapper.find('.skill-card .fav-btn').trigger('click')
    await flushPromises()
    expect(interMock.deleteFavorite).toHaveBeenCalledWith('alice', 'fav-13')
    expect(wrapper.text()).toContain('还没有收藏的技能')
  })

  it('末页仅剩 1 条取消收藏后自动回退上一页并请求 page=1，不停留在空末页', async () => {
    const page1Items = Array.from({ length: 12 }, (_, i) => favSkill(i + 1))
    interMock.myFavorites.mockImplementation(({ page }: { page: number; size: number }) =>
      Promise.resolve(
        page === 2
          ? { items: [favSkill(13)], total: 13, page: 2, size: 12 }
          : { items: page1Items, total: 13, page: 1, size: 12 }
      )
    )
    interMock.deleteFavorite.mockResolvedValue({ ok: true, favorited: false, favorite_count: 0 })

    wrapper = await mountPanel()
    await flushPromises()
    const page2 = wrapper.findAll('.el-pager li').find((li) => li.text() === '2')!
    await page2.trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('收藏技能13')
    interMock.myFavorites.mockClear()

    await wrapper.find('.skill-card .fav-btn').trigger('click')
    await flushPromises()

    expect(interMock.deleteFavorite).toHaveBeenCalledWith('alice', 'fav-13')
    expect(interMock.myFavorites).toHaveBeenCalledTimes(1)
    expect(interMock.myFavorites).toHaveBeenLastCalledWith({ page: 1, size: 12 })
    expect(wrapper.find('.el-pager li.is-active').text()).toBe('1')
    expect(wrapper.text()).not.toContain('还没有收藏的技能')
  })
})
