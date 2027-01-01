import { beforeEach, describe, expect, it, vi } from 'vitest'

const clientMock = vi.hoisted(() => ({
  get: vi.fn(),
  post: vi.fn(),
  put: vi.fn(),
  delete: vi.fn()
}))

vi.mock('@/api/client', () => ({ default: clientMock }))

import {
  getInteraction,
  putFavorite,
  deleteFavorite,
  putRating,
  myFavorites,
  getRankings,
  getRecommendations
} from '@/api/interactions'

function replyOf(payload: unknown) {
  return Promise.resolve({ data: payload })
}

describe('api/interactions 契约（AC2 /api/v1 路径由 client baseURL 提供）', () => {
  beforeEach(() => {
    vi.clearAllMocks()
  })

  it('getInteraction → GET /skills/:owner/:name/interaction 并解包', async () => {
    const payload = { favorited: true, rating: 4 }
    clientMock.get.mockReturnValue(replyOf(payload))
    await expect(getInteraction('alice', 'demo')).resolves.toBe(payload)
    expect(clientMock.get).toHaveBeenCalledWith('/skills/alice/demo/interaction')
  })

  it('putFavorite → PUT /skills/:owner/:name/favorite（无 body）', async () => {
    const payload = { ok: true, favorited: true, favorite_count: 3 }
    clientMock.put.mockReturnValue(replyOf(payload))
    await expect(putFavorite('alice', 'demo')).resolves.toBe(payload)
    expect(clientMock.put).toHaveBeenCalledWith('/skills/alice/demo/favorite')
  })

  it('deleteFavorite → DELETE /skills/:owner/:name/favorite', async () => {
    const payload = { ok: true, favorited: false, favorite_count: 2 }
    clientMock.delete.mockReturnValue(replyOf(payload))
    await expect(deleteFavorite('alice', 'demo')).resolves.toBe(payload)
    expect(clientMock.delete).toHaveBeenCalledWith('/skills/alice/demo/favorite')
  })

  it('putRating → PUT /skills/:owner/:name/rating，body 为整数 score', async () => {
    const payload = { ok: true, score: 5, rating_count: 1, rating_avg: 5 }
    clientMock.put.mockReturnValue(replyOf(payload))
    await expect(putRating('alice', 'demo', 5)).resolves.toBe(payload)
    expect(clientMock.put).toHaveBeenCalledWith('/skills/alice/demo/rating', { score: 5 })
  })

  it('myFavorites → GET /my/favorites 带分页参数，默认空参数对象', async () => {
    const payload = { items: null, total: 0, page: 1, size: 12 }
    clientMock.get.mockReturnValue(replyOf(payload))
    await expect(myFavorites({ page: 2, size: 12 })).resolves.toBe(payload)
    expect(clientMock.get).toHaveBeenCalledWith('/my/favorites', { params: { page: 2, size: 12 } })

    clientMock.get.mockClear()
    await myFavorites()
    expect(clientMock.get).toHaveBeenCalledWith('/my/favorites', { params: {} })
  })

  it('getRankings → GET /rankings 带 metric/period/limit，默认 limit=10', async () => {
    const payload = { metric: 'rating', period: '7d', from: '2026-01-01T00:00:00Z', to: '2026-01-08T00:00:00Z', items: [] }
    clientMock.get.mockReturnValue(replyOf(payload))
    await expect(getRankings('rating', '7d', 20)).resolves.toBe(payload)
    expect(clientMock.get).toHaveBeenCalledWith('/rankings', { params: { metric: 'rating', period: '7d', limit: 20 } })

    await getRankings('downloads', 'all')
    expect(clientMock.get).toHaveBeenLastCalledWith('/rankings', { params: { metric: 'downloads', period: 'all', limit: 10 } })
  })

  it('getRecommendations → GET /recommendations，支持 skill_id 与分页', async () => {
    const payload = { items: [], total: 0, page: 1, size: 6 }
    clientMock.get.mockReturnValue(replyOf(payload))
    await expect(getRecommendations({ skill_id: 9, size: 6 })).resolves.toBe(payload)
    expect(clientMock.get).toHaveBeenCalledWith('/recommendations', { params: { skill_id: 9, size: 6 } })

    await getRecommendations()
    expect(clientMock.get).toHaveBeenLastCalledWith('/recommendations', { params: {} })
  })
})
