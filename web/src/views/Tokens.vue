<template>
  <div class="tokens-page">
    <h2 class="page-h2">访问令牌</h2>
    <el-alert
      type="info"
      :closable="false"
      show-icon
      style="margin-bottom: 16px"
      title="令牌用于 CLI 登录等场景，生成后明文仅展示一次，请妥善保管。"
    />

    <div class="create-row">
      <el-input
        v-model="tokenName"
        placeholder="令牌名称，如 my-laptop"
        maxlength="64"
        style="width: 280px"
        @keyup.enter="create"
      />
      <el-button type="primary" :loading="creating" @click="create">生成令牌</el-button>
    </div>

    <!-- 空列表时隐藏表格，仅保留下方 el-empty，避免双重空态 -->
    <el-table v-if="loading || items.length" :data="items" v-loading="loading" style="margin-top: 16px">
      <el-table-column label="名称" prop="name" min-width="180" />
      <el-table-column label="创建时间" width="180">
        <template #default="{ row }">{{ formatDate(row.created_at) }}</template>
      </el-table-column>
      <el-table-column label="最近使用" width="180">
        <template #default="{ row }">{{ row.last_used_at ? formatDate(row.last_used_at) : '从未使用' }}</template>
      </el-table-column>
      <el-table-column label="操作" width="120">
        <template #default="{ row }">
          <el-button size="small" text type="danger" @click="revoke(row)">吊销</el-button>
        </template>
      </el-table-column>
    </el-table>

    <el-empty v-if="!loading && items.length === 0" description="还没有访问令牌" :image-size="80" />

    <el-dialog
      v-model="tokenDialogVisible"
      title="令牌已生成"
      width="520px"
      :close-on-click-modal="false"
      @closed="createdToken = ''"
    >
      <el-alert
        type="warning"
        :closable="false"
        show-icon
        title="令牌明文仅此一次展示，关闭弹窗后无法再查看。"
        style="margin-bottom: 12px"
      />
      <div class="token-box mono">{{ createdToken }}</div>
      <div style="text-align: right; margin-top: 10px">
        <el-button type="primary" size="small" @click="copyToken">
          <el-icon><CopyDocument /></el-icon>复制令牌
        </el-button>
      </div>
    </el-dialog>
  </div>
</template>

<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { createToken, listTokens, deleteToken } from '@/api/skills'
import type { TokenItem } from '@/api/skills'
import { formatDate } from '@/utils/format'

const items = ref<TokenItem[]>([])
const loading = ref(false)
const tokenName = ref('')
const creating = ref(false)
const tokenDialogVisible = ref(false)
const createdToken = ref('')

async function reload() {
  loading.value = true
  try {
    items.value = await listTokens()
  } catch {
    // 拦截器已提示
  } finally {
    loading.value = false
  }
}

async function create() {
  const name = tokenName.value.trim()
  if (!name) {
    ElMessage.warning('请输入令牌名称')
    return
  }
  creating.value = true
  try {
    const res = await createToken(name)
    createdToken.value = res.token
    tokenDialogVisible.value = true
    tokenName.value = ''
    reload()
  } catch {
    // 拦截器已提示
  } finally {
    creating.value = false
  }
}

async function copyToken() {
  try {
    await navigator.clipboard.writeText(createdToken.value)
    ElMessage.success('已复制到剪贴板')
  } catch {
    ElMessage.error('复制失败，请手动选择复制')
  }
}

async function revoke(row: TokenItem) {
  try {
    await ElMessageBox.confirm(`确定吊销令牌「${row.name}」？吊销后使用该令牌的客户端将失效。`, '吊销确认', {
      type: 'warning',
      confirmButtonText: '吊销',
      cancelButtonText: '取消'
    })
  } catch {
    return
  }
  try {
    await deleteToken(row.id)
    ElMessage.success('已吊销')
    reload()
  } catch {
    // 拦截器已提示
  }
}

onMounted(reload)
</script>

<style scoped>
.page-h2 {
  margin: 0 0 16px;
}
.create-row {
  display: flex;
  align-items: center;
  gap: 8px;
}
.token-box {
  background: var(--el-fill-color-light);
  border: 1px solid var(--line);
  border-radius: 6px;
  padding: 12px;
  font-size: 13px;
  word-break: break-all;
  color: var(--ink);
}
</style>
