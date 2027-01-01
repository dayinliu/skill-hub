import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { mount, flushPromises, type VueWrapper } from '@vue/test-utils'
import { createRouter, createMemoryHistory } from 'vue-router'
import ElementPlus, { ElMessage } from 'element-plus'
import * as Icons from '@element-plus/icons-vue'
import Upload from '@/views/Upload.vue'

const skillsMock = vi.hoisted(() => ({
  uploadSkill: vi.fn(),
  getCategories: vi.fn()
}))

vi.mock('@/api/skills', () => skillsMock)

function crc32Local(buf: Uint8Array): number {
  let c = 0xffffffff
  for (let i = 0; i < buf.length; i++) {
    c ^= buf[i]
    for (let k = 0; k < 8; k++) c = (c >>> 1) ^ (c & 1 ? 0xedb88320 : 0)
  }
  return (c ^ 0xffffffff) >>> 0
}

function u16(arr: number[], v: number) {
  arr.push(v & 0xff, (v >> 8) & 0xff)
}
function u32(arr: number[], v: number) {
  arr.push(v & 0xff, (v >> 8) & 0xff, (v >>> 16) & 0xff, (v >>> 24) & 0xff)
}

/** 构造 stored（method=0）最小 zip，避免测试环境解压流差异 */
function makeStoredZip(name: string, version = '1.2.3', description = '包内简介'): Uint8Array {
  const md = `---\nname: ${name}\ndisplay_name: 包内显示名\ndescription: ${description}\nversion: ${version}\n---\n# ${name}\n`
  const data = new TextEncoder().encode(md)
  const nameBytes = new TextEncoder().encode('SKILL.md')
  const crc = crc32Local(data)
  const local: number[] = []
  u32(local, 0x04034b50)
  u16(local, 20); u16(local, 0); u16(local, 0); u16(local, 0); u16(local, 0)
  u32(local, crc); u32(local, data.length); u32(local, data.length)
  u16(local, nameBytes.length); u16(local, 0)
  const central: number[] = []
  u32(central, 0x02014b50)
  u16(central, 20); u16(central, 20); u16(central, 0); u16(central, 0)
  u16(central, 0); u16(central, 0)
  u32(central, crc); u32(central, data.length); u32(central, data.length)
  u16(central, nameBytes.length); u16(central, 0); u16(central, 0)
  u16(central, 0); u16(central, 0); u32(central, 0); u32(central, 0)
  const eocd: number[] = []
  u32(eocd, 0x06054b50); u16(eocd, 0); u16(eocd, 0)
  u16(eocd, 1); u16(eocd, 1); u32(eocd, central.length); u32(eocd, local.length + nameBytes.length + data.length); u16(eocd, 0)
  return new Uint8Array([...local, ...nameBytes, ...data, ...central, ...nameBytes, ...eocd])
}

function deferred<T>() {
  let resolve!: (v: T) => void
  let reject!: (e: unknown) => void
  const promise = new Promise<T>((res, rej) => { resolve = res; reject = rej })
  return { promise, resolve, reject }
}

async function mountUpload() {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/upload', component: Upload },
      { path: '/skills/:owner/:name', component: { template: '<div />' } }
    ]
  })
  await router.push('/upload')
  await router.isReady()
  const wrapper = mount(Upload, { global: { plugins: [router, ElementPlus], components: { ...Icons } } })
  await flushPromises()
  return { wrapper, router }
}

async function selectPackage(wrapper: VueWrapper, zipName = 'pkg.zip', skillName = 'my-skill') {
  const bytes = makeStoredZip(skillName)
  const file = new File([bytes], zipName, { type: 'application/zip' })
  const input = wrapper.find('input[type="file"]')
  Object.defineProperty(input.element, 'files', { value: [file], configurable: true })
  await input.trigger('change')
  await flushPromises()
  return file
}

