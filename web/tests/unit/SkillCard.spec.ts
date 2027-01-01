import { beforeEach, describe, expect, it } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { createRouter, createMemoryHistory } from 'vue-router'
import ElementPlus from 'element-plus'
import * as Icons from '@element-plus/icons-vue'
import SkillCard from '@/components/SkillCard.vue'
import type { Skill } from '@/api/skills'

function makeSkill(overrides: Partial<Skill> = {}): Skill {
  return {
    id: 1,
    owner: 'alice',
    name: 'demo-skill',
    display_name: '示例技能',
    description: '这是一个示例技能的简介',
    category: 'cli',
    category_slug: 'cli',
    tags: ['vue', 'tools'],
    visibility: 'public',
    latest_version: '1.2.3',
    download_count: 42,
    version_count: 3,
    created_at: '2024-01-01T00:00:00Z',
    updated_at: '2024-06-01T08:30:00Z',
    ...overrides
  }
}

function mountCard(skill: Skill) {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/', component: { template: '<div />' } },
      { path: '/skills/:owner/:name', component: { template: '<div />' } }
    ]
  })
  const wrapper = mount(SkillCard, {
    props: { skill },
    global: { plugins: [router, ElementPlus], components: { ...Icons } }
  })
  return { wrapper, router }
}

beforeEach(() => {
  // jsdom 缺少 ResizeObserver，Element Plus 部分组件需要
  if (!(globalThis as Record<string, unknown>).ResizeObserver) {
    class RO {
      observe() {}
      unobserve() {}
      disconnect() {}
    }
    ;(globalThis as unknown as { ResizeObserver: unknown }).ResizeObserver = RO
  }
})

describe('SkillCard 组件', () => {
  it('渲染显示名 / owner/name / 简介 / 版本徽标', () => {
    const { wrapper } = mountCard(makeSkill())
    expect(wrapper.find('.skill-title').text()).toBe('示例技能')
    expect(wrapper.find('.skill-meta').text()).toBe('alice / demo-skill')
    expect(wrapper.find('.skill-desc').text()).toBe('这是一个示例技能的简介')
    expect(wrapper.text()).toContain('v1.2.3')
  })

  it('display_name 为空时回退到 name；description 为空时显示占位文案', () => {
    const { wrapper } = mountCard(makeSkill({ display_name: '', description: '' }))
    expect(wrapper.find('.skill-title').text()).toBe('demo-skill')
    expect(wrapper.find('.skill-desc').text()).toBe('（无简介）')
  })

  it('渲染标签列表', () => {
    const { wrapper } = mountCard(makeSkill({ tags: ['a', 'b', 'c'] }))
    const tagTexts = wrapper.findAll('.skill-tags .el-tag').map((t) => t.text())
    expect(tagTexts).toEqual(['a', 'b', 'c'])
  })

  it('无标签时不渲染标签区', () => {
    const { wrapper } = mountCard(makeSkill({ tags: [] }))
    expect(wrapper.find('.skill-tags').exists()).toBe(false)
  })

  it('渲染下载次数与版本数', () => {
    const { wrapper } = mountCard(makeSkill({ download_count: 7, version_count: 2 }))
    expect(wrapper.find('.card-foot').text()).toContain('7')
    expect(wrapper.find('.card-foot').text()).toContain('2 个版本')
  })

  it('无 latest_version 时不渲染版本徽标', () => {
    const { wrapper } = mountCard(makeSkill({ latest_version: '', tags: [] }))
    expect(wrapper.findAll('.el-tag').length).toBe(0)
  })

  it('更新时间列渲染非空文本', () => {
    const { wrapper } = mountCard(makeSkill())
    expect(wrapper.find('.update-time').text()).not.toBe('')
  })

  it('点击卡片跳转到 /skills/{owner}/{name}', async () => {
    const { wrapper, router } = mountCard(makeSkill())
    await wrapper.find('.skill-card').trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.fullPath).toBe('/skills/alice/demo-skill')
  })
})
