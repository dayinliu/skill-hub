<template>
  <div class="command-box">
    <code class="command-text">{{ command }}</code>
    <el-button size="small" text type="primary" class="copy-btn" @click="copy">
      <el-icon><CopyDocument /></el-icon>
      <span>复制</span>
    </el-button>
  </div>
</template>

<script setup lang="ts">
import { ElMessage } from 'element-plus'

const props = defineProps<{ command: string }>()

async function copy() {
  const text = props.command
  try {
    await navigator.clipboard.writeText(text)
    ElMessage.success('已复制到剪贴板')
    return
  } catch {
    // 回退：非安全上下文 / 老浏览器
  }
  const ta = document.createElement('textarea')
  ta.value = text
  ta.style.position = 'fixed'
  ta.style.opacity = '0'
  document.body.appendChild(ta)
  try {
    ta.select()
    const ok = document.execCommand('copy')
    if (ok) ElMessage.success('已复制到剪贴板')
    else ElMessage.error('复制失败，请手动选择命令文本复制')
  } catch {
    ElMessage.error('复制失败，请手动选择命令文本复制')
  } finally {
    document.body.removeChild(ta)
  }
}
</script>

<style scoped>
.command-box {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  background: var(--el-fill-color-light);
  border: 1px solid var(--line);
  border-radius: 8px;
  padding: 6px 10px;
}
.command-text {
  font-family: Consolas, Monaco, 'Courier New', monospace;
  font-size: 13px;
  color: var(--ink);
  word-break: break-all;
}
.copy-btn {
  flex-shrink: 0;
}
</style>
