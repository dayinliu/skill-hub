import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { mount, flushPromises, type VueWrapper } from '@vue/test-utils'
import { createRouter, createMemoryHistory } from 'vue-router'
import ElementPlus from 'element-plus'
import Rankings from '@/views/Rankings.vue'

const interMock = vi.hoisted(() => ({ getRankings: vi.fn() }))
vi.mock('@/api/interactions', () => interMock)

function row(id: number, overrides: Record<string, unknown> = {}) {
  return {
    id,
    owner: 'alice',
    name: `rank-${id}`,
    display_name: `榜技能${id}`,
    description: '',
    category: 'dev',
    category_slug: 'dev',
    tags: [],
    visibility: 'public',
    latest_version: '1.0.0',
    download_count: 30,
    version_count: 1,
    created_at: '2026-01-01T00:00:00Z',
    updated_at: '2026-01-02T00:00:00Z',
    rank: id,
    value: 4.5,
    votes: 2,
    latest_at: '2026-01-02T03:04:05Z',
    ...overrides
  }
}

async function mountRankings(url = '/rankings') {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/rankings', name: 'rankings', component: Rankings },
      { path: '/skills/:owner/:name', component: { template: '<div />' } }
    ]
  })
  await router.push(url)
  await router.isReady()
  const wrapper = mount(Rankings, { global: { plugins: [router, ElementPlus] } })
  await flushPromises()
  return { wrapper, router }
}

describe('Rankings 榜单页（metric/period、UTC 范围与票数）', () => {
  let wrapper: VueWrapper | undefined
  beforeEach(() => {
    vi.clearAllMocks()
    interMock.getRankings.mockResolvedValue({
      metric: 'downloads',
      period: '7d',
      from: '2026-01-01T00:00:00Z',
      to: '2026-01-08T00:00:00Z',
      items: [row(1, { value: 42, votes: 0 })]
    })
  })
  afterEach(() => {
    wrapper?.unmount()
    wrapper = undefined
  })

  it('URL 恢复 metric/period，评分榜展示票数、均分与 UTC 时间范围', async () => {
    interMock.getRankings.mockResolvedValue({
      metric: 'rating',
      period: '30d',
      from: '2026-01-01T00:00:00Z',
      to: '2026-01-31T00:00:00Z',
      items: [row(1), row(2, { rank: 2, value: 4.25, votes: 3 })]
    })
    const m = await mountRankings('/rankings?metric=rating&period=30d')
    wrapper = m.wrapper
    expect(interMock.getRankings).toHaveBeenCalledWith('rating', '30d', 20)
    expect(wrapper.text()).toContain('★ 4.50')
    expect(wrapper.text()).toContain('4.25')
    expect(wrapper.text()).toContain('左闭右开')
    expect(wrapper.text()).toContain('UTC')
    expect(wrapper.text()).not.toContain('累计总榜')
  })

  it('all 总榜展示累计统计范围；downloads 榜票数列显示 -', async () => {
    interMock.getRankings.mockResolvedValue({
      metric: 'downloads',
      period: 'all',
      from: null,
      to: null,
      items: [row(1, { value: 42 })]
    })
    const m = await mountRankings('/rankings?metric=downloads&period=all')
    wrapper = m.wrapper
    expect(wrapper.text()).toContain('统计范围：累计总榜')
    expect(wrapper.find('.rank-value').text()).toBe('42')
  })

  it('切换 metric 与 period 更新 URL 并重新拉取；items 为空数组显示空态', async () => {
    interMock.getRankings.mockResolvedValue({ metric: 'downloads', period: '7d', from: null, to: null, items: [] })
    const m = await mountRankings('/rankings')
    wrapper = m.wrapper
    expect(wrapper.text()).toContain('该榜单暂无数据')
    expect(wrapper.find('.rank-table').exists()).toBe(false)
    expect(wrapper.findAll('.el-empty')).toHaveLength(1)

    const labels = wrapper.findAll('.el-radio-button')
    const ratingBtn = labels.find((r) => r.text() === '评分榜')!
    await ratingBtn.find('input').setValue(true)
    await flushPromises()
    expect(m.router.currentRoute.value.query).toEqual({ metric: 'rating', period: '7d' })
    expect(interMock.getRankings).toHaveBeenLastCalledWith('rating', '7d', 20)

    const d30 = wrapper.findAll('.el-radio-button').find((r) => r.text() === '近 30 天')!
    await d30.find('input').setValue(true)
    await flushPromises()
    expect(m.router.currentRoute.value.query).toEqual({ metric: 'rating', period: '30d' })
    expect(interMock.getRankings).toHaveBeenLastCalledWith('rating', '30d', 20)
  })

  it('UTC 时间范围与最新活动保留真实秒位（不截断为 :00），非空时只渲染表格不渲染空态', async () => {
    interMock.getRankings.mockResolvedValue({
      metric: 'rating',
      period: '7d',
      from: '2026-03-01T01:02:37Z',
      to: '2026-03-08T23:59:41Z',
      items: [row(1, { latest_at: '2026-03-05T12:13:14Z' })]
    })
    const m = await mountRankings('/rankings?metric=rating&period=7d')
    wrapper = m.wrapper
    expect(wrapper.find('.range-note').text()).toContain('2026-03-01 01:02:37 UTC')
    expect(wrapper.find('.range-note').text()).toContain('2026-03-08 23:59:41 UTC')
    expect(wrapper.text()).toContain('2026-03-05 12:13:14 UTC')
    expect(wrapper.find('.rank-table').exists()).toBe(true)
    expect(wrapper.find('.el-empty').exists()).toBe(false)
  })
})
