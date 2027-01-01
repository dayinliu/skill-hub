import { beforeEach, describe, expect, it, vi } from 'vitest'

// 统一 mock axios 实例（@/api/client），验证 api/admin.ts 的 URL、方法、参数与响应解包
const clientMock = vi.hoisted(() => ({
  get: vi.fn(),
  post: vi.fn(),
  put: vi.fn(),
  delete: vi.fn()
}))

vi.mock('@/api/client', () => ({ default: clientMock }))

import {
  getAdminStats,
  listAdminUsers,
  setUserRole,
  setUserStatus,
  resetUserPassword,
  deleteUser,
  listAdminSkills,
  setSkillVisibility,
  deleteSkillAsAdmin
} from '@/api/admin'

function replyOf(payload: unknown) {
  return Promise.resolve({ data: payload })
}

beforeEach(() => {
  vi.clearAllMocks()
})

describe('管理端 API', () => {
  it('getAdminStats：GET /admin/stats 并解包', async () => {
    const payload = {
      users: 3,
      admins: 1,
      disabled_users: 0,
      skills: 5,
      public_skills: 4,
      private_skills: 1,
      versions: 9,
      downloads: 100,
      disk_bytes: 2048
    }
    clientMock.get.mockReturnValue(replyOf(payload))
    await expect(getAdminStats()).resolves.toBe(payload)
    expect(clientMock.get).toHaveBeenCalledWith('/admin/stats')
  })

  it('listAdminUsers：GET /admin/users', async () => {
    const payload = [{ id: 1, username: 'alice', role: 'admin', disabled: false, created_at: 't', skill_count: 2, download_count: 5 }]
    clientMock.get.mockReturnValue(replyOf(payload))
    await expect(listAdminUsers()).resolves.toBe(payload)
    expect(clientMock.get).toHaveBeenCalledWith('/admin/users')
  })

  it('setUserRole：POST /admin/users/{id}/role { role }', async () => {
    clientMock.post.mockReturnValue(replyOf({ ok: true }))
    await setUserRole(3, 'admin')
    expect(clientMock.post).toHaveBeenCalledWith('/admin/users/3/role', { role: 'admin' })
  })

  it('setUserStatus：POST /admin/users/{id}/status { disabled }', async () => {
    clientMock.post.mockReturnValue(replyOf({ ok: true }))
    await setUserStatus(4, true)
    expect(clientMock.post).toHaveBeenCalledWith('/admin/users/4/status', { disabled: true })
    await setUserStatus(4, false)
    expect(clientMock.post).toHaveBeenLastCalledWith('/admin/users/4/status', { disabled: false })
  })

  it('resetUserPassword：POST /admin/users/{id}/password 空对象负载并解包生成密码', async () => {
    clientMock.post.mockReturnValue(replyOf({ password: 'gen-pw', generated: true }))
    await expect(resetUserPassword(9)).resolves.toEqual({ password: 'gen-pw', generated: true })
    expect(clientMock.post).toHaveBeenCalledWith('/admin/users/9/password', {})
  })

  it('deleteUser：DELETE /admin/users/{id} 携带 confirm 放在 data 字段', async () => {
    clientMock.delete.mockReturnValue(replyOf({ ok: true }))
    await deleteUser(5, 'alice')
    expect(clientMock.delete).toHaveBeenCalledWith('/admin/users/5', { data: { confirm: 'alice' } })
  })

  it('listAdminSkills：GET /admin/skills 解包 { items, total }', async () => {
    const payload = { items: [{ id: 1, owner: 'a', name: 'b' }], total: 1 }
    clientMock.get.mockReturnValue(replyOf(payload))
    await expect(listAdminSkills()).resolves.toBe(payload)
    expect(clientMock.get).toHaveBeenCalledWith('/admin/skills')
  })

  it('setSkillVisibility：POST /admin/skills/{id}/visibility { visibility }', async () => {
    clientMock.post.mockReturnValue(replyOf({ ok: true }))
    await setSkillVisibility(2, 'private')
    expect(clientMock.post).toHaveBeenCalledWith('/admin/skills/2/visibility', { visibility: 'private' })
  })

  it('deleteSkillAsAdmin：DELETE /admin/skills/{id}', async () => {
    clientMock.delete.mockReturnValue(replyOf({ ok: true }))
    await deleteSkillAsAdmin(6)
    expect(clientMock.delete).toHaveBeenCalledWith('/admin/skills/6')
  })

  it('失败错误原样抛出（不吞错）', async () => {
    clientMock.get.mockReturnValue(Promise.reject(new Error('forbidden')))
    await expect(getAdminStats()).rejects.toThrow('forbidden')
  })
})
