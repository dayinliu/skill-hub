import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { mount, flushPromises, type VueWrapper } from '@vue/test-utils'
import { createRouter, createMemoryHistory } from 'vue-router'
import ElementPlus from 'element-plus'
import * as Icons from '@element-plus/icons-vue'
import MySkills from '@/views/MySkills.vue'
import Tokens from '@/views/Tokens.vue'
import type { Skill } from '@/api/skills'

const skillsMock = vi.hoisted(() => ({
  mySkills: vi.fn(),
  deleteSkill: vi.fn(),
  listTokens: vi.fn(),
  createToken: vi.fn(),
  deleteToken: vi.fn()
}))

vi.mock('@/api/skills', () => skillsMock)

const sampleSkill: Skill = {
  id: 1,
  owner: 'alice',
  name: 'one-skill',
  display_name: '我的技能1',
  description: 'desc',
  category: 'dev',
  tags: [],
  visibility: 'public',
  latest_version: '1.0.0',
  download_count: 3,
  version_count: 1,
  created_at: '2026-01-01T00:00:00Z',
  updated_at: '2026-01-02T00:00:00Z'
}

async function mountView(comp: object) {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/my', component: MySkills },
      { path: '/tokens', component: Tokens },
      { path: '/upload', component: { template: '<div />' } },
      { path: '/skills/:owner/:name', component: { template: '<div />' } }
    ]
  })
  await router.push(comp === MySkills ? '/my' : '/tokens')
  await router.isReady()
  const wrapper = mount(comp, {
    global: { plugins: [router, ElementPlus], components: { ...Icons } }
  })
  await flushPromises()
  return wrapper
}

describe('MySkills / Tokens 空态不双渲染（el-table 与 el-empty 互斥）', () => {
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
  })

  afterEach(() => {
    wrapper?.unmount()
    wrapper = undefined
  })

  it('MySkills 空数组与 items:null 时仅渲染 1 个 el-empty、不渲染 el-table 空行', async () => {
    skillsMock.mySkills.mockResolvedValueOnce({ items: [], total: 0, page: 1, size: 10 })
    wrapper = await mountView(MySkills)
    expect(wrapper.find('.el-table').exists()).toBe(false)
    expect(wrapper.findAll('.el-empty')).toHaveLength(1)
    expect(wrapper.text()).toContain('还没有发布过技能')
    wrapper.unmount()

    skillsMock.mySkills.mockResolvedValueOnce({ items: null, total: 0, page: 1, size: 10 })
    wrapper = await mountView(MySkills)
    expect(wrapper.find('.el-table').exists()).toBe(false)
    expect(wrapper.findAll('.el-empty')).toHaveLength(1)
  })

  it('MySkills 有数据时仅渲染表格、不渲染 el-empty', async () => {
    skillsMock.mySkills.mockResolvedValue({ items: [sampleSkill], total: 1, page: 1, size: 10 })
    wrapper = await mountView(MySkills)
    expect(wrapper.find('.el-table').exists()).toBe(true)
    expect(wrapper.find('.el-empty').exists()).toBe(false)
  })

  it('Tokens 空列表时仅渲染 1 个 el-empty、不渲染 el-table；有数据时反向互斥', async () => {
    skillsMock.listTokens.mockResolvedValueOnce([])
    wrapper = await mountView(Tokens)
    expect(wrapper.find('.el-table').exists()).toBe(false)
    expect(wrapper.findAll('.el-empty')).toHaveLength(1)
    expect(wrapper.text()).toContain('还没有访问令牌')
    wrapper.unmount()

    skillsMock.listTokens.mockResolvedValueOnce([
      { id: 1, name: 'ci-token', created_at: '2026-01-01T00:00:00Z', last_used_at: null }
    ])
    wrapper = await mountView(Tokens)
    expect(wrapper.find('.el-table').exists()).toBe(true)
    expect(wrapper.find('.el-empty').exists()).toBe(false)
  })
})
