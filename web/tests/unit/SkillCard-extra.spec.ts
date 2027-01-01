import { beforeEach, describe, expect, it } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { createRouter, createMemoryHistory } from 'vue-router'
import ElementPlus from 'element-plus'
import * as Icons from '@element-plus/icons-vue'
import SkillCard from '@/components/SkillCard.vue'
import type { Skill } from '@/api/skills'

function makeSkill(overrides: Partial<Skill> = {}): Skill {
  return {
    id: 7,
    owner: 'alice',
    name: 'demo',
    display_name: '演示技能',
    description: '简介文本',
    category: '开发工具',
    category_slug: 'dev',
    tags: ['cli'],
    visibility: 'public',
    latest_version: '1.0.0',
    download_count: 123,
    version_count: 2,
    favorite_count: 8,
    rating_count: 5,
    rating_avg: 4.25,
    created_at: '2026-01-01T00:00:00Z',
    updated_at: '2026-01-02T00:00:00Z',
    ...overrides
  }
}

async function mountCard(props: { skill: Skill; favorited?: boolean; authed?: boolean; favRev?: number }) {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/', component: { template: '<div />' } },
      { path: '/skills/:owner/:name', component: { template: '<div />' } }
    ]
  })
  await router.push('/')
  await router.isReady()
  const wrapper = mount(SkillCard, {
    props,
    global: { plugins: [router, ElementPlus], components: { ...Icons } }
  })
  return { wrapper, router }
}

describe('SkillCard AC1/AC2 扩展（不依赖 pinia）', () => {
  beforeEach(() => {
    if (!(globalThis as Record<string, unknown>).ResizeObserver) {
      ;(globalThis as Record<string, unknown>).ResizeObserver = class {
        observe() {}
        unobserve() {}
        disconnect() {}
      }
    }
  })

  it('展示分类、评分均分与评分人数、收藏数和下载数', async () => {
    const { wrapper } = await mountCard({ skill: makeSkill() })
    expect(wrapper.find('.foot-cat').text()).toBe('开发工具')
    expect(wrapper.find('.foot-rating').text()).toContain('4.3')
    expect(wrapper.find('.foot-rating').text()).toContain('5 人评分')
    expect(wrapper.find('.foot-rating').attributes('aria-label')).toBe('评分 4.3，5 人评分')
    expect(wrapper.find('.foot-fav').text()).toContain('8')
    expect(wrapper.find('.card-foot').text()).toContain('123')
  })

  it('零票 rating_avg=null / 缺省互动字段时回退暂无与 0，aria-label 文案完整无空档', async () => {
    const { wrapper } = await mountCard({
      skill: makeSkill({ rating_avg: null, rating_count: undefined, favorite_count: undefined })
    })
    expect(wrapper.find('.foot-rating').text()).toContain('暂无')
    expect(wrapper.find('.foot-rating').text()).toContain('0 人评分')
    expect(wrapper.find('.foot-rating').attributes('aria-label')).toBe('评分 暂无，0 人评分')
    expect(wrapper.find('.foot-rating').attributes('aria-label')).not.toContain('评分 ，')
    expect(wrapper.find('.foot-fav').text()).toContain('0')
  })

  it('标题为 router-link（渲染 a 标签且 href 指向详情），与收藏按钮相互独立', async () => {
    const { wrapper, router } = await mountCard({ skill: makeSkill(), favorited: false })
    const title = wrapper.find('.skill-title')
    expect(title.exists()).toBe(true)
    expect(title.element.tagName).toBe('A')
    expect(title.attributes('href')).toBe('/skills/alice/demo')
    expect(title.find('.fav-btn').exists()).toBe(false)
    expect(wrapper.find('.fav-btn').element.closest('a')).toBeNull()

    await title.trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.fullPath).toBe('/skills/alice/demo')
    expect(wrapper.emitted('toggle-fav')).toBeUndefined()
  })

  it('favRev 自增而受控 favorited 未变（请求失败）时复位乐观翻转态', async () => {
    const first = await mountCard({ skill: makeSkill(), favorited: false, favRev: 0 })
    await first.wrapper.find('.fav-btn').trigger('click')
    expect(first.wrapper.find('.fav-btn').attributes('aria-label')).toBe('取消收藏')
    await first.wrapper.setProps({ favRev: 1 })
    expect(first.wrapper.find('.fav-btn').attributes('aria-label')).toBe('收藏')
    expect(first.wrapper.find('.fav-btn').text()).toBe('♡')

    const second = await mountCard({ skill: makeSkill(), favorited: true, favRev: 0 })
    await second.wrapper.find('.fav-btn').trigger('click')
    expect(second.wrapper.find('.fav-btn').attributes('aria-label')).toBe('收藏')
    await second.wrapper.setProps({ favRev: 1 })
    expect(second.wrapper.find('.fav-btn').attributes('aria-label')).toBe('取消收藏')
    expect(second.wrapper.find('.fav-btn').text()).toBe('♥')
  })

  it('收藏按钮独立于详情跳转：点击收藏不导航、emit toggle-fav 并翻转状态', async () => {
    const { wrapper, router } = await mountCard({ skill: makeSkill(), favorited: false })
    const fav = wrapper.find('.fav-btn')
    expect(fav.attributes('aria-label')).toBe('收藏')
    await fav.trigger('click')
    await flushPromises()

    expect(wrapper.emitted('toggle-fav')).toHaveLength(1)
    expect(wrapper.emitted('toggle-fav')![0][0]).toMatchObject({ id: 7 })
    expect(router.currentRoute.value.fullPath).not.toBe('/skills/alice/demo')
    expect(wrapper.find('.fav-btn').attributes('aria-label')).toBe('取消收藏')
    expect(wrapper.find('.fav-btn').text()).toBe('♥')
  })

  it('受控 favorited 更新同步展示态；点击卡片主体仍进入详情', async () => {
    const { wrapper, router } = await mountCard({ skill: makeSkill(), favorited: true })
    expect(wrapper.find('.fav-btn').attributes('aria-label')).toBe('取消收藏')
    await wrapper.setProps({ favorited: false })
    expect(wrapper.find('.fav-btn').attributes('aria-label')).toBe('收藏')

    await wrapper.find('.skill-desc').trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.fullPath).toBe('/skills/alice/demo')
  })
})
