import client from './client'

export interface AdminPaged<T> {
  items: T[]
  total: number
  page: number
  size: number
}

export interface AdminStats {
  users: number
  admins: number
  disabled_users: number
  skills: number
  public_skills: number
  private_skills: number
  versions: number
  downloads: number
  disk_bytes: number
}

export interface AdminUser {
  id: number
  username: string
  role: string
  disabled: boolean
  created_at: string
  skill_count: number
  download_count: number
}

export interface AdminSkill {
  id: number
  owner: string
  name: string
  display_name: string
  description: string
  visibility: string
  download_count: number
  version_count: number
  created_at: string
  updated_at: string
  deleted_at?: string | null
}

export async function getAdminStats(): Promise<AdminStats> {
  const { data } = await client.get<AdminStats>('/admin/stats')
  return data
}

export async function listAdminUsers(): Promise<AdminUser[]> {
  const { data } = await client.get<AdminUser[]>('/admin/users')
  return data
}

/** 用户分页筛选（AC1：后台分页与筛选相互独立；服务端过滤 q） */
export async function listAdminUsersPaged(params: {
  q?: string
  page: number
  size: number
}): Promise<AdminPaged<AdminUser>> {
  const { data } = await client.get<AdminPaged<AdminUser>>('/admin/users', { params })
  return data
}

export async function setUserRole(id: number, role: string): Promise<void> {
  await client.post(`/admin/users/${id}/role`, { role })
}

export async function setUserStatus(id: number, disabled: boolean): Promise<void> {
  await client.post(`/admin/users/${id}/status`, { disabled })
}

export async function resetUserPassword(id: number): Promise<{ password?: string; generated: boolean }> {
  const { data } = await client.post(`/admin/users/${id}/password`, {})
  return data
}

export async function deleteUser(id: number, confirm: string): Promise<void> {
  await client.delete(`/admin/users/${id}`, { data: { confirm } })
}

export async function listAdminSkills(): Promise<{ items: AdminSkill[]; total: number }> {
  const { data } = await client.get<{ items: AdminSkill[]; total: number }>('/admin/skills')
  return data
}

/** 技能分页筛选（服务端过滤 q/visibility，与用户 tab 的分页筛选状态互不影响） */
export async function listAdminSkillsPaged(params: {
  q?: string
  visibility?: string
  page: number
  size: number
}): Promise<AdminPaged<AdminSkill>> {
  const { data } = await client.get<AdminPaged<AdminSkill>>('/admin/skills', { params })
  return data
}

export async function setSkillVisibility(id: number, visibility: string): Promise<void> {
  await client.post(`/admin/skills/${id}/visibility`, { visibility })
}

export async function deleteSkillAsAdmin(id: number): Promise<void> {
  await client.delete(`/admin/skills/${id}`)
}