import { beforeEach, describe, expect, it, vi } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { createRouter, createMemoryHistory } from 'vue-router'
import { createPinia, setActivePinia } from 'pinia'
import ElementPlus from 'element-plus'
import * as Icons from '@element-plus/icons-vue'
import App from '@/App.vue'
import { useAuthStore } from '@/stores/auth'

const clientMock = vi.hoisted(() => ({
  get: vi.fn(),
  post: vi.fn()
}))

vi.mock('@/api/client', () => ({ default: clientMock }))

describe('App 全局壳：页脚 Git 使用 window.location.origin、logo 键盘可访问', () => {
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

  it('页脚全库 Git 克隆命令为 git clone ${window.location.origin}/git/hub.git', async () => {
    const pinia = createPinia()
    setActivePinia(pinia)
    const auth = useAuthStore()
    auth.checked = true
    const router = createRouter({
      history: createMemoryHistory(),
      routes: [
        { path: '/', name: 'home', component: { template: '<div />' } },
        { path: '/rankings', name: 'rankings', component: { template: '<div />' } },
        { path: '/favorites', name: 'favorites', component: { template: '<div />' } },
        { path: '/upload', name: 'upload', component: { template: '<div />' } }
      ]
    })
    await router.push('/rankings')
    await router.isReady()
    const wrapper = mount(App, {
      global: { plugins: [router, pinia, ElementPlus], components: { ...Icons } }
    })
    await flushPromises()
    expect(wrapper.find('.footer-cmd .command-text').text()).toBe(
      `git clone ${window.location.origin}/git/hub.git`
    )
  })

  it('顶栏 .logo 具备 role=link/tabindex=0 且键盘 Enter 回首页', async () => {
    const pinia = createPinia()
    setActivePinia(pinia)
    const auth = useAuthStore()
    auth.checked = true
    const router = createRouter({
      history: createMemoryHistory(),
      routes: [
        { path: '/', name: 'home', component: { template: '<div />' } },
        { path: '/rankings', name: 'rankings', component: { template: '<div />' } },
        { path: '/favorites', name: 'favorites', component: { template: '<div />' } },
        { path: '/upload', name: 'upload', component: { template: '<div />' } }
      ]
    })
    await router.push('/rankings')
    await router.isReady()
    const wrapper = mount(App, {
      global: { plugins: [router, pinia, ElementPlus], components: { ...Icons } }
    })
    await flushPromises()
    const logo = wrapper.find('.logo')
    expect(logo.attributes('role')).toBe('link')
    expect(logo.attributes('tabindex')).toBe('0')
    await logo.trigger('keydown.enter')
    await flushPromises()
    expect(router.currentRoute.value.fullPath).toBe('/')
  })
})
