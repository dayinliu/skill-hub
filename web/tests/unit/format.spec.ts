import { describe, expect, it } from 'vitest'
import { formatDate, formatBytes } from '@/utils/format'

// format.ts 纯函数测试：不依赖组件/网络，覆盖空值、非法值与单位边界
describe('formatDate', () => {
  it('空值（null/undefined/空串）返回 "-"', () => {
    expect(formatDate(null)).toBe('-')
    expect(formatDate(undefined)).toBe('-')
    expect(formatDate('')).toBe('-')
  })

  it('非法日期字符串原样返回', () => {
    expect(formatDate('not-a-date')).toBe('not-a-date')
    expect(formatDate('2024-13-45 99:99')).toBe('2024-13-45 99:99')
  })

  it('合法 ISO 日期按 zh-CN、24 小时制格式化', () => {
    // 本地时间构造，再转 ISO（UTC），实现内部 new Date 解析回同一时刻
    const d = new Date(2024, 0, 15, 8, 30, 5)
    const out = formatDate(d.toISOString())
    expect(out).toMatch(/^\d{4}\/\d{1,2}\/\d{1,2} \d{2}:\d{2}:\d{2}$/)
    // 与同一 locale 的标准输出一致（时区无关：两者解析的是同一时刻）
    expect(out).toBe(d.toLocaleString('zh-CN', { hour12: false }))
  })

  it('带时区偏移的合法值也能格式化', () => {
    const out = formatDate('2024-06-01T10:00:00+08:00')
    expect(out).toMatch(/^\d{4}\/\d{1,2}\/\d{1,2} \d{2}:\d{2}:\d{2}$/)
  })
})

describe('formatBytes', () => {
  it('null / NaN 返回 "-"', () => {
    expect(formatBytes(null)).toBe('-')
    expect(formatBytes(undefined)).toBe('-')
    expect(formatBytes(NaN)).toBe('-')
  })

  it('小于 1024 直接显示 B', () => {
    expect(formatBytes(0)).toBe('0 B')
    expect(formatBytes(1)).toBe('1 B')
    expect(formatBytes(512)).toBe('512 B')
    expect(formatBytes(1023)).toBe('1023 B')
  })

  it('KB 边界', () => {
    expect(formatBytes(1024)).toBe('1.0 KB')
    expect(formatBytes(1536)).toBe('1.5 KB')
    expect(formatBytes(1024 * 1024 - 1)).toBe('1024.0 KB')
  })

  it('MB / GB 边界', () => {
    expect(formatBytes(1024 * 1024)).toBe('1.0 MB')
    expect(formatBytes(1024 * 1024 * 5)).toBe('5.0 MB')
    expect(formatBytes(1024 ** 3)).toBe('1.0 GB')
    expect(formatBytes(1024 ** 3 + 1024 ** 2 * 512)).toBe('1.5 GB')
  })

  it('TB 及超大值封顶 TB 单位', () => {
    expect(formatBytes(1024 ** 4)).toBe('1.0 TB')
    expect(formatBytes(2 * 1024 ** 4)).toBe('2.0 TB')
    // 超过 TB 后不再继续换算（units 数组到 TB 为止）
    expect(formatBytes(1024 ** 5)).toBe('1024.0 TB')
    expect(formatBytes(Number.MAX_SAFE_INTEGER)).toMatch(/ TB$/)
  })
})
