<template>
  <div class="home">
    <section class="hero">
      <div class="hero-text">
        <strong class="hero-eyebrow">SKILL LIBRARY</strong>
        <h1 class="hero-title">发现好用的 Agent 技能</h1>
        <p class="hero-sub">搜索、安装与分享 CLI 技能包</p>
        <el-input
          v-model="searchDraft"
          size="large"
          placeholder="搜索名称、作者或标签"
          class="hero-search search-input"
          clearable
          aria-label="搜索技能"
          @keyup.enter="applySearch"
          @clear="applySearch"
        >
          <template #append>
            <el-button @click="applySearch"><el-icon><Search /></el-icon>搜索</el-button>
          </template>
        </el-input>
      </div>
      <svg class="hero-art" viewBox="0 0 240 160" fill="none" stroke="var(--green)" aria-hidden="true">
        <g transform="translate(0 72)">
          <path d="M32 37L120 0L208 37V47L120 85L32 47Z" fill="var(--soft)" />
          <path d="M32 37L120 75L208 37L120 0Z" fill="var(--paper)" />
        </g>
        <g transform="translate(0 46)">
          <path d="M32 37L120 0L208 37V47L120 85L32 47Z" fill="var(--soft)" />
          <path d="M32 37L120 75L208 37L120 0Z" fill="var(--paper)" />
        </g>
        <g transform="translate(0 20)">
          <path d="M32 37L120 0L208 37V47L120 85L32 47Z" fill="var(--soft)" />
          <path d="M32 37L120 75L208 37L120 0Z" fill="#00795d" />
        </g>
        <path d="M105 48L82 57L105 66M135 48L158 57L135 66M129 43L111 71" stroke="#ffffff" stroke-width="4" />
      </svg>
    </section>

    <!-- 热门推荐（冷启动 / 无筛选时展示，AC1 广场）。紧凑条目避免与主列表卡片类名重复 -->
    <section class="hot-section" v-if="showHot && recs.length">
      <h3 class="section-title">热门推荐</h3>
      <div class="hot-list">
        <router-link
          v-for="(s, i) in recs"
          :key="`rec-${s.id}`"
          class="hot-item"
          :to="`/skills/${s.owner}/${s.name}`"
        >
          <span class="hot-rank">{{ i + 1 }}</span>
          <span class="hot-name">{{ s.display_name || s.name }}</span>
          <span class="hot-meta">{{ s.owner }} / {{ s.name }}</span>
          <span class="hot-stats" v-if="s.rating_avg != null">★ {{ s.rating_avg.toFixed(1) }}（{{ s.rating_count ?? 0 }} 人评分）</span>
          <span class="hot-stats"><el-icon><Download /></el-icon>{{ s.download_count }}</span>
        </router-link>
      </div>
    </section>

    <div class="filter-bar">
      <div class="chips" role="group" aria-label="分类筛选">
        <button type="button" class="chip" :class="{ active: !category }" :aria-pressed="!category" @click="setCategory('')">全部</button>
        <button
          v-for="c in categories"
          :key="c.slug"
          type="button"
          class="chip"
          :class="{ active: category === c.slug }"
          :aria-pressed="category === c.slug"
          @click="setCategory(c.slug)"
        >{{ c.name }}</button>
      </div>
      <el-select v-model="sortDraft" style="width: 150px" aria-label="排序方式" @change="onSortChange">
        <el-option label="最新发布" value="latest" />
        <el-option label="最多下载" value="downloads" />
        <el-option label="最近更新" value="updated" />
      </el-select>
    </div>

    <div v-if="tagOptions.length" class="tag-row">
      <el-check-tag
        v-for="t in tagOptions"
        :key="t"
        :checked="selectedTags.includes(t)"
        @change="toggleTag(t)"
      >{{ t }}</el-check-tag>
    </div>

    <el-alert
      v-if="loadError"
      type="error"
      :closable="false"
      show-icon
      title="列表加载失败"
      class="load-error"
    >
      <el-button size="small" type="primary" @click="reload">重试</el-button>
    </el-alert>

    <div v-loading="loading">
      <el-row :gutter="16" v-if="items.length">
        <el-col v-for="s in items" :key="s.id" :xs="24" :sm="12" :md="8" class="card-col">
          <SkillCard
            :skill="s"
            :authed="auth.isLoggedIn"
            :favorited="favSet.has(s.id)"
            :fav-rev="favRev"
            @toggle-fav="onToggleFav"
          />
        </el-col>
      </el-row>

      <!-- 空库（无任何筛选）：提示发布 -->
      <el-empty v-else-if="!loading && !loadError && !hasFilters" description="还没有技能，快来上传第一个吧">
        <el-button type="primary" @click="router.push('/upload')">上传技能</el-button>
      </el-empty>

      <!-- 无匹配（有筛选）：可重置空态，与空库可区分 -->
      <div v-else-if="!loading && !loadError && hasFilters" class="no-match">
        <el-empty description="未找到匹配的技能">
          <el-button type="primary" @click="resetFilters">重置筛选</el-button>
        </el-empty>
      </div>
    </div>

    <div class="pager" v-if="total > size">
      <el-pagination
        background
        layout="prev, pager, next"
        :total="total"
        :page-size="size"
        :current-page="page"
        @current-change="onPageChange"
      />
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import { listSkills, getCategories, getTags } from '@/api/skills'
import { myFavorites, putFavorite, deleteFavorite, getRecommendations } from '@/api/interactions'
import type { Skill, CategoryItem, ListSkillsParams } from '@/api/skills'
import SkillCard from '@/components/SkillCard.vue'
import { useAuthStore } from '@/stores/auth'

