import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

// ----------------------------------------------------------------------------
// client.ts 响应拦截器测试
// 策略说明：本环境（vitest 5.1.2 + vite 8/rolldown）对 node_modules 包的
// vi.mock 工厂不生效（已用探针验证：vi.mock('axios') 不命中，见交付备注），
// 因此改用「真实 client 实例」：从 client.interceptors.response.handlers 中
// 取出注册的 fulfilled/rejected 处理函数直接驱动，element-plus 用 vi.spyOn，
// @/router（源码模块）用 vi.mock 换成可控假路由。
// ----------------------------------------------------------------------------

const routerMock = vi.hoisted(() => ({
  push: vi.fn(),
  currentRoute: { value: { path: '/', fullPath: '/' } }
}))

vi.mock('@/router', () => ({ default: routerMock }))

import client from '@/api/client'
import { ElMessage } from 'element-plus'
import { createPinia, setActivePinia } from 'pinia'
import { useAuthStore } from '@/stores/auth'

interface InterceptorEntry {
  fulfilled?: (resp: unknown) => unknown
  rejected?: (error: unknown) => Promise<never>
}

const registered = (
  client.interceptors as unknown as { response: { handlers: (InterceptorEntry | null)[] } }
).response.handlers.find((h): h is InterceptorEntry => !!h && typeof h.rejected === 'function')

function handlers(): { fulfilled: (resp: unknown) => unknown; rejected: (error: unknown) => Promise<never> } {
  expect(registered, 'client.ts 应已注册响应拦截器').toBeTruthy()
  return { fulfilled: registered!.fulfilled!, rejected: registered!.rejected! }
}

/** 构造 axios 错误对象形态 */
function makeError(
  status: number,
  url: string,
  dataMsg?: string,
  message = `Request failed with status code ${status}`
) {
  return {
    response: { status, data: dataMsg ? { message: dataMsg } : {} },
    config: { url },
    message
  }
}

beforeEach(() => {
  setActivePinia(createPinia())
  routerMock.currentRoute.value = { path: '/', fullPath: '/' }
  routerMock.push.mockClear()
  // 拦截 ElMessage 的真实弹窗（jsdom 下渲染无意义），改为可断言的 spy
  vi.spyOn(ElMessage, 'error').mockImplementation(() => ({}) as never)
  vi.spyOn(ElMessage, 'warning').mockImplementation(() => ({}) as never)
  vi.spyOn(ElMessage, 'success').mockImplementation(() => ({}) as never)
})

afterEach(() => {
  vi.restoreAllMocks()
})

describe('client 实例配置（真实 axios 实例）', () => {
  it('baseURL /api/v1、withCredentials、120s 超时', () => {
    expect(client.defaults.baseURL).toBe('/api/v1')
    expect(client.defaults.withCredentials).toBe(true)
    expect(client.defaults.timeout).toBe(120000)
  })
})

describe('响应拦截器：/auth/me 401 完全静默', () => {
  it('会话探测失败不弹 ElMessage、不跳转登录页，仅向上抛错', async () => {
    const { rejected } = handlers()
    const err = makeError(401, '/auth/me', '未登录')
    await expect(rejected(err)).rejects.toBe(err)
    expect(ElMessage.error).not.toHaveBeenCalled()
    expect(ElMessage.warning).not.toHaveBeenCalled()
    expect(ElMessage.success).not.toHaveBeenCalled()
    expect(routerMock.push).not.toHaveBeenCalled()
  })
})

describe('响应拦截器：/auth/* 其他接口 401 → error 提示', () => {
  it('/auth/login 401 弹 error，文案取 response.data.message，不跳转', async () => {
    const { rejected } = handlers()
    const err = makeError(401, '/auth/login', '用户名或密码错误')
    await expect(rejected(err)).rejects.toBe(err)
    expect(ElMessage.error).toHaveBeenCalledTimes(1)
    expect(ElMessage.error).toHaveBeenCalledWith('用户名或密码错误')
    expect(ElMessage.warning).not.toHaveBeenCalled()
    expect(routerMock.push).not.toHaveBeenCalled()
  })

  it('/auth/* 401 无 data.message → 回退 error.message 文案', async () => {
    const { rejected } = handlers()
    const err = makeError(401, '/auth/password', undefined, 'Network Error')
    await expect(rejected(err)).rejects.toBe(err)
    expect(ElMessage.error).toHaveBeenCalledWith('Network Error')
    expect(routerMock.push).not.toHaveBeenCalled()
  })
})

