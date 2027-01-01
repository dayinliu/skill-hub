import { describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import MarkdownView from '@/components/MarkdownView.vue'

function render(content: string) {
  return mount(MarkdownView, { props: { content } })
}

describe('MarkdownView 组件', () => {
  it('渲染标题、段落与列表', () => {
    const wrapper = render('# 主标题\n\n正文段落\n\n- 甲\n- 乙')
    expect(wrapper.find('h1').text()).toBe('主标题')
    expect(wrapper.find('p').text()).toContain('正文段落')
    expect(wrapper.findAll('li').map((n) => n.text())).toEqual(['甲', '乙'])
  })

  it('渲染二级标题、加粗与行内代码', () => {
    const wrapper = render('## 小节\n\n**加粗** 与 `code` 文本')
    expect(wrapper.find('h2').text()).toBe('小节')
    expect(wrapper.find('strong').text()).toBe('加粗')
    expect(wrapper.find('code').text()).toBe('code')
  })

  it('代码块带 hljs 高亮容器', () => {
    const wrapper = render('```js\nconst answer = 42\n```')
    const pre = wrapper.find('pre.hljs')
    expect(pre.exists()).toBe(true)
    expect(pre.find('code').text()).toContain('const answer = 42')
  })

  it('markdown 链接正常渲染且带 href', () => {
    const wrapper = render('[官网](https://example.com)')
    const a = wrapper.find('a')
    expect(a.exists()).toBe(true)
    expect(a.attributes('href')).toBe('https://example.com')
  })

  it('linkify：裸 URL 自动转链接', () => {
    const wrapper = render('访问 https://example.com 了解更多')
    const a = wrapper.find('a')
    expect(a.exists()).toBe(true)
    expect(a.attributes('href')).toContain('https://example.com')
  })

  it('XSS：raw <script> 标签不被当作 HTML 执行/插入 DOM', () => {
    const wrapper = render('<script>alert(1)</script>safe')
    expect(wrapper.find('script').exists()).toBe(false)
    // html:false 下 raw HTML 被转义为纯文本，不产生可执行节点
    expect(wrapper.html()).not.toContain('<script')
  })

  it('XSS：img onerror 属性被过滤，payload 未执行', () => {
    ;(window as unknown as Record<string, unknown>).__xss = undefined
    const wrapper = render('<img src=x onerror="window.__xss=1">')
    expect(wrapper.find('img[onerror]').exists()).toBe(false)
    expect((window as unknown as Record<string, unknown>).__xss).toBeUndefined()
  })

  it('XSS：javascript: 协议链接被清除', () => {
    const wrapper = render('[click](javascript:alert(1))')
    const hrefs = wrapper.findAll('a').map((a) => a.attributes('href') || '')
    expect(hrefs.some((h) => h.toLowerCase().startsWith('javascript:'))).toBe(false)
  })

  it('XSS：iframe/事件注入组合被 DOMPurify 过滤', () => {
    const wrapper = render('<iframe src="evil"></iframe><div onclick="alert(1)">x</div>')
    expect(wrapper.find('iframe').exists()).toBe(false)
    expect(wrapper.find('[onclick]').exists()).toBe(false)
  })

  it('content 为空/undefined/缺省时渲染空容器，且无 Vue prop 警告', () => {
    // 源码已将 content 改为可选 prop（withDefaults 默认 ''）：
    // 此前传 undefined 会触发 "Invalid prop ... Expected String" 的 Vue 运行时警告，现应消除
    const warnSpy = vi.spyOn(console, 'warn').mockImplementation(() => {})
    try {
      const w1 = render('')
      expect(w1.find('.markdown-body').exists()).toBe(true)
      const w2 = mount(MarkdownView, { props: { content: undefined } })
      expect(w2.find('.markdown-body').exists()).toBe(true)
      // 完全省略 prop → 使用默认 ''
      const w3 = mount(MarkdownView, { props: {} })
      expect(w3.find('.markdown-body').exists()).toBe(true)
      expect(warnSpy).not.toHaveBeenCalled()
    } finally {
      warnSpy.mockRestore()
    }
  })

  it('表格渲染', () => {
    const wrapper = render('| a | b |\n| - | - |\n| 1 | 2 |')
    expect(wrapper.find('table').exists()).toBe(true)
    expect(wrapper.findAll('td').map((n) => n.text())).toEqual(['1', '2'])
  })
})
