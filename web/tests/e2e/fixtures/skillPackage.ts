// 技能包 fixture：仅用 Node 内置库（node:zlib）在内存中构造合法 zip。
// 后端 pkg.Ingest 要求：zip/tgz 内 SKILL.md 位于根目录或唯一顶层目录，
// frontmatter.name/description 必填（agentskills.io 规范）。
import { deflateRawSync, crc32 } from 'node:zlib'

interface ZipEntry {
  name: string
  data: Buffer
}

function u16(buf: number[], v: number) {
  buf.push(v & 0xff, (v >> 8) & 0xff)
}

function u32(buf: number[], v: number) {
  buf.push(v & 0xff, (v >> 8) & 0xff, (v >> 16) & 0xff, (v >>> 24) & 0xff)
}

/**
 * 构造一个最小合法 ZIP（deflate 压缩）。
 * 结构：[Local File Header + 数据]×N + Central Directory + EOCD，
 * 兼容 Go archive/zip 与前端 el-upload 的解析路径。
 */
export function buildZip(entries: ZipEntry[]): Buffer {
  const local: number[] = []
  const central: number[] = []
  let offset = 0

  for (const e of entries) {
    const nameBytes = Buffer.from(e.name, 'utf8')
    const compressed = deflateRawSync(e.data)
    const crc = crc32(e.data)

    // Local File Header (30 bytes)
    u32(local, 0x04034b50)
    u16(local, 20) // version needed
    u16(local, 0) // flags
    u16(local, 8) // method = deflate
    u16(local, 0) // mod time
    u16(local, 0) // mod date
    u32(local, crc)
    u32(local, compressed.length)
    u32(local, e.data.length)
    u16(local, nameBytes.length)
    u16(local, 0) // extra len
    local.push(...nameBytes)
    local.push(...compressed)

    // Central Directory Header (46 bytes)
    u32(central, 0x02014b50)
    u16(central, 20) // version made by
    u16(central, 20) // version needed
    u16(central, 0) // flags
    u16(central, 8) // method
    u16(central, 0) // mod time
    u16(central, 0) // mod date
    u32(central, crc)
    u32(central, compressed.length)
    u32(central, e.data.length)
    u16(central, nameBytes.length)
    u16(central, 0) // extra len
    u16(central, 0) // comment len
    u16(central, 0) // disk start
    u16(central, 0) // internal attrs
    u32(central, 0) // external attrs
    u32(central, offset)
    central.push(...nameBytes)

    offset += 30 + nameBytes.length + compressed.length
  }

  const eocd: number[] = []
  u32(eocd, 0x06054b50)
  u16(eocd, 0) // disk
  u16(eocd, 0) // cd start disk
  u16(eocd, entries.length)
  u16(eocd, entries.length)
  u32(eocd, central.length)
  u32(eocd, offset)
  u16(eocd, 0) // comment len

  return Buffer.concat([Buffer.from(local), Buffer.from(central), Buffer.from(eocd)])
}

export interface SkillPackageOptions {
  /** frontmatter.name 与表单技能名（须符合 ^[a-z0-9][a-z0-9-]*[a-z0-9]$） */
  name: string
  version?: string
  description?: string
  displayName?: string
  /** 额外包内文件（相对路径） */
  extraFiles?: Record<string, string>
}

/**
 * 生成合法技能包 zip：SKILL.md 位于根目录 + 一个子目录文件（供文件树展示）。
 * 返回 Buffer 供 page.setInputFiles 直接以内存方式注入。
 */
export function makeSkillZip(opts: SkillPackageOptions): Buffer {
  const { name, version = '1.0.0', description = 'e2e 测试自动生成的技能包', displayName, extraFiles = {} } = opts
  const skillMd = [
    '---',
    `name: ${name}`,
    displayName ? `display_name: ${displayName}` : null,
    `description: ${description}`,
    `version: ${version}`,
    '---',
    '',
    `# ${name}`,
    '',
    '这是 e2e fixture 生成的 SKILL.md 正文。',
    '',
    '## 用法',
    '',
    '```bash',
    `skillhub install test-owner/${name}`,
    '```',
    ''
  ]
    .filter((l) => l !== null)
    .join('\n')

  const entries: ZipEntry[] = [
    { name: 'SKILL.md', data: Buffer.from(skillMd, 'utf8') },
    { name: 'docs/guide.md', data: Buffer.from('# 指南\n\n随包附带的子目录文档。\n', 'utf8') },
    ...Object.entries(extraFiles).map(([k, v]) => ({ name: k, data: Buffer.from(v, 'utf8') }))
  ]
  return buildZip(entries)
}
