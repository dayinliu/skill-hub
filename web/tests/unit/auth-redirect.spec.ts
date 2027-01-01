import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { mount, flushPromises, type VueWrapper } from '@vue/test-utils'
import { createRouter, createMemoryHistory } from 'vue-router'
import { createPinia, setActivePinia } from 'pinia'
import ElementPlus, { ElMessage } from 'element-plus'
import Login from '@/views/Login.vue'
import Register from '@/views/Register.vue'

const clientMock = vi.hoisted(() => ({
  post: vi.fn(),
  get: vi.fn()
}))

vi.mock('@/api/client', () => ({ default: clientMock }))

async function submitAuthWithRedirect(kind: 'login' | 'register', redirect: unknown): Promise<string> {
  const pinia = createPinia()
  setActivePinia(pinia)
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/', component: { template: '<div>home</div>' } },
      { path: '/login', component: Login },
      { path: '/register', component: Register },
      { path: '/account', component: { template: '<div>account</div>' } }
    ]
  })
  await router.push({ path: kind === 'login' ? '/login' : '/register', query: { redirect: redirect as string } })
  await router.isReady()
  const wrapper: VueWrapper = mount(kind === 'login' ? Login : Register, {
    global: { plugins: [router, pinia, ElementPlus] }
  })
  await flushPromises()

  const inputs = wrapper.findAll('.el-form input')
  await inputs[0].setValue('tester01')
  await inputs[1].setValue('Passw0rd123')
  if (kind === 'register') await inputs[2].setValue('Passw0rd123')

  const label = kind === 'login' ? '登录' : '注册'
  const btn = wrapper.findAll('.el-form button').find((b) => b.text().includes(label))!
  await btn.trigger('click')
  await vi.waitFor(() => expect(clientMock.post).toHaveBeenCalledTimes(1))
  await flushPromises()
  await flushPromises()
  await flushPromises()
  const fullPath = router.currentRoute.value.fullPath
  wrapper.unmount()
  return fullPath
}

describe('Login/Register internalRedirect 安全白名单（拒绝反斜杠与认证循环页）', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    localStorage.clear()
    clientMock.post.mockResolvedValue({ data: { id: 1, username: 'tester01', role: 'user' } })
    vi.spyOn(ElMessage, 'success').mockImplementation(() => ({}) as never)
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  const badRedirects = [
    '/\\evil.example.com',
    '/\\evil.example.com/phish',
    '/foo\\bar',
    '/login',
    '/login?redirect=/account',
    '/register',
    '/register?redirect=/account',
    '//evil.example.com',
    'https://evil.example.com',
    'javascript:alert(1)'
  ]

  for (const bad of badRedirects) {
    it(`登录拒绝危险 redirect ${JSON.stringify(bad)} → 回落首页 /`, async () => {
      const fullPath = await submitAuthWithRedirect('login', bad)
      expect(fullPath).toBe('/')
    })

    it(`注册拒绝危险 redirect ${JSON.stringify(bad)} → 回落首页 /`, async () => {
      const fullPath = await submitAuthWithRedirect('register', bad)
      expect(fullPath).toBe('/')
    })
  }

  it('登录/注册接受正常站内路径 /account?from=auth（正向守卫）', async () => {
    expect(await submitAuthWithRedirect('login', '/account?from=auth')).toBe('/account?from=auth')
    expect(await submitAuthWithRedirect('register', '/account?from=auth')).toBe('/account?from=auth')
  })
})
