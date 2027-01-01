<template>
  <div class="markdown-body" v-html="html"></div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import MarkdownIt from 'markdown-it'
import DOMPurify from 'dompurify'
import hljs from 'highlight.js'

const props = withDefaults(defineProps<{ content?: string }>(), { content: '' })

const md: MarkdownIt = new MarkdownIt({
  html: false,
  linkify: true,
  breaks: true,
  highlight(code: string, lang: string): string {
    if (lang && hljs.getLanguage(lang)) {
      try {
        return `<pre class="hljs"><code>${hljs.highlight(code, { language: lang, ignoreIllegals: true }).value}</code></pre>`
      } catch {
        // 高亮失败退回转义
      }
    }
    return `<pre class="hljs"><code>${md.utils.escapeHtml(code)}</code></pre>`
  }
})

const html = computed(() => DOMPurify.sanitize(md.render(props.content ?? '')))
</script>

<style>
.markdown-body {
  line-height: 1.7;
  font-size: 14px;
  color: var(--ink);
  word-break: break-word;
}
.markdown-body h1,
.markdown-body h2 {
  border-bottom: 1px solid var(--line);
  padding-bottom: 6px;
}
.markdown-body h1:first-child,
.markdown-body h2:first-child {
  margin-top: 0;
}
.markdown-body pre {
  background: var(--el-fill-color-light);
  padding: 12px;
  border-radius: 6px;
  overflow: auto;
}
.markdown-body code {
  font-family: Consolas, Monaco, 'Courier New', monospace;
  font-size: 13px;
}
.markdown-body pre code {
  background: transparent;
  padding: 0;
}
.markdown-body :not(pre) > code {
  background: var(--el-fill-color-light);
  padding: 2px 5px;
  border-radius: 4px;
}
.markdown-body blockquote {
  margin: 8px 0;
  padding: 4px 12px;
  border-left: 4px solid var(--line);
  color: var(--sub);
  background: var(--el-fill-color);
}
.markdown-body table {
  border-collapse: collapse;
  margin: 8px 0;
}
.markdown-body th,
.markdown-body td {
  border: 1px solid var(--line);
  padding: 6px 10px;
}
.markdown-body img {
  max-width: 100%;
}
.markdown-body a {
  color: var(--green);
}
</style>
