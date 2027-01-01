import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { mount, flushPromises, type VueWrapper } from '@vue/test-utils'
import { createRouter, createMemoryHistory } from 'vue-router'
import { createPinia, setActivePinia } from 'pinia'
import ElementPlus, { ElMessage } from 'element-plus'
import * as Icons from '@element-plus/icons-vue'
import Account from '@/views/Account.vue'
import ChangePasswordDialog from '@/components/ChangePasswordDialog.vue'
import { useAuthStore } from '@/stores/auth'

vi.mock('@/views/MySkills.vue', () => ({ default: { template: '<div class="stub-my-skills">发布列表区</div>' } }))
vi.mock('@/views/Tokens.vue', () => ({ default: { template: '<div class="stub-tokens">令牌列表区</div>' } }))
vi.mock('@/components/FavoritesPanel.vue', () => ({ default: { template: '<div class="stub-favs">收藏列表区</div>' } }))

const pwdMock = vi.hoisted(() => ({
  changePassword: vi.fn(),
  logout: vi.fn()
}))

describe('Account 个人中心整合（发布/收藏/令牌/改密）', () => {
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

  async function mountAccount() {
    const pinia = createPinia()
    setActivePinia(pinia)
    const router = createRouter({
      history: createMemoryHistory(),
      routes: [{ path: '/account', component: Account }, { path: '/login', component: { template: '<div />' } }]
    })
    await router.push('/account')
    await router.isReady()
    wrapper = mount(Account, { global: { plugins: [router, pinia, ElementPlus], components: { ...Icons } } })
    await flushPromises()
    return { wrapper: wrapper!, router }
  }

  it('四个分区标签齐全，切换后分别挂载对应面板', async () => {
    const m = await mountAccount()
    const labels = m.wrapper.findAll('.account-tabs > .el-tabs .el-tabs__item, .el-tabs__item').map((t) => t.text())
    for (const label of ['我的发布', '我的收藏', '访问令牌', '修改密码']) {
      expect(labels).toContain(label)
    }
    expect(m.wrapper.find('.stub-my-skills').exists()).toBe(true)

    await m.wrapper.findAll('.el-tabs__item').find((t) => t.text() === '修改密码')!.trigger('click')
    await flushPromises()
    expect(m.wrapper.text()).toContain('修改密码后所有登录状态')
    await m.wrapper.find('.pwd-block button').trigger('click')
    await flushPromises()
    const dlg = m.wrapper.find('.el-overlay')
    expect(dlg.exists()).toBe(true)
    expect(m.wrapper.text()).toContain('修改成功后所有登录状态都会失效')

    await m.wrapper.findAll('.el-tabs__item').find((t) => t.text() === '我的收藏')!.trigger('click')
    await flushPromises()
    expect(m.wrapper.find('.stub-favs').exists()).toBe(true)
  })

  it('ChangePasswordDialog 修改失败（原密码错误等后端拒绝）时不登出、不跳登录页', async () => {
    pwdMock.changePassword.mockRejectedValue(new Error('原密码错误'))
    pwdMock.logout.mockResolvedValue(undefined)
    const pinia = createPinia()
    setActivePinia(pinia)
    const auth = useAuthStore()
    auth.user = { id: 1, username: 'u', role: 'user' }
    auth.changePassword = pwdMock.changePassword
    auth.logout = pwdMock.logout
    const router = createRouter({
      history: createMemoryHistory(),
      routes: [{ path: '/', component: { template: '<div />' } }, { path: '/login', component: { template: '<div />' } }]
    })
    await router.push('/')
    await router.isReady()
    wrapper = mount(ChangePasswordDialog, {
      props: { modelValue: true },
      global: { plugins: [router, pinia, ElementPlus], components: { ...Icons } }
    })
    await flushPromises()
    const inputs = wrapper.findAll('.el-dialog input')
    await inputs[0].setValue('WrongOld123')
    await inputs[1].setValue('NewPass123')
    await inputs[2].setValue('NewPass123')
    await wrapper.findAll('button').find((b) => b.text() === '确认修改')!.trigger('click')
    await flushPromises()
    expect(pwdMock.changePassword).toHaveBeenCalledWith('WrongOld123', 'NewPass123')
    expect(pwdMock.logout).not.toHaveBeenCalled()
    expect(router.currentRoute.value.fullPath).toBe('/')
  })

  it('ChangePasswordDialog 成功后登出并跳登录页', async () => {
    pwdMock.changePassword.mockResolvedValue(undefined)
    pwdMock.logout.mockResolvedValue(undefined)
    const pinia = createPinia()
    setActivePinia(pinia)
    const auth = useAuthStore()
    auth.user = { id: 1, username: 'u', role: 'user' }
    auth.changePassword = pwdMock.changePassword
    auth.logout = pwdMock.logout
    const router = createRouter({
      history: createMemoryHistory(),
      routes: [{ path: '/', component: { template: '<div />' } }, { path: '/login', component: { template: '<div />' } }]
    })
    await router.push('/')
    await router.isReady()
    wrapper = mount(ChangePasswordDialog, {
      props: { modelValue: true },
      global: { plugins: [router, pinia, ElementPlus], components: { ...Icons } }
    })
    await flushPromises()
    const inputs = wrapper.findAll('.el-dialog input')
    await inputs[0].setValue('OldPass123')
    await inputs[1].setValue('NewPass123')
    await inputs[2].setValue('NewPass123')
    await wrapper.findAll('button').find((b) => b.text() === '确认修改')!.trigger('click')
    await flushPromises()
    expect(pwdMock.changePassword).toHaveBeenCalledWith('OldPass123', 'NewPass123')
    expect(pwdMock.logout).toHaveBeenCalledTimes(1)
    expect(router.currentRoute.value.fullPath).toBe('/login')
  })
})
