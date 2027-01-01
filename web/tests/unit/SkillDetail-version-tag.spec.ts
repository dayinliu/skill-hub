import { beforeEach, describe, expect, it, vi } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { createRouter, createMemoryHistory } from 'vue-router'
import { createPinia, setActivePinia } from 'pinia'
import ElementPlus from 'element-plus'
import * as Icons from '@element-plus/icons-vue'
import { useAuthStore } from '@/stores/auth'
import SkillDetail from '@/views/SkillDetail.vue'
import type { Skill, SkillVersion } from '@/api/skills'

// SkillDetail 用到 @/api/skills 的全部函数，统一 mock（参照 api-skills.spec.ts 的 hoisted 写法）
const skillsMock = vi.hoisted(() => ({
  getSkill: vi.fn(),
  getVersions: vi.fn(),
  getFiles: vi.fn(),
  getRaw: vi.fn(),
  getStats: vi.fn(),
  downloadUrl: vi.fn(),
  rollbackVersion: vi.fn()
}))

vi.mock('@/api/skills', () => skillsMock)

// MarkdownView/CommandBox/FileTree 与版本列标签无关，mock 成空渲染组件，
// 避免引入 markdown-it/dompurify 等无关依赖
vi.mock('@/components/MarkdownView.vue', () => ({
  default: { name: 'MarkdownView', render: () => null }
}))
vi.mock('@/components/CommandBox.vue', () => ({
  default: { name: 'CommandBox', render: () => null }
}))
vi.mock('@/components/FileTree.vue', () => ({
  default: { name: 'FileTree', render: () => null }
}))

function makeSkill(overrides: Partial<Skill> = {}): Skill {
  return {
    id: 1,
    owner: 'alice',
    name: 'demo-skill',
    display_name: '示例技能',
    description: '详情页版本历史回滚标签测试',
    category: 'cli',
    category_slug: 'cli',
    tags: [],
    visibility: 'public',
    latest_version: '1.1.0',
    download_count: 0,
    version_count: 2,
    created_at: '2024-01-01T00:00:00Z',
    updated_at: '2024-06-01T00:00:00Z',
    ...overrides
  }
}

function makeVersion(overrides: Partial<SkillVersion> = {}): SkillVersion {
  return {
    id: 1,
    version: '1.0.0',
    changelog: '首个版本',
    size_bytes: 1024,
    sha256: 'a'.repeat(64),
    flags: [],
    is_rollback_of: null,
    rollback_of_version: null,
    created_at: '2024-01-01T00:00:00Z',
    ...overrides
  }
}

/** 挂载 SkillDetail 并切换到「版本历史」tab，返回 wrapper */
async function mountDetail(
  versions: SkillVersion[],
  skillOverrides: Partial<Skill> = {}
) {
  skillsMock.getSkill.mockResolvedValue(makeSkill(skillOverrides))
  skillsMock.getVersions.mockResolvedValue(versions)
  skillsMock.getStats.mockResolvedValue({ total: 0, last30: [], by_version: [] })
  skillsMock.getFiles.mockResolvedValue([])
  skillsMock.getRaw.mockResolvedValue('')
  skillsMock.downloadUrl.mockImplementation(
    (_o: string, _n: string, format: string, version?: string) =>
      `/api/v1/skills/o/n/download?format=${format}${version ? `&version=${version}` : ''}`
  )
  skillsMock.rollbackVersion.mockResolvedValue({ version: '9.9.9' })

  const pinia = createPinia()
  setActivePinia(pinia)
  // 以作者身份进入详情页（isAuthor = true），覆盖真实使用场景
  useAuthStore().user = { id: 1, username: 'alice', role: 'user' }

  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/', component: { template: '<div />' } },
      { path: '/skills/:owner/:name', name: 'skill-detail', component: { template: '<div />' } }
    ]
  })
  await router.push('/skills/alice/demo-skill')
  await router.isReady()

  const wrapper = mount(SkillDetail, {
    global: {
      plugins: [router, pinia, ElementPlus],
      components: { ...Icons }
    }
  })
  await flushPromises()

  // 点「版本历史 (N)」tab，与真实用户操作一致
  const tab = wrapper.findAll('.el-tabs__item').find((t) => t.text().includes('版本历史'))
  expect(tab, '应存在「版本历史」tab').toBeTruthy()
  await tab!.trigger('click')
  await flushPromises()

  return wrapper
}

