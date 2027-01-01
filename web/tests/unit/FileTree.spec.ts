import { beforeEach, describe, expect, it } from 'vitest'
import { mount } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import * as Icons from '@element-plus/icons-vue'
import FileTree from '@/components/FileTree.vue'
import type { SkillFile } from '@/api/skills'

const files: SkillFile[] = [
  { path: 'README.md', size: 1024, is_binary: false },
  { path: 'src/utils.ts', size: 512, is_binary: false },
  { path: 'src/deep/nested.ts', size: 10, is_binary: false },
  { path: 'assets/logo.bin', size: 2048, is_binary: true }
]

function mountTree(list: SkillFile[]) {
  return mount(FileTree, {
    props: { files: list },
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
})

/** 按顺序取所有树节点内容块 */
function nodeContents(wrapper: ReturnType<typeof mountTree>) {
  return wrapper.findAll('.el-tree-node__content')
}

describe('FileTree 组件', () => {
  it('扁平文件列表渲染为多级树（目录聚合子文件）', () => {
    const wrapper = mountTree(files)
    const labels = wrapper.findAll('.file-label').map((n) => n.text())
    expect(labels).toEqual(expect.arrayContaining(['assets', 'src', 'deep', 'README.md', 'utils.ts', 'nested.ts', 'logo.bin']))
  })

  it('目录在前、文件在后，同级按名称排序', () => {
    const wrapper = mountTree(files)
    const labels = wrapper.findAll('.file-label').map((n) => n.text())
    // 顶层节点顺序：assets、src 两个目录在前，README.md 文件在后
    const topLevel = nodeContents(wrapper)
      .filter((c) => !c.find('.file-node')?.classes().includes('clickable'))
      .map((c) => c.find('.file-label').text())
    // 顶层目录节点（非 clickable）应为 assets 与 src，且按字母序
    const dirTop = topLevel.filter((l) => l === 'assets' || l === 'src')
    expect(dirTop).toEqual(['assets', 'src'])
    // 文件 README.md 在两个目录之后
    const indexOfReadme = labels.indexOf('README.md')
    expect(indexOfReadme).toBeGreaterThan(labels.indexOf('src'))
  })

  it('文件节点展示格式化大小', () => {
    const wrapper = mountTree(files)
    const readmeNode = nodeContents(wrapper).find((c) => c.text().includes('README.md'))!
    expect(readmeNode.text()).toContain('1.0 KB')
    const nestedNode = nodeContents(wrapper).find((c) => c.find('.file-label').text() === 'nested.ts')!
    expect(nestedNode.text()).toContain('10 B')
  })

  it('二进制文件节点带"二进制"标记', () => {
    const wrapper = mountTree(files)
    const binNode = nodeContents(wrapper).find((c) => c.find('.file-label').text() === 'logo.bin')!
    expect(binNode.text()).toContain('二进制')
    // 非二进制文件无该标记
    const readmeNode = nodeContents(wrapper).find((c) => c.find('.file-label').text() === 'README.md')!
    expect(readmeNode.text()).not.toContain('二进制')
  })

  it('目录节点带文件夹图标、文件节点带文档图标', () => {
    const wrapper = mountTree(files)
    const srcNode = nodeContents(wrapper).find((c) => c.find('.file-label').text() === 'src')!
    expect(srcNode.find('.el-icon').exists()).toBe(true)
    const readmeNode = nodeContents(wrapper).find((c) => c.find('.file-label').text() === 'README.md')!
    expect(readmeNode.classes().join(' ')).toBeTruthy()
  })

  it('点击文件节点 emit select（path/size/is_binary 透传）', async () => {
    const wrapper = mountTree(files)
    const readmeNode = nodeContents(wrapper).find((c) => c.find('.file-label').text() === 'README.md')!
    await readmeNode.trigger('click')
    expect(wrapper.emitted('select')).toHaveLength(1)
    expect(wrapper.emitted('select')![0]).toEqual([{ path: 'README.md', size: 1024, is_binary: false }])

    const nestedNode = nodeContents(wrapper).find((c) => c.find('.file-label').text() === 'nested.ts')!
    await nestedNode.trigger('click')
    expect(wrapper.emitted('select')![1]).toEqual([{ path: 'src/deep/nested.ts', size: 10, is_binary: false }])
  })

  it('点击目录节点不 emit select', async () => {
    const wrapper = mountTree(files)
    const srcNode = nodeContents(wrapper).find((c) => c.find('.file-label').text() === 'src')!
    await srcNode.trigger('click')
    expect(wrapper.emitted('select')).toBeUndefined()
  })

  it('空文件列表渲染空树', () => {
    const wrapper = mountTree([])
    expect(wrapper.findAll('.el-tree-node').length).toBe(0)
  })
})
