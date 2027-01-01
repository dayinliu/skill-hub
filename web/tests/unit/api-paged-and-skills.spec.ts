import { beforeEach, describe, expect, it, vi } from 'vitest'

const clientMock = vi.hoisted(() => ({
  get: vi.fn(),
  post: vi.fn(),
  put: vi.fn(),
  delete: vi.fn()
}))

vi.mock('@/api/client', () => ({ default: clientMock }))

import { listAdminUsersPaged, listAdminSkillsPaged } from '@/api/admin'
import { listSkills, updateMetadata, downloadUrl, uploadSkill } from '@/api/skills'

describe('后台分页与技能 API 契约补充', () => {
  beforeEach(() => {
    vi.clearAllMocks()
  })

  it('listAdminUsersPaged 传 q/page/size 并解包分页信封', async () => {
    const payload = { items: null, total: 0, page: 2, size: 10 }
    clientMock.get.mockResolvedValue({ data: payload })
    await expect(listAdminUsersPaged({ q: 'bob', page: 2, size: 10 })).resolves.toBe(payload)
    expect(clientMock.get).toHaveBeenCalledWith('/admin/users', { params: { q: 'bob', page: 2, size: 10 } })
  })

  it('listAdminSkillsPaged 传 q/visibility/page/size 并解包分页信封', async () => {
    const payload = { items: [], total: 1, page: 1, size: 10 }
    clientMock.get.mockResolvedValue({ data: payload })
    await expect(listAdminSkillsPaged({ q: 'demo', visibility: 'private', page: 1, size: 10 })).resolves.toBe(payload)
    expect(clientMock.get).toHaveBeenCalledWith('/admin/skills', {
      params: { q: 'demo', visibility: 'private', page: 1, size: 10 }
    })
  })

  it('listSkills 透传查询、分类、标签、排序与分页参数', async () => {
    clientMock.get.mockResolvedValue({ data: { items: null, total: 0, page: 3, size: 12 } })
    await listSkills({ query: 'go', category: 'dev', tags: 'cli,tools', sort: 'downloads', page: 3, size: 12 })
    expect(clientMock.get).toHaveBeenCalledWith('/skills', {
      params: { query: 'go', category: 'dev', tags: 'cli,tools', sort: 'downloads', page: 3, size: 12 }
    })
  })

  it('updateMetadata 使用 PUT /skills/:owner/:name/metadata', async () => {
    const body = { display_name: 'D', description: 'desc', category: 'dev', tags: ['a'], visibility: 'private' }
    clientMock.put.mockResolvedValue({ data: body })
    await updateMetadata('alice', 'demo', body)
    expect(clientMock.put).toHaveBeenCalledWith('/skills/alice/demo/metadata', body)
  })

  it('downloadUrl 支持 zip/tgz 与可选版本号', () => {
    expect(downloadUrl('alice', 'demo', 'zip')).toBe('/api/v1/skills/alice/demo/download?format=zip')
    expect(downloadUrl('alice', 'demo', 'tgz', '1.2.0')).toBe('/api/v1/skills/alice/demo/download?format=tgz&version=1.2.0')
  })

  it('uploadSkill 以 FormData POST /skills（不手动覆盖 multipart 边界）并解包', async () => {
    const fd = new FormData()
    fd.append('name', 'demo')
    const payload = { skill: { name: 'demo' }, warnings: [] }
    clientMock.post.mockResolvedValue({ data: payload })
    await expect(uploadSkill(fd)).resolves.toBe(payload)
    expect(clientMock.post).toHaveBeenCalledWith('/skills', fd)
  })
})