beforeEach(() => {
  vi.clearAllMocks()
  // jsdom 缺少 ResizeObserver，Element Plus 表格/页签需要（照抄 SkillCard.spec.ts 的做法）
  if (!(globalThis as Record<string, unknown>).ResizeObserver) {
    class RO {
      observe() {}
      unobserve() {}
      disconnect() {}
    }
    ;(globalThis as unknown as { ResizeObserver: unknown }).ResizeObserver = RO
  }
})

describe('SkillDetail 版本历史回滚标签', () => {
  it('rollback_of_version 有值 → 显示警告色标签「回滚至 v1.0.0」，不出现裸 ID 文案', async () => {
    const wrapper = await mountDetail(
      [
        makeVersion({
          id: 2,
          version: '1.1.0',
          changelog: 'rollback → v1.0.0',
          is_rollback_of: 1,
          rollback_of_version: '1.0.0'
        }),
        makeVersion({ id: 1, version: '1.0.0', changelog: '首个版本' })
      ],
      { latest_version: '1.1.0' }
    )

    expect(wrapper.find('.detail-tabs').text()).toContain('版本历史 (2)')

    const tag = wrapper
      .findAll('.el-table .el-tag')
      .find((t) => t.text().startsWith('回滚至'))
    expect(tag, '应存在「回滚至 v1.0.0」标签').toBeTruthy()
    expect(tag!.text()).toBe('回滚至 v1.0.0')
    expect(tag!.classes(), '回滚标签应为警告色').toContain('el-tag--warning')

    // 不应再出现「回滚自」+ 内部数据库 ID 的旧文案
    expect(wrapper.text()).not.toContain('回滚自')
  })

  it('只有 is_rollback_of（无法解析出版本号的兜底）→ 显示「回滚版本」，且不出现「回滚自」', async () => {
    const wrapper = await mountDetail(
      [
        makeVersion({ id: 2, version: '1.1.0', changelog: '回滚产生', is_rollback_of: 999 }),
        makeVersion({ id: 1, version: '1.0.0', changelog: '首个版本' })
      ],
      { latest_version: '1.1.0' }
    )

    const tag = wrapper.findAll('.el-table .el-tag').find((t) => t.text() === '回滚版本')
    expect(tag, '应存在兜底标签「回滚版本」').toBeTruthy()
    expect(tag!.classes()).toContain('el-tag--warning')
    // 兜底场景不应显示「回滚至 v...」（没有可解析的版本号）
    expect(wrapper.findAll('.el-table .el-tag').map((t) => t.text())).not.toContain(
      '回滚至 v'
    )
    // 整个页面不允许出现旧文案「回滚自」
    expect(wrapper.text()).not.toContain('回滚自')
  })

  it('普通版本 → 只显示版本号标签，无任何回滚标签', async () => {
    const wrapper = await mountDetail(
      [makeVersion({ id: 1, version: '1.0.0', changelog: '首个版本' })],
      { latest_version: '1.0.0', version_count: 1 }
    )

    const tagTexts = wrapper.findAll('.el-table .el-tag').map((t) => t.text())
    expect(tagTexts).toEqual(['v1.0.0'])
    expect(wrapper.text()).not.toContain('回滚至')
    expect(wrapper.text()).not.toContain('回滚版本')
    expect(wrapper.text()).not.toContain('回滚自')
  })

  it('混合列表：解析成功 / 仅裸 ID / 普通版本三种行的标签互不串行', async () => {
    const wrapper = await mountDetail(
      [
        makeVersion({
          id: 3,
          version: '1.2.0',
          changelog: 'rollback → v1.0.0',
          is_rollback_of: 1,
          rollback_of_version: '1.0.0'
        }),
        makeVersion({ id: 2, version: '1.1.0', changelog: 'rollback 产生', is_rollback_of: 13 }),
        makeVersion({ id: 1, version: '1.0.0', changelog: '首个版本' })
      ],
      { latest_version: '1.2.0', version_count: 3 }
    )

    const rows = wrapper.findAll('.el-table__row')
    expect(rows).toHaveLength(3)
    // 最新行：回滚目标版本号可解析 → 「回滚至 v1.0.0」
    expect(rows[0].findAll('.el-tag').map((t) => t.text())).toEqual(['v1.2.0', '回滚至 v1.0.0'])
    // 仅裸 ID 的行 → 兜底「回滚版本」
    expect(rows[1].findAll('.el-tag').map((t) => t.text())).toEqual(['v1.1.0', '回滚版本'])
    // 普通行 → 仅版本号标签
    expect(rows[2].findAll('.el-tag').map((t) => t.text())).toEqual(['v1.0.0'])

    expect(wrapper.text()).not.toContain('回滚自')
  })
})
