import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import ElementPlus, { ElMessage } from 'element-plus'
import * as Icons from '@element-plus/icons-vue'
import CommandBox from '@/components/CommandBox.vue'

function mountBox(command = 'skillhub install alice/demo') {
  return mount(CommandBox, {
    props: { command },
    global: { plugins: [ElementPlus], components: { ...Icons } }
  })
}

describe('CommandBox 复制失败手选兜底（AC1）', () => {
  beforeEach(() => {
    document.body.querySelectorAll('textarea').forEach((n) => n.remove())
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('剪贴板与 execCommand 均失败：提示手动选择、清理临时节点、命令文本保留', async () => {
    Object.defineProperty(navigator, 'clipboard', {
      value: { writeText: vi.fn().mockRejectedValue(new Error('denied')) },
      configurable: true
    })
    document.execCommand = vi.fn().mockReturnValue(false) as unknown as typeof document.execCommand
    const errorSpy = vi.spyOn(ElMessage, 'error').mockImplementation(() => ({}) as never)
    const successSpy = vi.spyOn(ElMessage, 'success').mockImplementation(() => ({}) as never)

    const wrapper = mountBox('skillhub install alice/demo')
    await wrapper.find('.copy-btn').trigger('click')
    await flushPromises()

    expect(errorSpy).toHaveBeenCalledTimes(1)
    expect(String(errorSpy.mock.calls[0][0])).toContain('手动选择')
    expect(successSpy).not.toHaveBeenCalled()
    expect(document.body.querySelector('textarea')).toBeNull()
    expect(wrapper.find('.command-text').text()).toBe('skillhub install alice/demo')
  })

  it('execCommand 抛异常：同样走手选兜底提示且不残留 DOM', async () => {
    Object.defineProperty(navigator, 'clipboard', {
      value: { writeText: vi.fn().mockRejectedValue(new Error('denied')) },
      configurable: true
    })
    document.execCommand = vi.fn(() => {
      throw new Error('unsupported')
    }) as unknown as typeof document.execCommand
    const errorSpy = vi.spyOn(ElMessage, 'error').mockImplementation(() => ({}) as never)

    const wrapper = mountBox('git clone http://example/git/a/b.git')
    await wrapper.find('.copy-btn').trigger('click')
    await flushPromises()

    expect(errorSpy).toHaveBeenCalledTimes(1)
    expect(document.body.querySelector('textarea')).toBeNull()
    expect(wrapper.find('.command-text').text()).toContain('git clone http://example/git/a/b.git')
  })
})
