<template>
  <div class="favorites-panel" v-loading="loading">
    <template v-if="items.length">
      <el-row :gutter="16">
        <el-col v-for="s in items" :key="s.id" :xs="24" :sm="12" :md="8" class="card-col">
          <SkillCard :skill="s" :authed="true" :favorited="true" :fav-rev="favRev" @toggle-fav="onToggleFav" />
        </el-col>
      </el-row>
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
    </template>
    <el-empty v-else-if="!loading" description="还没有收藏的技能">
      <el-button type="primary" @click="router.push('/')">去广场看看</el-button>
    </el-empty>
  </div>
</template>

<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import { myFavorites, deleteFavorite } from '@/api/interactions'
import type { Skill } from '@/api/skills'
import SkillCard from '@/components/SkillCard.vue'

const router = useRouter()

const items = ref<Skill[]>([])
const total = ref(0)
const page = ref(1)
const size = 12
const loading = ref(false)

async function reload() {
  loading.value = true
  try {
    const data = await myFavorites({ page: page.value, size })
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

// 受控同步信号：收藏操作落定（成功/失败）后自增，卡片按受控 props 复位乐观翻转
const favRev = ref(0)

async function onToggleFav(skill: Skill) {
  try {
    // 收藏页内全部处于已收藏态：点击即取消
    await deleteFavorite(skill.owner, skill.name)
    ElMessage.success('已取消收藏')
    // 末页删空后自动回退上一页，避免停留在空页
    if (items.value.length === 1 && page.value > 1) page.value -= 1
    reload()
  } catch {
    // 拦截器已提示
  } finally {
    favRev.value++
  }
}

onMounted(reload)
</script>

<style scoped>
.favorites-panel {
  min-height: 160px;
}
.card-col {
  margin-bottom: 16px;
}
.pager {
  display: flex;
  justify-content: center;
  padding: 8px 0;
}
</style>
