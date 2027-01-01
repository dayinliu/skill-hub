import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { mount, flushPromises, type VueWrapper } from '@vue/test-utils'
import { createRouter, createMemoryHistory } from 'vue-router'
import { createPinia, setActivePinia } from 'pinia'
import ElementPlus, { ElMessage, ElMessageBox, ElPagination } from 'element-plus'
import * as Icons from '@element-plus/icons-vue'
import Admin from '@/views/Admin.vue'
import { useAuthStore } from '@/stores/auth'

const adminMock = vi.hoisted(() => ({
  getAdminStats: vi.fn(),
  listAdminUsersPaged: vi.fn(),
  listAdminSkillsPaged: vi.fn(),
  setUserRole: vi.fn(),
  setUserStatus: vi.fn(),
  resetUserPassword: vi.fn(),
  deleteUser: vi.fn(),
  setSkillVisibility: vi.fn(),
  deleteSkillAsAdmin: vi.fn()
}))

vi.mock('@/api/admin', () => adminMock)

function userRow(id: number, name: string) {
  return { id, username: name, role: 'user', disabled: false, created_at: '2026-01-01T00:00:00Z', skill_count: 1, download_count: 3 }
}
function skillRow(id: number, name: string, visibility = 'public') {
  return {
    id,
    owner: 'ownerx',
    name,
    display_name: name,
    description: `desc ${name}`,
    visibility,
    download_count: 5,
    version_count: 1,
    created_at: '2026-01-01T00:00:00Z',
    updated_at: '2026-01-01T00:00:00Z'
  }
}

describe('Admin 后台概览与独立分页筛选', () => {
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
    adminMock.getAdminStats.mockResolvedValue({ users: 12, admins: 2, disabled_users: 1, skills: 9, public_skills: 8, private_skills: 1, versions: 20, downloads: 100, disk_bytes: 2048 })
    adminMock.listAdminUsersPaged.mockImplementation(({ page }: { page: number }) =>
      Promise.resolve({ items: [userRow(page * 10, `u${page}-target`)], total: 25, page, size: 10 })
    )
    adminMock.listAdminSkillsPaged.mockImplementation(({ page }: { page: number }) =>
      Promise.resolve({ items: [skillRow(page * 10, `skill-p${page}`)], total: 25, page, size: 10 })
    )
    vi.spyOn(ElMessage, 'success').mockImplementation(() => ({}) as never)
  })
  afterEach(() => {
    wrapper?.unmount()
    wrapper = undefined
    vi.restoreAllMocks()
  })

  async function mountAdmin() {
    const pinia = createPinia()
    setActivePinia(pinia)
    const auth = useAuthStore()
    auth.checked = true
    auth.user = { id: 1, username: 'admin', role: 'admin' }
    const router = createRouter({
      history: createMemoryHistory(),
      routes: [{ path: '/admin', component: Admin }, { path: '/skills/:owner/:name', component: { template: '<div />' } }]
    })
    await router.push('/admin')
    await router.isReady()
    wrapper = mount(Admin, { global: { plugins: [router, pinia, ElementPlus], components: { ...Icons } } })
    await flushPromises()
    return wrapper
  }

  async function clickTab(text: string) {
    await wrapper!.findAll('.el-tabs__item').find((t) => t.text().includes(text))!.trigger('click')
    await flushPromises()
  }

  async function changeTabPage(tab: 'users' | 'skills', page: number) {
    const placeholder = tab === 'users' ? '按用户名筛选' : '按名称 / 所有者筛选'
    const inputEl = wrapper!.find(`input[placeholder="${placeholder}"]`).element
    const paneEl = inputEl.closest('.el-tab-pane')
    const pager = wrapper!.findAllComponents(ElPagination).find((p) => p.element.closest('.el-tab-pane') === paneEl)!
    pager.vm.$emit('current-change', page)
    await flushPromises()
  }

  it('概览展示用户/技能/版本/下载统计卡', async () => {
    await mountAdmin()
    expect(adminMock.getAdminStats).toHaveBeenCalledTimes(1)
    const cards = wrapper!.findAll('.stat-card').map((c) => c.text())
    expect(cards[0]).toContain('12')
    expect(cards[1]).toContain('9')
    expect(cards[2]).toContain('20')
    expect(cards[3]).toContain('100')
  })

  it('用户分页、筛选回第一页与技能 tab 分页筛选相互独立', async () => {
    await mountAdmin()
    await clickTab('用户')
    expect(adminMock.listAdminUsersPaged).toHaveBeenCalledWith({ q: undefined, page: 1, size: 10 })

    await changeTabPage('users', 2)
    expect(adminMock.listAdminUsersPaged).toHaveBeenLastCalledWith({ q: undefined, page: 2, size: 10 })
    expect(wrapper!.text()).toContain('u2-target')

    await clickTab('技能')
    expect(adminMock.listAdminSkillsPaged).toHaveBeenCalledWith({ q: undefined, visibility: undefined, page: 1, size: 10 })
    await changeTabPage('skills', 2)
    expect(adminMock.listAdminSkillsPaged).toHaveBeenLastCalledWith({ q: undefined, visibility: undefined, page: 2, size: 10 })

    // 回到用户 tab：用户页码仍是 2（未被技能分页或加载重置）
    await clickTab('用户')
    await wrapper!.find('.page-head button').trigger('click')
    await flushPromises()
    expect(adminMock.listAdminUsersPaged).toHaveBeenLastCalledWith({ q: undefined, page: 2, size: 10 })

    // 用户筛选后用户页码回 1，且不影响技能 tab 的 page=2
    const userInput = wrapper!.find('input[placeholder="按用户名筛选"]')
    await userInput.setValue('needle')
    await userInput.trigger('keyup.enter')
    await flushPromises()
    expect(adminMock.listAdminUsersPaged).toHaveBeenLastCalledWith({ q: 'needle', page: 1, size: 10 })

    await clickTab('技能')
    await wrapper!.find('.page-head button').trigger('click')
    await flushPromises()
    expect(adminMock.listAdminSkillsPaged).toHaveBeenLastCalledWith({ q: undefined, visibility: undefined, page: 2, size: 10 })
  })

  it('危险操作确认框显示目标用户名与 owner/name，取消时不调用接口', async () => {
    const confirmSpy = vi.spyOn(ElMessageBox, 'confirm').mockRejectedValue('cancel')
    await mountAdmin()
    await clickTab('用户')
    const row = wrapper!.findAll('.el-table__row').find((r) => r.text().includes('u1-target'))!
    const disableBtn = row.findAll('button').find((b) => b.text() === '禁用')!
    await disableBtn.trigger('click')
    await flushPromises()
    expect(confirmSpy).toHaveBeenCalledTimes(1)
    expect(String(confirmSpy.mock.calls[0][0])).toContain('u1-target')
    expect(adminMock.setUserStatus).not.toHaveBeenCalled()

    await clickTab('技能')
    const srow = wrapper!.findAll('.el-table__row').find((r) => r.text().includes('skill-p1'))!
    const delBtn = srow.findAll('button').find((b) => b.text() === '下架')!
    await delBtn.trigger('click')
    await flushPromises()
    expect(confirmSpy).toHaveBeenCalledTimes(2)
    expect(String(confirmSpy.mock.calls[1][0])).toContain('ownerx/skill-p1')
    expect(adminMock.deleteSkillAsAdmin).not.toHaveBeenCalled()
  })
})
