// 主题模式：默认跟随系统，手动选择持久化到 localStorage（AC1）。
import { computed, nextTick, ref, watch } from 'vue'

export type ThemeMode = 'auto' | 'light' | 'dark'

const KEY = 'skillhub-theme'

function readMode(): ThemeMode {
  try {
    const v = localStorage.getItem(KEY)
    if (v === 'light' || v === 'dark' || v === 'auto') return v
  } catch {
    // localStorage 不可用时回退跟随系统
  }
  return 'auto'
}

const mode = ref<ThemeMode>(readMode())

const systemDark =
  typeof window !== 'undefined' && typeof window.matchMedia === 'function'
    ? window.matchMedia('(prefers-color-scheme: dark)')
    : null

// 系统深浅偏好必须进 Vue 响应式源：直接读 systemDark?.matches 非响应式，
// 会导致 auto 模式下运行时切换系统主题时 computed 返回旧缓存值（M2 缺陷根因）
const systemIsDark = ref(!!systemDark?.matches)

const resolved = computed<'light' | 'dark'>(() => {
  if (mode.value === 'auto') return systemIsDark.value ? 'dark' : 'light'
  return mode.value
})

function apply() {
  const dark = resolved.value === 'dark'
  document.documentElement.classList.toggle('dark', dark)
}

watch(resolved, apply, { immediate: true })

if (systemDark) {
  // 跟随系统：系统切换时实时更新响应式偏好并应用（auto 模式立即生效）。
  // apply 经 nextTick 调度：与 watch(resolved) 同一刷新周期幂等应用，且避免在
  // 同步事件栈中抢先落盘 class（如用户随后立刻手动切模式时产生中间态闪烁）
  const handler = (e: MediaQueryListEvent) => {
    systemIsDark.value = e.matches
    if (mode.value === 'auto') nextTick(apply)
  }
  if (typeof systemDark.addEventListener === 'function') {
    systemDark.addEventListener('change', handler)
  } else if (typeof systemDark.addListener === 'function') {
    // Safari < 14 兼容
    systemDark.addListener(handler as (e: MediaQueryList) => void)
  }
}

watch(mode, (m) => {
  try {
    localStorage.setItem(KEY, m)
  } catch {
    // 忽略持久化失败
  }
})

export function useTheme() {
  function cycle() {
    mode.value = mode.value === 'auto' ? 'light' : mode.value === 'light' ? 'dark' : 'auto'
  }
  const label = computed(
    () => `主题：${mode.value === 'auto' ? '跟随系统' : mode.value === 'light' ? '浅色' : '深色'}（点击切换）`
  )
  return { mode, resolved, cycle, label }
}
