import { writeFileSync } from 'node:fs'
import { join } from 'node:path'

export interface SeedAccount {
  username: string
  password: string
  sid: string
  pat: string
  id: number
  role: string
}

export interface SeedData {
  admin: SeedAccount
  users: SeedAccount[]
}

const PASSWORD = 'SeedPassw0rd-e2e!'

function extractSid(headers: Headers): string {
  const list = typeof (headers as unknown as { getSetCookie?: () => string[] }).getSetCookie === 'function'
    ? (headers as unknown as { getSetCookie: () => string[] }).getSetCookie()
    : [headers.get('set-cookie') || '']
  const found = list.join(',').match(/skillhub_sid=([^;,\s]+)/)
  if (!found) throw new Error('认证响应未返回 skillhub_sid Cookie')
  return found[1]
}

async function createPat(apiBase: string, sid: string, name: string): Promise<string> {
  const tokResp = await fetch(`${apiBase}/tokens`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', Cookie: `skillhub_sid=${sid}` },
    body: JSON.stringify({ name })
  })
  if (!tokResp.ok) throw new Error(`创建 PAT 失败: ${tokResp.status} ${await tokResp.text()}`)
  const tok = (await tokResp.json()) as { token: string }
  if (!tok.token) throw new Error('创建 PAT 响应缺少 token')
  return tok.token
}

async function registerAccount(apiBase: string, username: string): Promise<SeedAccount> {
  let lastStatus = 0
  for (let attempt = 0; attempt < 12; attempt++) {
    const resp = await fetch(`${apiBase}/auth/register`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ username, password: PASSWORD })
    })
    lastStatus = resp.status
    if (resp.status === 200) {
      const sid = extractSid(resp.headers)
      const u = (await resp.json()) as { id: number; username: string; role: string }
      const pat = await createPat(apiBase, sid, 'webtest-pat')
      return { username, password: PASSWORD, sid, pat, id: u.id, role: u.role }
    }
    if (lastStatus !== 429) throw new Error(`注册种子账号失败: ${lastStatus} ${await resp.text()}`)
    await new Promise((r) => setTimeout(r, 2200))
  }
  throw new Error(`注册种子账号 ${username} 超限流重试次数，最后状态 ${lastStatus}`)
}

/** 真实预置管理员登录（由 webServer 通过 BOOTSTRAP_ADMIN_* 注入，非首注册自举）。 */
async function loginBootstrapAdmin(apiBase: string): Promise<SeedAccount> {
  const username = process.env.SKILLHUB_E2E_ADMIN_USERNAME
  const password = process.env.SKILLHUB_E2E_ADMIN_PASSWORD
  if (!username || !password) throw new Error('缺少预置管理员环境变量 SKILLHUB_E2E_ADMIN_USERNAME/PASSWORD')
  let lastStatus = 0
  for (let attempt = 0; attempt < 12; attempt++) {
    const resp = await fetch(`${apiBase}/auth/login`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ username, password })
    })
    lastStatus = resp.status
    if (resp.status === 200) {
      const sid = extractSid(resp.headers)
      const u = (await resp.json()) as { id: number; username: string; role: string }
      if (u.role !== 'admin') throw new Error(`预置管理员登录后角色应为 admin，实际 ${u.role}`)
      const pat = await createPat(apiBase, sid, 'webtest-admin-pat')
      // 实测管理员权限可用：admin/stats 必须 200
      const statsResp = await fetch(`${apiBase}/admin/stats`, { headers: { Authorization: `Bearer ${pat}` } })
      if (statsResp.status !== 200) {
        throw new Error(`预置管理员 PAT 访问 admin/stats 失败: ${statsResp.status} ${await statsResp.text()}`)
      }
      return { username, password, sid, pat, id: u.id, role: u.role }
    }
    if (lastStatus !== 429) throw new Error(`预置管理员登录失败: ${lastStatus} ${await resp.text()}`)
    await new Promise((r) => setTimeout(r, 2200))
  }
  throw new Error(`预置管理员登录超限流重试次数，最后状态 ${lastStatus}`)
}

export default async function globalSetup(): Promise<void> {
  const apiBase = process.env.SKILLHUB_E2E_API_BASE || 'http://localhost:18080/api/v1'
  const dataDir = process.env.E2E_DATA_DIR || process.env.SKILLHUB_E2E_DATA_DIR
  if (!dataDir) throw new Error('缺少临时数据目录环境变量 E2E_DATA_DIR')

  // 管理员必须来自预置环境凭据（真实登录），不依赖首注册或已有数据
  const admin = await loginBootstrapAdmin(apiBase)

  const suffix = Math.random().toString(36).slice(2, 8)
  const users: SeedAccount[] = []
  for (let i = 0; i < 6; i++) {
    const acc = await registerAccount(apiBase, `wtu${i}${suffix}`)
    if (acc.role !== 'user') throw new Error(`普通注册账号角色应为 user，实际 ${acc.role}`)
    users.push(acc)
  }

  // 普通用户权限边界：admin/stats 必须 403（真实预置管理员与普通用户隔离）
  const denied = await fetch(`${apiBase}/admin/stats`, { headers: { Authorization: `Bearer ${users[0].pat}` } })
  if (denied.status !== 403) {
    throw new Error(`普通用户访问 admin/stats 应为 403，实际 ${denied.status}`)
  }

  const seed: SeedData = { admin, users }
  writeFileSync(join(dataDir, 'webtest-seed.json'), JSON.stringify(seed, null, 2), 'utf8')
}
