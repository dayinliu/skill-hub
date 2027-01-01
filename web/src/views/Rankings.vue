<template>
  <div class="rankings-page">
    <h2 class="page-h2">排行榜</h2>

    <div class="rank-toolbar">
      <el-radio-group v-model="metricDraft" @change="onFilterChange">
        <el-radio-button value="downloads">下载榜</el-radio-button>
        <el-radio-button value="rating">评分榜</el-radio-button>
      </el-radio-group>
      <el-radio-group v-model="periodDraft" @change="onFilterChange">
        <el-radio-button value="7d">近 7 天</el-radio-button>
        <el-radio-button value="30d">近 30 天</el-radio-button>
        <el-radio-button value="all">总榜</el-radio-button>
      </el-radio-group>
      <span class="range-note" v-if="rangeText">{{ rangeText }}</span>
    </div>

    <el-table v-if="loading || items.length" :data="items" v-loading="loading" class="rank-table">
      <el-table-column label="排名" :width="isMobile ? 48 : 80" align="center">
        <template #default="{ row }">
          <span class="rank-badge" :class="{ top: row.rank <= 3 }">{{ row.rank }}</span>
        </template>
      </el-table-column>
      <el-table-column label="技能" :min-width="isMobile ? 130 : 220">
        <template #default="{ row }">
          <router-link :to="`/skills/${row.owner}/${row.name}`" class="rank-link">
            {{ row.display_name || row.name }}
          </router-link>
          <span class="rank-sub mono">{{ row.owner }} / {{ row.name }}</span>
        </template>
      </el-table-column>
      <!-- 次要列：≤580px 移动端隐藏，保证排名/技能/指标值/票数核心列一屏完整可见 -->
      <el-table-column v-if="!isMobile" label="分类" width="130">
        <template #default="{ row }">{{ row.category || '-' }}</template>
      </el-table-column>
      <el-table-column :label="metric === 'downloads' ? '下载次数' : '平均分'" :width="isMobile ? 96 : 130" align="center">
        <template #default="{ row }">
          <span v-if="metric === 'downloads'" class="rank-value">{{ row.value }}</span>
          <span v-else class="rank-value">★ {{ row.value.toFixed(2) }}</span>
        </template>
      </el-table-column>
      <el-table-column label="票数" :width="isMobile ? 64 : 90" align="center">
        <template #default="{ row }">
          <span v-if="metric === 'rating'">{{ row.votes }}</span>
          <span v-else class="muted">-</span>
        </template>
      </el-table-column>
      <el-table-column v-if="!isMobile" label="窗口内最新活动" width="180">
        <template #default="{ row }">
          {{ row.latest_at ? formatDateUtc(row.latest_at) : '累计' }}
        </template>
      </el-table-column>
    </el-table>

    <el-empty v-if="!loading && items.length === 0" description="该榜单暂无数据" />

    <p class="rank-note muted">
      下载榜统计窗口内去重下载事件；评分榜按最新投票时间入窗，按未舍入均分、票数排序，无票不入榜。时间为 UTC。
    </p>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { getRankings } from '@/api/interactions'
import type { RankingItem, RankingMetric, RankingPeriod } from '@/api/interactions'

const route = useRoute()
const router = useRouter()

const METRICS = ['downloads', 'rating']
const PERIODS = ['7d', '30d', 'all']

const metricDraft = ref<RankingMetric>('downloads')
const periodDraft = ref<RankingPeriod>('7d')
const items = ref<RankingItem[]>([])
const from = ref<string | null>(null)
const to = ref<string | null>(null)
const loading = ref(false)

const metric = computed(() => metricDraft.value)

// ---- 移动端紧凑布局：≤580px 隐藏次要列并收紧核心列宽 ----
const mobileMq =
  typeof window !== 'undefined' && typeof window.matchMedia === 'function'
    ? window.matchMedia('(max-width: 580px)')
    : null
const isMobile = ref(!!mobileMq?.matches)
function onMqChange(e: MediaQueryListEvent) {
  isMobile.value = e.matches
}
onMounted(() => {
  isMobile.value = !!mobileMq?.matches
  mobileMq?.addEventListener?.('change', onMqChange)
})
onBeforeUnmount(() => {
  mobileMq?.removeEventListener?.('change', onMqChange)
})

function syncFromUrl() {
  const m = (route.query.metric as string) || ''
  if (METRICS.includes(m)) metricDraft.value = m as RankingMetric
  const p = (route.query.period as string) || ''
  if (PERIODS.includes(p)) periodDraft.value = p as RankingPeriod
}

function onFilterChange() {
  router.replace({ path: '/rankings', query: { metric: metricDraft.value, period: periodDraft.value } })
}

async function reload() {
  loading.value = true
  try {
    const data = await getRankings(metricDraft.value, periodDraft.value, 20)
    items.value = data.items || []
    from.value = data.from ?? null
    to.value = data.to ?? null
  } catch {
    items.value = []
  } finally {
    loading.value = false
  }
}

const rangeText = computed(() => {
  if (periodDraft.value === 'all' || !from.value || !to.value) return '统计范围：累计总榜'
  return `统计范围：${formatDateUtc(from.value)} ~ ${formatDateUtc(to.value)}（UTC，左闭右开）`
})

/** UTC 时间展示（榜单窗口为 UTC 语义，不做本地时区换算；保留真实秒位，不篡改为 :00） */
function formatDateUtc(v?: string | null): string {
  if (!v) return '-'
  return v.replace(/(\.\d+)?Z$/, ' UTC').replace('T', ' ')
}

watch(
  () => [route.query.metric, route.query.period],
  () => {
    if (route.name !== 'rankings') return
    syncFromUrl()
    reload()
  }
)

onMounted(() => {
  syncFromUrl()
  reload()
})
</script>

<style scoped>
.page-h2 {
  margin: 0 0 16px;
}
.rank-toolbar {
  display: flex;
  align-items: center;
  gap: 14px;
  flex-wrap: wrap;
  margin-bottom: 16px;
}
.range-note {
  color: var(--sub);
  font-size: 13px;
}
.rank-badge {
  display: inline-grid;
  place-items: center;
  min-width: 26px;
  height: 26px;
  padding: 0 4px;
  border-radius: 8px;
  background: var(--el-fill-color);
  color: var(--ink);
  font: bold 13px Consolas, Monaco, monospace;
}
.rank-badge.top {
  background: var(--green);
  color: #fff;
}
html.dark .rank-badge.top {
  color: #101816;
}
.rank-link {
  color: var(--green);
  font-weight: 600;
  text-decoration: none;
  margin-right: 8px;
}
.rank-link:hover {
  text-decoration: underline;
}
.rank-sub {
  font-size: 12px;
  color: var(--sub);
}
.rank-value {
  font-weight: 600;
  color: var(--ink);
}
.rank-table {
  margin-bottom: 12px;
}
.rank-note {
  font-size: 12px;
}
@media (max-width: 768px) {
  .rank-table :deep(.el-table__cell) {
    padding: 6px 4px;
  }
}
/* ≤580px 紧凑布局：隐藏次要信息，技能名单行省略，保证核心指标不裁切 */
@media (max-width: 580px) {
  .rank-table :deep(.rank-sub) {
    display: none;
  }
  .rank-table :deep(.rank-link) {
    display: block;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
}
</style>