const route = useRoute()
const router = useRouter()
const auth = useAuthStore()

const categories = ref<CategoryItem[]>([])
const tagOptions = ref<string[]>([])
const items = ref<Skill[]>([])
const total = ref(0)
const page = ref(1)
const size = 12
const loading = ref(false)
const loadError = ref(false)
const sortDraft = ref<'latest' | 'downloads' | 'updated'>('latest')
const searchDraft = ref('')
const selectedTags = ref<string[]>([])
const recs = ref<Skill[]>([])
const favSet = ref<Set<number>>(new Set())

const SORTS = ['latest', 'downloads', 'updated'] as const
type SortValue = (typeof SORTS)[number]

// ---- URL 状态（AC1：q/category/tags/sort/page 随 URL 恢复） ----
const q = computed(() => (route.query.q as string) || '')
const category = computed(() => (route.query.category as string) || '')
const urlSort = computed<SortValue>(() => {
  const s = (route.query.sort as string) || ''
  return (SORTS as readonly string[]).includes(s) ? (s as SortValue) : 'latest'
})
const urlPage = computed(() => {
  const p = parseInt(String(route.query.page || '1'), 10)
  return Number.isFinite(p) && p > 0 ? p : 1
})
const hasFilters = computed(
  () => !!(q.value || category.value || selectedTags.value.length || urlSort.value !== 'latest')
)

function syncFromUrl() {
  searchDraft.value = q.value
  sortDraft.value = urlSort.value
  selectedTags.value = (route.query.tags as string || '')
    .split(',')
    .map((t) => t.trim())
    .filter(Boolean)
  page.value = urlPage.value
}

// ---- 过期响应守卫（AC1：过期响应不得覆盖） ----
let seq = 0

async function fetchPage(p: number) {
  return await listSkills({
    query: q.value || undefined,
    category: category.value || undefined,
    tags: selectedTags.value.join(',') || undefined,
    sort: urlSort.value,
    page: p,
    size
  } satisfies ListSkillsParams)
}

async function reload() {
  const my = ++seq
  loading.value = true
  loadError.value = false
  try {
    const data = await fetchPage(page.value)
    if (my !== seq) return // 过期响应丢弃
    items.value = data.items || []
    total.value = data.total || 0
  } catch {
    if (my !== seq) return
    loadError.value = true
    items.value = []
    total.value = 0
  } finally {
    if (my === seq) loading.value = false
  }
}

