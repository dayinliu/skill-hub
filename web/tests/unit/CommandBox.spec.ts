import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import ElementPlus, { ElMessage } from 'element-plus'
import * as Icons from '@element-plus/icons-vue'
import CommandBox from '@/components/CommandBox.vue'

function mountBox(command = 'skillhub install alice/demo-skill') {
  return mount(CommandBox, {
    props: { command },
    global: { plugins: [ElementPlus], components: { ...Icons } }
  })
}

beforeEach(() => {
  if (!(globalThis as Record<string, unknown>).ResizeObserver) {
    class RO {
      observe() {}
      unobserve() {}
      disconnect() {}
    }
    ;(globalThis as unknown as { ResizeObserver: unknown }).ResizeObserver = RO
  }
  // jsdom 没有 clipboard API，按用例注入
  Object.defineProperty(navigator, 'clipboard', {
    value: { writeText: vi.fn() },
    configurable: true
  })
})

afterEach(() => {
  vi.restoreAllMocks()
})

describe('CommandBox 组件', () => {
  it('渲染命令文本', () => {
    const wrapper = mountBox('git clone http://x/y.git')
    expect(wrapper.find('.command-text').text()).toBe('git clone http://x/y.git')
    expect(wrapper.find('.copy-btn').exists()).toBe(true)
  })

  it('点击复制：调用 navigator.clipboard.writeText 并提示成功', async () => {
    const writeText = vi.fn<(t: string) => Promise<void>>().mockResolvedValue(undefined)
    Object.defineProperty(navigator, 'clipboard', { value: { writeText }, configurable: true })
    const successSpy = vi.spyOn(ElMessage, 'success').mockImplementation(() => ({}) as never)

    const wrapper = mountBox('skillhub install a/b')
    await wrapper.find('.copy-btn').trigger('click')
    await flushPromises()

    expect(writeText).toHaveBeenCalledTimes(1)
    expect(writeText).toHaveBeenCalledWith('skillhub install a/b')
    expect(successSpy).toHaveBeenCalledTimes(1)
    expect(successSpy.mock.calls[0][0]).toBe('已复制到剪贴板')
  })

  it('clipboard 不可用时回退 textarea + execCommand，且临时节点被清理', async () => {
    const writeText = vi.fn().mockRejectedValue(new Error('denied'))
    Object.defineProperty(navigator, 'clipboard', { value: { writeText }, configurable: true })
    const execCommand = vi.fn().mockReturnValue(true)
    document.execCommand = execCommand as unknown as typeof document.execCommand
    const successSpy = vi.spyOn(ElMessage, 'success').mockImplementation(() => ({}) as never)

    const wrapper = mountBox('fallback-cmd')
    await wrapper.find('.copy-btn').trigger('click')
    await flushPromises()

    expect(writeText).toHaveBeenCalledTimes(1)
    expect(execCommand).toHaveBeenCalledWith('copy')
    // 回退路径同样提示成功
    expect(successSpy).toHaveBeenCalledTimes(1)
    // 临时的 textarea 已从 body 移除
    expect(document.body.querySelector('textarea')).toBeNull()
  })

  it('props 更新后命令文本同步更新', async () => {
    const wrapper = mountBox('cmd-1')
    expect(wrapper.find('.command-text').text()).toBe('cmd-1')
    await wrapper.setProps({ command: 'cmd-2' })
    expect(wrapper.find('.command-text').text()).toBe('cmd-2')
  })
})