describe('响应拦截器：非 /auth 401 → 会话失效处理', () => {
  it('当前不在 /login：弹 warning 并携带 redirect 跳转 /login，不弹 error', async () => {
    const { rejected } = handlers()
    routerMock.currentRoute.value = { path: '/tokens', fullPath: '/tokens' }
    const err = makeError(401, '/skills', '请先登录或携带访问令牌')
    await expect(rejected(err)).rejects.toBe(err)
    expect(ElMessage.warning).toHaveBeenCalledTimes(1)
    expect(ElMessage.warning).toHaveBeenCalledWith('登录状态已失效，请重新登录')
    expect(routerMock.push).toHaveBeenCalledWith({ path: '/login', query: { redirect: '/tokens' } })
    expect(ElMessage.error).not.toHaveBeenCalled()
  })

  it('非 /auth 接口 401 会话失效：同步清空 Pinia auth.user 且不重放原写请求', async () => {
    const { rejected } = handlers()
    const auth = useAuthStore()
    auth.user = { id: 42, username: 'stale-user', role: 'admin' }
    auth.checked = true
    routerMock.currentRoute.value = { path: '/skills/alice/demo', fullPath: '/skills/alice/demo' }
    const err = makeError(401, '/skills/alice/demo/favorite', '会话已失效')
    await expect(rejected(err)).rejects.toBe(err)
    expect(auth.user).toBeNull()
    expect(auth.isLoggedIn).toBe(false)
    expect(routerMock.push).toHaveBeenCalledTimes(1)
    expect(routerMock.push).toHaveBeenCalledWith({
      path: '/login',
      query: { redirect: '/skills/alice/demo' }
    })
  })

  it('当前已在 /login：只弹 error（errMsg 透传），不再跳转', async () => {
    const { rejected } = handlers()
    routerMock.currentRoute.value = { path: '/login', fullPath: '/login?redirect=%2Ftokens' }
    const err = makeError(401, '/my/skills', '请先登录或携带访问令牌')
    await expect(rejected(err)).rejects.toBe(err)
    expect(ElMessage.error).toHaveBeenCalledWith('请先登录或携带访问令牌')
    expect(ElMessage.warning).not.toHaveBeenCalled()
    expect(routerMock.push).not.toHaveBeenCalled()
  })
})

describe('响应拦截器：非 401 与网络错误', () => {
  it('500 等非 401 错误 → 只弹 error（取 data.message），不跳转', async () => {
    const { rejected } = handlers()
    const err = makeError(500, '/skills', '内部错误')
    await expect(rejected(err)).rejects.toBe(err)
    expect(ElMessage.error).toHaveBeenCalledWith('内部错误')
    expect(ElMessage.warning).not.toHaveBeenCalled()
    expect(routerMock.push).not.toHaveBeenCalled()
  })

  it('无 response 的网络错误 → error 回退 error.message', async () => {
    const { rejected } = handlers()
    const err = { config: { url: '/skills' }, message: 'timeout of 120000ms exceeded' }
    await expect(rejected(err)).rejects.toBe(err)
    expect(ElMessage.error).toHaveBeenCalledWith('timeout of 120000ms exceeded')
  })

  it('既无 response.data.message 也无 message → 兜底文案"请求失败"', async () => {
    const { rejected } = handlers()
    const err = {}
    await expect(rejected(err)).rejects.toBe(err)
    expect(ElMessage.error).toHaveBeenLastCalledWith('请求失败')
  })
})

describe('响应拦截器：正常响应透传', () => {
  it('200 响应原样返回（不经过任何提示分支）', () => {
    const { fulfilled } = handlers()
    const resp = { status: 200, data: { ok: true } }
    expect(fulfilled(resp)).toBe(resp)
    expect(ElMessage.error).not.toHaveBeenCalled()
    expect(ElMessage.warning).not.toHaveBeenCalled()
    expect(routerMock.push).not.toHaveBeenCalled()
  })
})