// ---- URL 写入：所有筛选变更都回到第一页（切筛选回第一页） ----
function buildQuery(opts: { q?: string; category?: string; tags?: string; sort?: string; withPage?: boolean }) {
  const query: Record<string, string> = {}
  const qq = (opts.q !== undefined ? opts.q : q.value).trim()
  const cat = (opts.category !== undefined ? opts.category : category.value).trim()
  const tags = opts.tags !== undefined ? opts.tags : selectedTags.value.join(',')
  const sort = (opts.sort !== undefined ? opts.sort : urlSort.value) || 'latest'
  if (qq) query.q = qq
  if (cat) query.category = cat
  if (tags) query.tags = tags
  if (sort && sort !== 'latest') query.sort = sort
  if (opts.withPage && page.value > 1) query.page = String(page.value)
  return query
}

function applySearch() {
  router.push({ path: '/', query: buildQuery({ q: searchDraft.value }) })
}

function setCategory(slug: string) {
  router.push({ path: '/', query: buildQuery({ category: slug }) })
}

function onSortChange(v: SortValue) {
  router.push({ path: '/', query: buildQuery({ sort: v }) })
}

function toggleTag(t: string) {
  const next = selectedTags.value.includes(t)
    ? selectedTags.value.filter((x) => x !== t)
    : [...selectedTags.value, t]
  router.push({ path: '/', query: buildQuery({ tags: next.join(',') }) })
}

function resetFilters() {
  router.push({ path: '/' })
}

function onPageChange(p: number) {
  page.value = p
  router.push({ path: '/', query: buildQuery({ withPage: true }) })
}

// URL 变化（含前进/后退/清空）→ 重新拉取
watch(
  () => [route.query.q, route.query.category, route.query.tags, route.query.sort, route.query.page],
  () => {
    if (route.name !== 'home') return
    syncFromUrl()
    reload()
  }
)

// ---- 热门推荐（无筛选时展示） ----
const showHot = computed(() => !hasFilters.value)

async function loadRecs() {
  try {
    const data = await getRecommendations({ size: 6 })
    recs.value = data.items || []
  } catch {
    recs.value = []
  }
}

// ---- 收藏（登录后同步收藏态集合，卡片爱心可见） ----
async function loadFavSet() {
  if (!auth.isLoggedIn) {
    favSet.value = new Set()
    return
  }
  try {
    const data = await myFavorites({ page: 1, size: 100 })
    favSet.value = new Set((data.items || []).map((s) => s.id))
  } catch {
    // 收藏态加载失败不阻塞列表
  }
}

// 受控同步信号：收藏操作落定（成功/失败）后自增，卡片按受控 props 复位乐观翻转
const favRev = ref(0)

async function onToggleFav(skill: Skill) {
  if (!auth.isLoggedIn) {
    ElMessage.info('请先登录后收藏')
    router.push({ path: '/login', query: { redirect: route.fullPath } })
    return
  }
  const wasFav = favSet.value.has(skill.id)
  try {
    let res: { favorited: boolean; favorite_count: number }
    if (wasFav) {
      res = await deleteFavorite(skill.owner, skill.name)
      favSet.value.delete(skill.id)
    } else {
      res = await putFavorite(skill.owner, skill.name)
      favSet.value.add(skill.id)
    }
    favSet.value = new Set(favSet.value)
    // 回写卡片收藏数（skill 为列表项同一引用，卡片计数即时一致）
    skill.favorite_count = res.favorite_count
    ElMessage.success(wasFav ? '已取消收藏' : '已收藏')
  } catch {
    // 拦截器已提示（如技能转为私有）；拉取服务端收藏态
    loadFavSet()
  } finally {
    favRev.value++ // 失败时驱动 SkillCard 按 props.favorited 复位乐观翻转
  }
}

onMounted(async () => {
  syncFromUrl()
  reload()
  loadFavSet()
  if (showHot.value) loadRecs()
  try {
    const [cats, tags] = await Promise.all([getCategories(), getTags()])
    categories.value = cats
    tagOptions.value = tags.map((t) => t.name).slice(0, 40)
  } catch {
    // 筛选项加载失败不影响列表
  }
})

