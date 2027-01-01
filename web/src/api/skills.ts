// 后端 API 封装（baseURL 见 client.ts：/api/v1）
import client from './client'

export interface Paged<T> {
  items: T[]
  total: number
  page: number
  size: number
}

export interface Skill {
  id: number
  owner: string
  name: string
  display_name: string
  description: string
  category: string
  category_slug: string
  tags: string[]
  visibility: string
  latest_version: string
  download_count: number
  version_count: number
  created_at: string
  updated_at: string
  /** AC2：公共响应互动字段（旧数据/旧接口可能缺省，均按可选处理） */
  favorite_count?: number
  rating_count?: number
  rating_avg?: number | null
}

export interface SkillVersion {
  id: number
  version: string
  changelog: string
  size_bytes: number
  sha256: string
  flags: string[]
  is_rollback_of?: number | null
  rollback_of_version?: string | null
  created_at: string
}

export interface SkillFile {
  path: string
  size: number
  is_binary: boolean
}

export interface TagItem {
  id: number
  name: string
}

export interface CategoryItem {
  id: number
  slug: string
  name: string
}

export interface StatsData {
  total: number
  last30: { date: string; count: number }[]
  by_version: { version: string; count: number }[]
}

export interface TokenItem {
  id: number
  name: string
  created_at: string
  last_used_at: string | null
}

export interface ListSkillsParams {
  query?: string
  category?: string
  tags?: string
  sort?: 'latest' | 'downloads' | 'updated'
  page?: number
  size?: number
}

export async function listSkills(params: ListSkillsParams): Promise<Paged<Skill>> {
  const { data } = await client.get<Paged<Skill>>('/skills', { params })
  return data
}

export async function getSkill(owner: string, name: string): Promise<Skill> {
  const { data } = await client.get<Skill>(`/skills/${owner}/${name}`)
  return data
}

export async function getVersions(owner: string, name: string): Promise<SkillVersion[]> {
  const { data } = await client.get<SkillVersion[]>(`/skills/${owner}/${name}/versions`)
  return data
}

export async function getFiles(owner: string, name: string, version?: string): Promise<SkillFile[]> {
  const { data } = await client.get<SkillFile[]>(`/skills/${owner}/${name}/files`, {
    params: version ? { version } : {}
  })
  return data
}

export async function getRaw(owner: string, name: string, path: string, version?: string): Promise<string> {
  const { data } = await client.get<string>(`/skills/${owner}/${name}/raw/${path}`, {
    params: version ? { version } : {},
    responseType: 'text'
  })
  return typeof data === 'string' ? data : String(data)
}

export function downloadUrl(owner: string, name: string, format: 'zip' | 'tgz' = 'zip', version?: string): string {
  const qs = new URLSearchParams({ format })
  if (version) qs.set('version', version)
  return `/api/v1/skills/${owner}/${name}/download?${qs.toString()}`
}

export async function getLatest(owner: string, name: string): Promise<{ version: string; sha256: string; size_bytes: number }> {
  const { data } = await client.get(`/skills/${owner}/${name}/latest`)
  return data
}

export async function getStats(owner: string, name: string): Promise<StatsData> {
  const { data } = await client.get<StatsData>(`/skills/${owner}/${name}/stats`)
  return data
}

export async function uploadSkill(form: FormData): Promise<{ skill: Skill; warnings: string[] }> {
  // axios 会自动为 FormData 设置 multipart 边界，这里不手动指定 Content-Type
  const { data } = await client.post<{ skill: Skill; warnings: string[] }>('/skills', form)
  return data
}

export interface MetadataPayload {
  display_name: string
  description: string
  category: string
  tags: string[]
  visibility: string
}

export async function updateMetadata(owner: string, name: string, payload: MetadataPayload): Promise<unknown> {
  const { data } = await client.put(`/skills/${owner}/${name}/metadata`, payload)
  return data
}

export async function saveVersion(
  owner: string,
  name: string,
  payload: { version: string; changelog: string; skill_md: string }
): Promise<{ version: string }> {
  const { data } = await client.post<{ version: string }>(`/skills/${owner}/${name}/versions`, payload)
  return data
}

export async function rollbackVersion(owner: string, name: string, target: string, version?: string): Promise<{ version: string }> {
  const { data } = await client.post<{ version: string }>(
    `/skills/${owner}/${name}/rollback/${target}`,
    version ? { version } : {}
  )
  return data
}

export async function deleteSkill(owner: string, name: string): Promise<unknown> {
  const { data } = await client.delete(`/skills/${owner}/${name}`)
  return data
}

export async function mySkills(params: { query?: string; page?: number; size?: number }): Promise<Paged<Skill>> {
  const { data } = await client.get<Paged<Skill>>('/my/skills', { params })
  return data
}

export async function getTags(): Promise<TagItem[]> {
  const { data } = await client.get<TagItem[]>('/tags')
  return data
}

export async function getCategories(): Promise<CategoryItem[]> {
  const { data } = await client.get<CategoryItem[]>('/categories')
  return data
}

export async function createToken(name: string): Promise<{ id: number; name: string; token: string }> {
  const { data } = await client.post<{ id: number; name: string; token: string }>('/tokens', { name })
  return data
}

export async function listTokens(): Promise<TokenItem[]> {
  const { data } = await client.get<TokenItem[]>('/tokens')
  return data
}

export async function deleteToken(id: number): Promise<unknown> {
  const { data } = await client.delete(`/tokens/${id}`)
  return data
}
