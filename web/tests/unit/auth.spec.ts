import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'

// mock api 层（真实 client.ts 会引 router/element-plus，这里仅测 store 行为）
const clientMock = vi.hoisted(() => ({
  get: vi.fn(),
  post: vi.fn()
}))

vi.mock('@/api/client', () => ({ default: clientMock }))

import { useAuthStore } from '@/stores/auth'

const me = { id: 1, username: 'alice', role: 'user' }

beforeEach(() => {
  setActivePinia(createPinia())
  vi.clearAllMocks()
})

describe('auth store', () => {
  it('初始状态：未登录、未 checked', () => {
    const store = useAuthStore()
    expect(store.user).toBeNull()
    expect(store.checked).toBe(false)
    expect(store.isLoggedIn).toBe(false)
  })

  it('fetchMe 成功：写入用户并置 checked=true', async () => {
    clientMock.get.mockResolvedValue({ data: me })
    const store = useAuthStore()
    await store.fetchMe()
    expect(clientMock.get).toHaveBeenCalledWith('/auth/me')
    expect(store.user).toEqual(me)
    expect(store.checked).toBe(true)
    expect(store.isLoggedIn).toBe(true)
  })

  it('fetchMe 失败：用户置空但 checked 仍为 true', async () => {
    clientMock.get.mockRejectedValue(new Error('401'))
    const store = useAuthStore()
    await store.fetchMe()
    expect(store.user).toBeNull()
    expect(store.checked).toBe(true)
    expect(store.isLoggedIn).toBe(false)
  })

  it('login 成功：POST /auth/login 默认 remember=false，保存用户并返回', async () => {
    clientMock.post.mockResolvedValue({ data: me })
    const store = useAuthStore()
    const ret = await store.login('alice', 'pw123456')
    expect(clientMock.post).toHaveBeenCalledWith('/auth/login', {
      username: 'alice',
      password: 'pw123456',
      remember: false
    })
    expect(store.user).toEqual(me)
    expect(ret).toEqual(me)
  })

  it('login 透传 remember=true', async () => {
    clientMock.post.mockResolvedValue({ data: me })
    const store = useAuthStore()
    await store.login('alice', 'pw123456', true)
    expect(clientMock.post).toHaveBeenCalledWith('/auth/login', {
      username: 'alice',
      password: 'pw123456',
      remember: true
    })
  })

  it('login 失败：错误向上抛出且不写入用户', async () => {
    clientMock.post.mockRejectedValue(new Error('bad_credentials'))
    const store = useAuthStore()
    await expect(store.login('alice', 'wrong')).rejects.toThrow('bad_credentials')
    expect(store.user).toBeNull()
    expect(store.isLoggedIn).toBe(false)
  })

  it('register 成功：POST /auth/register 并自动写入登录态', async () => {
    clientMock.post.mockResolvedValue({ data: me })
    const store = useAuthStore()
    const ret = await store.register('alice', 'pw123456')
    expect(clientMock.post).toHaveBeenCalledWith('/auth/register', { username: 'alice', password: 'pw123456' })
    expect(store.user).toEqual(me)
    expect(ret).toEqual(me)
  })

  it('changePassword：POST /auth/password 使用 old_password/new_password 字段名', async () => {
    clientMock.post.mockResolvedValue({ data: { ok: true } })
    const store = useAuthStore()
    await store.changePassword('oldpw123', 'newpw456')
    expect(clientMock.post).toHaveBeenCalledWith('/auth/password', {
      old_password: 'oldpw123',
      new_password: 'newpw456'
    })
    // 改密不改变当前登录态（后端会清会话，前端需自行重登）
    expect(store.user).toBeNull()
  })

  it('logout 成功：POST /auth/logout 并清空用户', async () => {
    clientMock.post.mockResolvedValue({ data: { ok: true } })
    const store = useAuthStore()
    store.user = me
    await store.logout()
    expect(clientMock.post).toHaveBeenCalledWith('/auth/logout')
    expect(store.user).toBeNull()
    expect(store.isLoggedIn).toBe(false)
  })

  it('logout 接口失败：用户仍被清空，但错误向上抛出', async () => {
    clientMock.post.mockRejectedValue(new Error('network'))
    const store = useAuthStore()
    store.user = me
    await expect(store.logout()).rejects.toThrow('network')
    expect(store.user).toBeNull()
  })

  it('isLoggedIn getter 随 user 变化', () => {
    const store = useAuthStore()
    expect(store.isLoggedIn).toBe(false)
    store.user = me
    expect(store.isLoggedIn).toBe(true)
    store.user = null
    expect(store.isLoggedIn).toBe(false)
  })
})