watch(
  () => [auth.isLoggedIn, showHot.value],
  () => {
    loadFavSet()
    if (showHot.value) loadRecs()
  }
)
</script>

<style scoped>
.hero {
  display: flex;
  align-items: center;
  gap: 24px;
  border: 1px solid var(--line);
  border-radius: 18px;
  padding: 28px;
  background:
    radial-gradient(circle at 90% 50%, var(--soft), transparent 56%),
    var(--paper);
  position: relative;
  overflow: hidden;
}
.hero-text {
  flex: 1;
  min-width: 0;
}
.hero-eyebrow {
  font: bold 11px Consolas, Monaco, monospace;
  letter-spacing: 2px;
  color: var(--sub);
}
.hero-title {
  font-size: 29px;
  margin: 5px 0 10px;
  letter-spacing: -1px;
  color: var(--ink);
}
.hero-sub {
  margin: 0 0 16px;
  color: var(--sub);
  font-size: 13px;
}
.hero-search {
  max-width: 560px;
}
.hero-art {
  width: 31%;
  max-width: 240px;
  flex-shrink: 0;
}
.section-title {
  margin: 20px 0 12px;
  font-size: 16px;
  color: var(--ink);
}
.hot-section {
  margin-top: 20px;
}
.hot-list {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(300px, 100%), 1fr));
  gap: 10px;
}
.hot-item {
  display: flex;
  align-items: center;
  gap: 10px;
  background: var(--paper);
  border: 1px solid var(--line);
  border-radius: 12px;
  padding: 10px 14px;
  text-decoration: none;
  color: var(--ink);
  min-width: 0;
}
.hot-item:hover {
  border-color: var(--green);
}
.hot-rank {
  flex-shrink: 0;
  width: 22px;
  height: 22px;
  display: grid;
  place-items: center;
  border-radius: 7px;
  background: var(--green);
  color: #fff;
  font: bold 12px Consolas, Monaco, monospace;
}
html.dark .hot-rank {
  color: #101816;
}
.hot-name {
  font-weight: 600;
  font-size: 14px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.hot-meta {
  font-size: 12px;
  color: var(--sub);
  font-family: Consolas, Monaco, monospace;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.hot-stats {
  margin-left: auto;
  display: inline-flex;
  align-items: center;
  gap: 3px;
  font-size: 12px;
  color: var(--sub);
  white-space: nowrap;
}
.hot-stats + .hot-stats {
  margin-left: 0;
}
.filter-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  flex-wrap: wrap;
  margin-top: 20px;
  margin-bottom: 12px;
}
.chips {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}
.chip {
  /* button 元素重置：保持与原 span 一致的视觉与继承字体 */
  appearance: none;
  font-family: inherit;
  line-height: 1.5;
  padding: 4px 14px;
  border-radius: 16px;
  background: var(--paper);
  border: 1px solid var(--line);
  font-size: 13px;
  color: var(--ink);
  cursor: pointer;
  user-select: none;
}
.chip:hover {
  border-color: var(--green);
  color: var(--green);
}
.chip.active {
  background: var(--green);
  border-color: var(--green);
  color: #fff;
}
html.dark .chip.active {
  color: #101816;
}
.tag-row {
  margin-bottom: 16px;
  display: flex;
  flex-wrap: wrap;
  gap: 4px;
}
.card-col {
  margin-bottom: 16px;
}
.load-error {
  margin-bottom: 12px;
}
.no-match {
  padding: 12px 0;
}
.pager {
  display: flex;
  justify-content: center;
  padding: 8px 0 16px;
}

/* 响应式：375px 单列卡片 + hero 纵向堆叠 */
@media (max-width: 580px) {
  .hero {
    flex-direction: column;
    align-items: stretch;
    padding: 18px;
    gap: 8px;
  }
  .hero-art {
    display: none;
  }
  .hero-title {
    font-size: 22px;
  }
  .filter-bar {
    flex-direction: column;
    align-items: stretch;
  }
}
</style>
