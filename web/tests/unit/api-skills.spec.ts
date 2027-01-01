import { beforeEach, describe, expect, it, vi } from 'vitest'

// 统一 mock axios 实例（@/api/client），验证 api/skills.ts 的 URL、方法、参数透传与响应解包
const clientMock = vi.hoisted(() => ({
  get: vi.fn(),
  post: vi.fn(),
  put: vi.fn(),
  delete: vi.fn()
}))

vi.mock('@/api/client', () => ({ default: clientMock }))

import {
  listSkills,
  getSkill,
  getVersions,
  getFiles,
  getRaw,
  downloadUrl,
  getLatest,
  getStats,
  uploadSkill,
  updateMetadata,
  saveVersion,
  rollbackVersion,
  deleteSkill,
  mySkills,
  getTags,
  getCategories,
  createToken,
  listTokens,
  deleteToken
} from '@/api/skills'

function replyOf(payload: unknown) {
  return Promise.resolve({ data: payload })
}

beforeEach(() => {
  vi.clearAllMocks()
})

describe('技能查询类 API', () => {
  it('listSkills：GET /skills 透传查询参数并解包 data', async () => {
    const payload = { items: [], total: 0, page: 1, size: 20 }
    clientMock.get.mockReturnValue(replyOf(payload))
    const params = { query: 'demo', category: 'cli', tags: 'a,b', sort: 'latest' as const, page: 2, size: 10 }
    await expect(listSkills(params)).resolves.toBe(payload)
    expect(clientMock.get).toHaveBeenCalledTimes(1)
    expect(clientMock.get).toHaveBeenCalledWith('/skills', { params })
  })

  it('getSkill：GET /skills/{owner}/{name}', async () => {
    const payload = { id: 1 }
    clientMock.get.mockReturnValue(replyOf(payload))
    await expect(getSkill('alice', 'demo')).resolves.toBe(payload)
    expect(clientMock.get).toHaveBeenCalledWith('/skills/alice/demo')
  })

  it('getVersions：GET /skills/{owner}/{name}/versions', async () => {
    const payload = [{ version: '1.0.0' }]
    clientMock.get.mockReturnValue(replyOf(payload))
    await expect(getVersions('alice', 'demo')).resolves.toBe(payload)
    expect(clientMock.get).toHaveBeenCalledWith('/skills/alice/demo/versions')
  })

  it('getFiles：带 version 时透传 query，不带时传空 params', async () => {
    clientMock.get.mockReturnValue(replyOf([]))
    await getFiles('o', 'n')
    expect(clientMock.get).toHaveBeenLastCalledWith('/skills/o/n/files', { params: {} })
    await getFiles('o', 'n', '1.2.0')
    expect(clientMock.get).toHaveBeenLastCalledWith('/skills/o/n/files', { params: { version: '1.2.0' } })
  })

  it('getRaw：responseType text 且解包字符串；非字符串强制 String() 转换', async () => {
    clientMock.get.mockReturnValue(replyOf('hello'))
    await expect(getRaw('o', 'n', 'README.md')).resolves.toBe('hello')
    expect(clientMock.get).toHaveBeenCalledWith('/skills/o/n/raw/README.md', {
      params: {},
      responseType: 'text'
    })

    clientMock.get.mockReturnValue(replyOf(12345))
    await expect(getRaw('o', 'n', 'a.txt', '0.1.0')).resolves.toBe('12345')
    expect(clientMock.get).toHaveBeenLastCalledWith('/skills/o/n/raw/a.txt', {
      params: { version: '0.1.0' },
      responseType: 'text'
    })
  })

  it('getLatest / getStats：URL 正确并解包', async () => {
    clientMock.get.mockImplementation((url: string) =>
      replyOf(url.endsWith('/latest') ? { version: '1.0.0', sha256: 'ab', size_bytes: 3 } : { total: 0 })
    )
    await expect(getLatest('o', 'n')).resolves.toEqual({ version: '1.0.0', sha256: 'ab', size_bytes: 3 })
    await expect(getStats('o', 'n')).resolves.toEqual({ total: 0 })
    expect(clientMock.get).toHaveBeenNthCalledWith(1, '/skills/o/n/latest')
    expect(clientMock.get).toHaveBeenNthCalledWith(2, '/skills/o/n/stats')
  })

  it('mySkills：GET /my/skills', async () => {
    clientMock.get.mockReturnValue(replyOf({ items: [], total: 0, page: 1, size: 50 }))
    await mySkills({ query: 'x', page: 1, size: 5 })
    expect(clientMock.get).toHaveBeenCalledWith('/my/skills', { params: { query: 'x', page: 1, size: 5 } })
  })

  it('getTags / getCategories：字典接口', async () => {
    clientMock.get.mockImplementation((url: string) =>
      replyOf(url === '/tags' ? [{ id: 1, name: 'cli' }] : [{ id: 1, slug: 'cli', name: '命令行' }])
    )
    await expect(getTags()).resolves.toEqual([{ id: 1, name: 'cli' }])
    await expect(getCategories()).resolves.toEqual([{ id: 1, slug: 'cli', name: '命令行' }])
    expect(clientMock.get).toHaveBeenNthCalledWith(1, '/tags')
    expect(clientMock.get).toHaveBeenNthCalledWith(2, '/categories')
  })
})

