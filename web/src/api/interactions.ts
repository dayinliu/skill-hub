// 收藏 / 评分 / 榜单 / 推荐 API（AC2 契约，后端 v1 已实现）。
// 独立模块：不与 api/skills.ts 耦合，便于既有单测的 mock 边界不受影响。
import client from './client'
import type { Paged, Skill } from './skills'

export interface InteractionState {
  favorited: boolean
  rating: number | null
}

export interface FavoriteResult {
  ok: boolean
  favorited: boolean
  favorite_count: number
}

export interface RatingResult {
  ok: boolean
  score: number
  rating_count?: number
  rating_avg?: number | null
}

export interface RankingItem extends Skill {
  rank: number
  value: number
  votes: number
  latest_at?: string | null
}

export interface RankingsData {
  metric: 'downloads' | 'rating'
  period: '7d' | '30d' | 'all'
  from: string | null
  to: string | null
  items: RankingItem[]
}

/** 个人互动状态（匿名放行：favorited=false / rating=null） */
export async function getInteraction(owner: string, name: string): Promise<InteractionState> {
  const { data } = await client.get<InteractionState>(`/skills/${owner}/${name}/interaction`)
  return data
}

/** 收藏（幂等） */
export async function putFavorite(owner: string, name: string): Promise<FavoriteResult> {
  const { data } = await client.put<FavoriteResult>(`/skills/${owner}/${name}/favorite`)
  return data
}

/** 取消收藏（幂等） */
export async function deleteFavorite(owner: string, name: string): Promise<FavoriteResult> {
  const { data } = await client.delete<FavoriteResult>(`/skills/${owner}/${name}/favorite`)
  return data
}

/** 提交评分（整数 1-5，可改票；自评后端 403） */
export async function putRating(owner: string, name: string, score: number): Promise<RatingResult> {
  const { data } = await client.put<RatingResult>(`/skills/${owner}/${name}/rating`, { score })
  return data
}

/** 我的收藏（分页，仅公开未删除技能） */
export async function myFavorites(params: { page?: number; size?: number } = {}): Promise<Paged<Skill>> {
  const { data } = await client.get<Paged<Skill>>('/my/favorites', { params })
  return data
}

export type RankingMetric = 'downloads' | 'rating'
export type RankingPeriod = '7d' | '30d' | 'all'

/** 排行榜：metric=downloads|rating，period=7d|30d|all（UTC 滚动窗口） */
export async function getRankings(
  metric: RankingMetric,
  period: RankingPeriod,
  limit = 10
): Promise<RankingsData> {
  const { data } = await client.get<RankingsData>('/rankings', { params: { metric, period, limit } })
  return data
}

/** 推荐：可带 skill_id（详情页相关推荐），不带则冷启动热门 */
export async function getRecommendations(
  params: { skill_id?: number; page?: number; size?: number } = {}
): Promise<Paged<Skill>> {
  const { data } = await client.get<Paged<Skill>>('/recommendations', { params })
  return data
}