describe('Upload 三段式发布（选包 → 元数据 → 预览确认）', () => {
  let wrapper: VueWrapper | undefined
  beforeEach(() => {
    vi.clearAllMocks()
    skillsMock.getCategories.mockResolvedValue([{ id: 1, slug: 'dev', name: '开发工具' }])
    vi.spyOn(ElMessage, 'success').mockImplementation(() => ({}) as never)
    vi.spyOn(ElMessage, 'warning').mockImplementation(() => ({}) as never)
  })
  afterEach(() => {
    wrapper?.unmount()
    wrapper = undefined
    vi.restoreAllMocks()
  })

  it('三段进度与预览确认区齐全，未选包时不发请求', async () => {
    const m = await mountUpload()
    wrapper = m.wrapper
    const steps = wrapper.findAll('.el-step__title').map((s) => s.text())
    expect(steps).toEqual(['选择技能包', '填写元数据', '预览确认'])
    expect(wrapper.find('.publish-row').text()).toContain('请先在第一步选择技能包')
    await wrapper.find('.publish-row button').trigger('click')
    await flushPromises()
    expect(skillsMock.uploadSkill).not.toHaveBeenCalled()
    expect(ElMessage.warning).toHaveBeenCalled()
  })

  it('选包解析 frontmatter 预填并进入预览确认；改元数据/可见性后包文件不丢', async () => {
    const m = await mountUpload()
    wrapper = m.wrapper
    await selectPackage(wrapper, 'my-skill.zip', 'my-skill')
    expect((wrapper.find('input[placeholder="小写字母数字连字符，如 my-skill"]').element as HTMLInputElement).value).toBe('my-skill')
    expect((wrapper.find('input[placeholder="X.Y.Z，如 1.0.0"]').element as HTMLInputElement).value).toBe('1.2.3')
    expect((wrapper.find('textarea[placeholder="技能简介"]').element as HTMLTextAreaElement).value).toBe('包内简介')

    const desc = wrapper.find('textarea[placeholder="技能简介"]')
    await desc.setValue('手改简介保留')
    const tagsInput = wrapper.find('input[placeholder="多个标签用英文逗号分隔，如 cli,tools"]')
    await tagsInput.setValue('cli,dev')
    const privateRadio = wrapper.findAll('.el-radio').find((r) => r.text() === '私有')!
    await privateRadio.find('input[type="radio"]').setValue(true)
    await flushPromises()

    const preview = wrapper.find('.preview-grid').text()
    expect(preview).toContain('my-skill.zip')
    expect(preview).toContain('手改简介保留')
    expect(preview).toContain('cli,dev')
    expect(preview).toContain('私有')
    expect(wrapper.find('.step-card').text()).toContain('my-skill.zip')
  })

  it('防重复提交：请求未结束时原生 click 不会二次调用 uploadSkill', async () => {
    const d = deferred<{ skill: { owner: string; name: string }; warnings: string[] }>()
    skillsMock.uploadSkill.mockReturnValue(d.promise)
    const m = await mountUpload()
    wrapper = m.wrapper
    await selectPackage(wrapper)

    const btn = wrapper.find('.publish-row button').element as HTMLButtonElement
    btn.click()
    await flushPromises()
    expect(skillsMock.uploadSkill).toHaveBeenCalledTimes(1)
    btn.click()
    btn.click()
    await flushPromises()
    expect(skillsMock.uploadSkill).toHaveBeenCalledTimes(1)

    d.resolve({ skill: { owner: 'u', name: 'my-skill' }, warnings: [] })
    await flushPromises()
    expect(m.router.currentRoute.value.fullPath).toBe('/skills/u/my-skill')
  })

  it('异步 validate 完成前同步双击（不 flush 间隔）也只提交一次 uploadSkill', async () => {
    const d = deferred<{ skill: { owner: string; name: string }; warnings: string[] }>()
    skillsMock.uploadSkill
      .mockReturnValueOnce(d.promise)
      .mockResolvedValueOnce({ skill: { owner: 'u', name: 'my-skill' }, warnings: [] })
    const m = await mountUpload()
    wrapper = m.wrapper
    await selectPackage(wrapper)

    const btn = wrapper.find('.publish-row button').element as HTMLButtonElement
    // 连续同步派发两次原生点击，模拟双击落在 await validate() 之前的同一事件窗口
    btn.click()
    btn.click()
    await flushPromises()
    expect(skillsMock.uploadSkill).toHaveBeenCalledTimes(1)

    d.reject(new Error('500'))
    await flushPromises()
    // 失败后 submitting 复位，可再次点击重试
    btn.click()
    await flushPromises()
    expect(skillsMock.uploadSkill).toHaveBeenCalledTimes(2)
    expect(m.router.currentRoute.value.fullPath).toBe('/skills/u/my-skill')
  })

  it('发布失败保留已选文件与表单内容，可再次点击重试成功', async () => {
    skillsMock.uploadSkill
      .mockRejectedValueOnce(new Error('500'))
      .mockResolvedValueOnce({ skill: { owner: 'u', name: 'my-skill' }, warnings: [] })
    const m = await mountUpload()
    wrapper = m.wrapper
    await selectPackage(wrapper, 'my-skill.zip')

    await wrapper.find('.publish-row button').trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('发布失败，请检查信息或网络后重试')
    expect(wrapper.find('.preview-grid').text()).toContain('my-skill.zip')
    expect(wrapper.find('.preview-grid').text()).toContain('my-skill')
    expect(m.router.currentRoute.value.fullPath).toBe('/upload')

    await wrapper.find('.publish-row button').trigger('click')
    await flushPromises()
    expect(skillsMock.uploadSkill).toHaveBeenCalledTimes(2)
    expect(m.router.currentRoute.value.fullPath).toBe('/skills/u/my-skill')
  })

  it('提交 FormData 带 package/name/version/visibility 字段', async () => {
    skillsMock.uploadSkill.mockResolvedValue({ skill: { owner: 'u', name: 'my-skill' }, warnings: [] })
    const m = await mountUpload()
    wrapper = m.wrapper
    await selectPackage(wrapper)
    await wrapper.find('.publish-row button').trigger('click')
    await flushPromises()
    const fd = skillsMock.uploadSkill.mock.calls[0][0] as FormData
    expect(fd.get('name')).toBe('my-skill')
    expect(fd.get('version')).toBe('1.2.3')
    expect(fd.get('visibility')).toBe('public')
    expect(fd.get('package')).toBeTruthy()
  })
})