describe('downloadUrl', () => {
  it('默认 zip 格式', () => {
    expect(downloadUrl('alice', 'demo')).toBe('/api/v1/skills/alice/demo/download?format=zip')
  })

  it('指定 tgz 与版本号', () => {
    expect(downloadUrl('alice', 'demo', 'tgz', '1.2.3')).toBe(
      '/api/v1/skills/alice/demo/download?format=tgz&version=1.2.3'
    )
  })
})

describe('写操作类 API', () => {
  it('uploadSkill：POST /skills 透传 FormData', async () => {
    const form = new FormData()
    clientMock.post.mockReturnValue(replyOf({ skill: { name: 'demo' }, warnings: [] }))
    await expect(uploadSkill(form)).resolves.toEqual({ skill: { name: 'demo' }, warnings: [] })
    expect(clientMock.post).toHaveBeenCalledWith('/skills', form)
  })

  it('updateMetadata：PUT /skills/{owner}/{name}/metadata 携带 JSON 负载', async () => {
    clientMock.put.mockReturnValue(replyOf({}))
    const payload = { display_name: 'D', description: 'desc', category: 'cli', tags: ['a'], visibility: 'public' }
    await updateMetadata('o', 'n', payload)
    expect(clientMock.put).toHaveBeenCalledWith('/skills/o/n/metadata', payload)
  })

  it('saveVersion：POST /skills/{owner}/{name}/versions', async () => {
    clientMock.post.mockReturnValue(replyOf({ version: '2.0.0' }))
    const body = { version: '2.0.0', changelog: 'c', skill_md: '---\nname: n\n---\nbody' }
    await expect(saveVersion('o', 'n', body)).resolves.toEqual({ version: '2.0.0' })
    expect(clientMock.post).toHaveBeenCalledWith('/skills/o/n/versions', body)
  })

  it('rollbackVersion：目标为路径参数，可选新版本号放 body（无则传空对象）', async () => {
    clientMock.post.mockReturnValue(replyOf({ version: '1.0.1' }))
    await rollbackVersion('o', 'n', '1.0.0')
    expect(clientMock.post).toHaveBeenLastCalledWith('/skills/o/n/rollback/1.0.0', {})
    await rollbackVersion('o', 'n', '1.0.0', '9.9.9')
    expect(clientMock.post).toHaveBeenLastCalledWith('/skills/o/n/rollback/1.0.0', { version: '9.9.9' })
  })

  it('deleteSkill：DELETE /skills/{owner}/{name}', async () => {
    clientMock.delete.mockReturnValue(replyOf({ ok: true }))
    await deleteSkill('o', 'n')
    expect(clientMock.delete).toHaveBeenCalledWith('/skills/o/n')
  })
})

describe('访问令牌 API', () => {
  it('createToken：POST /tokens { name } 并解包明文 token', async () => {
    clientMock.post.mockReturnValue(replyOf({ id: 1, name: 'cli', token: 'plain' }))
    await expect(createToken('cli')).resolves.toEqual({ id: 1, name: 'cli', token: 'plain' })
    expect(clientMock.post).toHaveBeenCalledWith('/tokens', { name: 'cli' })
  })

  it('listTokens：GET /tokens', async () => {
    clientMock.get.mockReturnValue(replyOf([{ id: 1, name: 'cli', created_at: 't', last_used_at: null }]))
    await listTokens()
    expect(clientMock.get).toHaveBeenCalledWith('/tokens')
  })

  it('deleteToken：DELETE /tokens/{id}', async () => {
    clientMock.delete.mockReturnValue(replyOf({ ok: true }))
    await deleteToken(7)
    expect(clientMock.delete).toHaveBeenCalledWith('/tokens/7')
  })
})

describe('错误透传', () => {
  it('请求失败时错误原样抛出（不吞错）', async () => {
    clientMock.get.mockReturnValue(Promise.reject(new Error('boom')))
    await expect(getSkill('o', 'n')).rejects.toThrow('boom')
  })
})
