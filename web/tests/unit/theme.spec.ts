import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { nextTick } from 'vue'

type ThemeModule = typeof import('@/composables/theme')

function setupMatchMedia(initialDark: boolean) {
  let matches = initialDark
  const listeners = new Set<(e: { matches: boolean }) => void>()
  const mql = {
    get matches() {
      return matches
    },
    media: '(prefers-color-scheme: dark)',
    addEventListener: (_type: string, cb: (e: { matches: boolean }) => void) => listeners.add(cb),
    removeEventListener: (_type: string, cb: (e: { matches: boolean }) => void) => listeners.delete(cb)
  }
  Object.defineProperty(window, 'matchMedia', {
    value: vi.fn().mockReturnValue(mql),
    configurable: true
  })
  return {
    setDark(v: boolean) {
      matches = v
      listeners.forEach((cb) => cb({ matches: v }))
    }
  }
}

async function loadTheme(initialDark = false, stored?: string): Promise<{ mod: ThemeModule; sys: ReturnType<typeof setupMatchMedia> }> {
  vi.resetModules()
  localStorage.clear()
  if (stored !== undefined) localStorage.setItem('skillhub-theme', stored)
  document.documentElement.classList.remove('dark')
  const sys = setupMatchMedia(initialDark)
  const mod = await import('@/composables/theme')
  return { mod, sys }
}

describe('主题 composable（AC1：默认跟随系统、手动持久化）', () => {
  beforeEach(() => {
    localStorage.clear()
    document.documentElement.classList.remove('dark')
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('默认 auto 且系统浅色 → resolved=light、不挂 html.dark', async () => {
    const { mod } = await loadTheme(false)
    const t = mod.useTheme()
    expect(t.mode.value).toBe('auto')
    expect(t.resolved.value).toBe('light')
    expect(document.documentElement.classList.contains('dark')).toBe(false)
  })

  it('默认 auto 且系统深色 → resolved=dark、挂 html.dark', async () => {
    const { mod } = await loadTheme(true)
    const t = mod.useTheme()
    expect(t.mode.value).toBe('auto')
    expect(t.resolved.value).toBe('dark')
    expect(document.documentElement.classList.contains('dark')).toBe(true)
  })

  it('auto 模式下触发 matchMedia change 后 resolved 与 html.dark 立即实时切换（不经 cycle/reload）', async () => {
    const { mod, sys } = await loadTheme(false)
    const t = mod.useTheme()
    expect(t.mode.value).toBe('auto')
    expect(t.resolved.value).toBe('light')
    expect(document.documentElement.classList.contains('dark')).toBe(false)

    sys.setDark(true)
    await nextTick()
    await nextTick()
    expect(t.mode.value).toBe('auto')
    expect(t.resolved.value).toBe('dark')
    expect(document.documentElement.classList.contains('dark')).toBe(true)

    sys.setDark(false)
    await nextTick()
    await nextTick()
    expect(t.mode.value).toBe('auto')
    expect(t.resolved.value).toBe('light')
    expect(document.documentElement.classList.contains('dark')).toBe(false)
  })

  it('手动模式固定不随系统 matchMedia change 变化；回到 auto 立即跟随最新偏好', async () => {
    const { mod, sys } = await loadTheme(false)
    const t = mod.useTheme()
    expect(t.resolved.value).toBe('light')
    sys.setDark(true)
    await nextTick()
    await nextTick()
    expect(t.mode.value).toBe('auto')
    expect(t.resolved.value).toBe('dark')
    expect(document.documentElement.classList.contains('dark')).toBe(true)

    t.cycle() // auto -> light：手动锁定浅色，不受当前系统深色影响
    await nextTick()
    expect(t.mode.value).toBe('light')
    expect(t.resolved.value).toBe('light')
    expect(document.documentElement.classList.contains('dark')).toBe(false)

    sys.setDark(false)
    await nextTick()
    expect(t.resolved.value).toBe('light')
    expect(document.documentElement.classList.contains('dark')).toBe(false)
    sys.setDark(true)
    await nextTick()
    expect(t.resolved.value).toBe('light')
    expect(document.documentElement.classList.contains('dark')).toBe(false)

    t.cycle() // light -> dark
    await nextTick()
    expect(t.resolved.value).toBe('dark')
    expect(document.documentElement.classList.contains('dark')).toBe(true)

    sys.setDark(false)
    t.cycle() // dark -> auto：回到跟随系统并解析最新浅色偏好
    await nextTick()
    expect(t.mode.value).toBe('auto')
    expect(t.resolved.value).toBe('light')
    expect(document.documentElement.classList.contains('dark')).toBe(false)
  })

  it('cycle 按 auto → light → dark → auto 切换并写入 localStorage', async () => {
    const { mod } = await loadTheme(false)
    const t = mod.useTheme()
    t.cycle()
    await vi.waitFor(() => expect(localStorage.getItem('skillhub-theme')).toBe('light'))
    expect(t.label.value).toContain('浅色')

    t.cycle()
    await vi.waitFor(() => expect(localStorage.getItem('skillhub-theme')).toBe('dark'))
    expect(document.documentElement.classList.contains('dark')).toBe(true)
    expect(t.label.value).toContain('深色')

    t.cycle()
    await vi.waitFor(() => expect(localStorage.getItem('skillhub-theme')).toBe('auto'))
    expect(t.label.value).toContain('跟随系统')
  })

  it('重新加载模块时读取持久化的 dark（即使系统为浅色）', async () => {
    const { mod } = await loadTheme(false, 'dark')
    const t = mod.useTheme()
    expect(t.mode.value).toBe('dark')
    expect(t.resolved.value).toBe('dark')
    expect(document.documentElement.classList.contains('dark')).toBe(true)
  })

  it('持久化的 light 覆盖系统深色；非法存储值回退 auto', async () => {
    const first = await loadTheme(true, 'light')
    expect(first.mod.useTheme().resolved.value).toBe('light')
    expect(document.documentElement.classList.contains('dark')).toBe(false)

    const bad = await loadTheme(true, 'neon')
    expect(bad.mod.useTheme().mode.value).toBe('auto')
    expect(bad.mod.useTheme().resolved.value).toBe('dark')
  })

  it('localStorage 抛错时回退跟随系统且不崩溃', async () => {
    vi.resetModules()
    document.documentElement.classList.remove('dark')
    setupMatchMedia(true)
    const getSpy = vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => {
      throw new Error('denied')
    })
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new Error('denied')
    })
    const mod: ThemeModule = await import('@/composables/theme')
    const t = mod.useTheme()
    expect(t.mode.value).toBe('auto')
    expect(t.resolved.value).toBe('dark')
    t.cycle()
    expect(t.mode.value).toBe('light')
    getSpy.mockRestore()
  })
})
