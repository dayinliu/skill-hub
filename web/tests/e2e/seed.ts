import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import { expect, type APIRequestContext, type Browser, type BrowserContext, type Page } from '@playwright/test'
import type { SeedAccount, SeedData } from './global-setup'
import { makeSkillZip } from './fixtures/skillPackage'
import type { Skill } from '../../src/api/skills'

let cached: SeedData | null = null

export function getSeed(): SeedData {
  if (cached) return cached
  const dir = process.env.E2E_DATA_DIR || process.env.SKILLHUB_E2E_DATA_DIR
  if (!dir) throw new Error('缺少临时数据目录环境变量 E2E_DATA_DIR')
  cached = JSON.parse(readFileSync(join(dir, 'webtest-seed.json'), 'utf8')) as SeedData
  return cached
}

export function randTag(len = 8): string {
  return Math.random().toString(36).slice(2, 2 + len).padEnd(len, '0')
}

export async function attachSession(target: Page | BrowserContext, account: SeedAccount): Promise<void> {
  const ctx = 'context' in target ? target.context() : target
  await ctx.addCookies([
    {
      name: 'skillhub_sid',
      value: account.sid,
      domain: 'localhost',
      path: '/',
      httpOnly: true,
      sameSite: 'Lax'
    }
  ])
}

export async function newSessionContext(browser: Browser, account?: SeedAccount): Promise<BrowserContext> {
  const ctx = await browser.newContext()
  if (account) await attachSession(ctx, account)
  return ctx
}

export function patHeaders(acc: SeedAccount): Record<string, string> {
  return { Authorization: `Bearer ${acc.pat}` }
}

export function cookieHeaders(acc: SeedAccount): Record<string, string> {
  return { Cookie: `skillhub_sid=${acc.sid}` }
}

export interface ApiPublishOpts {
  name: string
  version?: string
  description?: string
  displayName?: string
  category?: string
  tags?: string[]
  visibility?: 'public' | 'private'
  extraFiles?: Record<string, string>
}

/** 通过真实后端 multipart 发布技能（PAT 鉴权），返回 Skill JSON */
export async function publishViaApi(
  request: APIRequestContext,
  acc: SeedAccount,
  opts: ApiPublishOpts
): Promise<Skill> {
  const version = opts.version || '1.0.0'
  const description = opts.description || `测试简介 ${opts.name}`
  const displayName = opts.displayName || opts.name
  const zip = makeSkillZip({
    name: opts.name,
    version,
    description,
    displayName,
    extraFiles: opts.extraFiles
  })
  const resp = await request.post('/api/v1/skills', {
    headers: patHeaders(acc),
    timeout: 60_000,
    multipart: {
      package: { name: `${opts.name}.zip`, mimeType: 'application/zip', buffer: zip },
      name: opts.name,
      display_name: displayName,
      description,
      version,
      category: opts.category || '',
      tags: (opts.tags || []).join(','),
      changelog: 'webtest 初始发布',
      visibility: opts.visibility || 'public'
    }
  })
  expect(resp.status(), `发布 ${opts.name} 应成功: ${await resp.text().catch(() => '')}`).toBe(200)
  const body = (await resp.json()) as { skill: Skill; warnings: string[] }
  return body.skill
}

/** 修改技能元数据（作者会话 Cookie 或 PAT 均可；默认保留标签，避免后端空 tags 清空） */
export async function setSkillMetaApi(
  request: APIRequestContext,
  acc: SeedAccount,
  skill: Skill,
  overrides: Partial<{ display_name: string; description: string; category: string; tags: string[]; visibility: string }>
): Promise<Skill> {
  const resp = await request.put(`/api/v1/skills/${skill.owner}/${skill.name}/metadata`, {
    headers: { ...cookieHeaders(acc), 'Content-Type': 'application/json' },
    data: {
      display_name: overrides.display_name ?? skill.display_name,
      description: overrides.description ?? skill.description,
      category: overrides.category ?? (skill.category_slug || skill.category),
      tags: overrides.tags ?? skill.tags ?? [],
      visibility: overrides.visibility ?? skill.visibility
    }
  })
  expect(resp.status(), `修改元数据应成功: ${await resp.text().catch(() => '')}`).toBe(200)
  return (await resp.json()) as Skill
}
