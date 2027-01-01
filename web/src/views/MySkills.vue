<template>
  <div class="my-skills">
    <div class="page-head">
      <h2 class="page-h2">我的技能</h2>
      <div class="head-tools">
        <el-input
          v-model="query"
          placeholder="搜索我的技能"
          clearable
          style="width: 220px"
          @keyup.enter="reload"
          @clear="reload"
        />
        <el-button type="primary" @click="router.push('/upload')">
          <el-icon style="margin-right: 4px"><Upload /></el-icon>上传新技能
        </el-button>
      </div>
    </div>

    <!-- 空列表时隐藏表格，仅保留下方 el-empty，避免双重空态 -->
    <el-table v-if="loading || items.length" :data="items" v-loading="loading">
      <el-table-column label="技能" min-width="220">
        <template #default="{ row }">
          <router-link :to="`/skills/${row.owner}/${row.name}`" class="skill-link">
            {{ row.display_name || row.name }}
          </router-link>
          <span class="mono muted"> / {{ row.name }}</span>
        </template>
      </el-table-column>
      <el-table-column label="分类" width="130">
        <template #default="{ row }">{{ row.category || '-' }}</template>
      </el-table-column>
      <el-table-column label="最新版本" width="110">
        <template #default="{ row }">{{ row.latest_version || '-' }}</template>
      </el-table-column>
      <el-table-column label="下载数" width="90" prop="download_count" />
      <el-table-column label="可见性" width="90">
        <template #default="{ row }">
          <el-tag :type="row.visibility === 'private' ? 'warning' : 'success'" size="small">
            {{ row.visibility === 'private' ? '私有' : '公开' }}
          </el-tag>
        </template>
      </el-table-column>
      <el-table-column label="更新时间" width="170">
        <template #default="{ row }">{{ formatDate(row.updated_at) }}</template>
      </el-table-column>
      <el-table-column label="操作" width="200">
        <template #default="{ row }">
          <el-button size="small" text type="primary" @click="router.push(`/skills/${row.owner}/${row.name}`)">查看</el-button>
          <el-button size="small" text type="warning" @click="router.push(`/edit/${row.owner}/${row.name}`)">编辑</el-button>
          <el-button size="small" text type="danger" @click="doDelete(row)">删除</el-button>
        </template>
      </el-table-column>
    </el-table>

    <div class="pager" v-if="total > size">
      <el-pagination
        background
        layout="prev, pager, next"
        :total="total"
        :page-size="size"
        :current-page="page"
        @current-change="onPage"
      />
    </div>

    <el-empty v-if="!loading && items.length === 0" description="还没有发布过技能">
      <el-button type="primary" @click="router.push('/upload')">上传第一个技能</el-button>
    </el-empty>
  </div>
</template>

<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { ElMessage, ElMessageBox } from 'element-plus'
import { mySkills, deleteSkill } from '@/api/skills'
import type { Skill } from '@/api/skills'
import { formatDate } from '@/utils/format'

const router = useRouter()

const items = ref<Skill[]>([])
const total = ref(0)
const page = ref(1)
const size = 10
const query = ref('')
const loading = ref(false)

async function reload() {
  loading.value = true
  try {
    const data = await mySkills({ query: query.value || undefined, page: page.value, size })
    items.value = data.items || []
    total.value = data.total || 0
  } catch {
    // 拦截器已提示
  } finally {
    loading.value = false
  }
}

function onPage(p: number) {
  page.value = p
  reload()
}

async function doDelete(row: Skill) {
  try {
    await ElMessageBox.confirm(
      `确定删除技能「${row.display_name || row.name}」？删除后将下架，不可恢复。`,
      '删除确认',
      { type: 'warning', confirmButtonText: '删除', cancelButtonText: '取消' }
    )
  } catch {
    return
  }
  try {
    await deleteSkill(row.owner, row.name)
    ElMessage.success('已删除')
    // 删除后当前页可能为空，回退一页
    if (items.value.length === 1 && page.value > 1) page.value -= 1
    reload()
  } catch {
    // 拦截器已提示
  }
}

onMounted(reload)
</script>

<style scoped>
.page-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  flex-wrap: wrap;
  margin-bottom: 16px;
}
.page-h2 {
  margin: 0;
}
.head-tools {
  display: flex;
  align-items: center;
  gap: 8px;
}
.skill-link {
  color: var(--green);
  font-weight: 600;
}
.pager {
  margin-top: 16px;
  display: flex;
  justify-content: flex-end;
}
</style>
