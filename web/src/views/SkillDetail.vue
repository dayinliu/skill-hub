<template>
  <div class="detail" v-loading="loading">
    <template v-if="skill">
      <div class="detail-head">
        <div class="head-main">
          <div class="title-row">
            <h1 class="skill-h1">{{ skill.display_name || skill.name }}</h1>
            <el-tag v-if="skill.latest_version" type="success">v{{ skill.latest_version }}</el-tag>
            <el-tag v-if="skill.visibility === 'private'" type="warning">私有</el-tag>
          </div>
          <div class="meta-row">
            <span class="mono">{{ skill.owner }} / {{ skill.name }}</span>
            <span class="dot">·</span>{{ skill.category || '未分类' }}
            <span class="dot">·</span>
            <span class="stat-chip" aria-label="评分">
              <template v-if="ratingAvg !== null">★ {{ ratingAvg.toFixed(1) }}（{{ ratingCount }} 人评分）</template>
              <template v-else>★ 暂无评分</template>
            </span>
            <span class="dot">·</span>
            <span class="stat-chip" aria-label="收藏数">♥ {{ favoriteCount }} 人收藏</span>
            <span class="dot">·</span>{{ skill.download_count }} 次下载
            <span class="dot">·</span>{{ skill.version_count }} 个版本
          </div>
          <div class="desc-row">{{ skill.description || '（无简介）' }}</div>
          <div class="tags-row" v-if="skill.tags && skill.tags.length">
            <el-tag v-for="t in skill.tags" :key="t" size="small" effect="plain">{{ t }}</el-tag>
          </div>
        </div>
        <div class="head-actions">
          <!-- 作者查看自身私有技能时隐藏收藏（收藏仅对公开技能有意义，点击必 404） -->
          <button
            v-if="showFav"
            class="fav-big"
            type="button"
            :class="{ active: favorited }"
            :aria-pressed="favorited"
            :aria-label="favorited ? '取消收藏' : '收藏'"
            @click="toggleFav"
          >{{ favorited ? '♥ 已收藏' : '♡ 收藏' }}</button>
          <a :href="dlUrl('zip')"><el-button type="primary"><el-icon><Download /></el-icon>下载 ZIP</el-button></a>
          <a :href="dlUrl('tgz')"><el-button><el-icon><Download /></el-icon>下载 TGZ</el-button></a>
          <el-button v-if="isAuthor" type="warning" plain @click="router.push(`/edit/${owner}/${name}`)">
            <el-icon><EditPen /></el-icon>编辑
          </el-button>
        </div>
      </div>

      <!-- 一键安装命令（AC1：详情突出 CLI 一键复制） -->
      <div class="cmd-hero">
        <div class="cmd-hero-main">
          <div class="cmd-label">一键安装（CLI）</div>
          <CommandBox :command="`skillhub install ${owner}/${name}`" />
        </div>
        <div class="cmd-hero-side">
          <div class="cmd-label">Git 克隆（当前 origin）</div>
          <CommandBox :command="gitCloneCmd" />
        </div>
      </div>

      <!-- 评分（AC2：整数 1-5，每人一票可改；作者禁自评） -->
      <div class="rate-row">
        <template v-if="auth.isLoggedIn && !isAuthor">
          <span class="rate-label" aria-hidden="true">我的评分：</span>
          <el-rate
            v-model="myRating"
            :texts="['很差', '较差', '一般', '较好', '很好']"
            show-text
            @change="submitRating"
          />
        </template>
        <span v-else-if="!auth.isLoggedIn" class="muted rate-hint">登录后可为技能评分</span>
        <span v-else class="muted rate-hint">作者不能为自己的技能评分</span>
      </div>

      <el-tabs v-model="activeTab" class="detail-tabs">
        <el-tab-pane label="说明" name="readme">
          <MarkdownView v-if="readme" :content="readme" />
          <el-empty v-else description="暂无 SKILL.md 说明文档" :image-size="80" />
        </el-tab-pane>

        <el-tab-pane :label="`版本历史 (${versions.length})`" name="versions">
          <el-table :data="versions" size="small">
            <el-table-column label="版本" width="120">
              <template #default="{ row }">
                <el-tag type="success" size="small">v{{ row.version }}</el-tag>
                <el-tag v-if="row.rollback_of_version" size="small" type="warning" style="margin-left: 4px">回滚至 v{{ row.rollback_of_version }}</el-tag>
                <el-tag v-else-if="row.is_rollback_of" size="small" type="warning" style="margin-left: 4px">回滚版本</el-tag>
              </template>
            </el-table-column>
            <el-table-column label="变更说明" min-width="200">
              <template #default="{ row }">{{ row.changelog || '-' }}</template>
            </el-table-column>
            <el-table-column label="大小" width="90">
              <template #default="{ row }">{{ formatBytes(row.size_bytes) }}</template>
            </el-table-column>
            <el-table-column label="sha256" width="130">
              <template #default="{ row }"><span class="mono">{{ (row.sha256 || '').slice(0, 12) }}</span></template>
            </el-table-column>
            <el-table-column label="发布时间" width="170">
              <template #default="{ row }">{{ formatDate(row.created_at) }}</template>
            </el-table-column>
            <el-table-column label="操作" width="200">
              <template #default="{ row }">
                <a :href="dlUrl('zip', row.version)"><el-button size="small" text type="primary">下载此版本</el-button></a>
                <el-button
                  v-if="isAuthor && row.version !== skill.latest_version"
                  size="small"
                  text
                  type="warning"
                  @click="doRollback(row.version)"
                >回滚到此版本</el-button>
              </template>
            </el-table-column>
          </el-table>
        </el-tab-pane>

        <el-tab-pane label="文件" name="files">
          <div class="files-toolbar">
            <el-select
              v-model="filesVersion"
              placeholder="最新版本"
              clearable
              style="width: 180px"
              @change="loadFiles"
            >
              <el-option v-for="v in versions" :key="v.version" :label="v.version" :value="v.version" />
            </el-select>
          </div>
          <el-row :gutter="16">
            <el-col :span="8">
              <FileTree :files="files" @select="onFileSelect" />
            </el-col>
            <el-col :span="16">
              <div v-if="previewPath" class="preview-panel">
                <div class="preview-title mono">{{ previewPath }}</div>
                <MarkdownView v-if="isMd(previewPath)" :content="previewContent" />
                <pre v-else class="preview-code"><code v-html="previewHtml"></code></pre>
              </div>
              <el-empty v-else-if="files.length" description="点击左侧文件预览内容" :image-size="80" />
              <el-empty v-else description="该版本暂无文件" :image-size="80" />
            </el-col>
          </el-row>
        </el-tab-pane>

        <el-tab-pane label="统计" name="stats">
          <template v-if="stats">
            <div class="stat-total">总下载 <b>{{ stats.total }}</b> 次</div>
            <h4 class="stat-title">最近 30 天下载趋势</h4>
            <div class="bar-chart" v-if="stats.last30 && stats.last30.length">
              <div
                v-for="d in stats.last30"
                :key="d.date"
                class="bar-col"
                :title="`${d.date}: ${d.count} 次`"
              >
                <div class="bar" :style="{ height: barHeight(d.count) }"></div>
              </div>
            </div>
            <el-empty v-else description="暂无下载数据" :image-size="60" />
            <h4 class="stat-title">按版本下载分布</h4>
            <div class="version-bars" v-if="stats.by_version && stats.by_version.length">
              <div v-for="v in stats.by_version" :key="v.version" class="version-bar-row">
                <span class="v-name mono">v{{ v.version }}</span>
                <div class="v-track"><div class="v-fill" :style="{ width: vBarWidth(v.count) }"></div></div>
                <span class="v-count">{{ v.count }}</span>
              </div>
            </div>
            <el-empty v-else description="暂无数据" :image-size="60" />
          </template>
          <el-empty v-else description="统计加载中或暂无数据" :image-size="60" />
        </el-tab-pane>
      </el-tabs>

      <!-- 相关推荐（AC2：/recommendations?skill_id=；跳转刷新上下文） -->
      <section class="rec-section" v-if="recs.length">
        <h3 class="rec-title">推荐技能</h3>
        <el-row :gutter="16">
          <el-col v-for="s in recs" :key="`rec-${s.id}`" :xs="24" :sm="12" :md="8" class="rec-col">
            <SkillCard
              :skill="s"
              :authed="auth.isLoggedIn"
              :favorited="favSet.has(s.id)"
              :fav-rev="recFavRev"
              @toggle-fav="onRecToggleFav"
            />
          </el-col>
        </el-row>
      </section>
    </template>

    <el-empty v-else-if="!loading" description="技能不存在或为私有">
      <el-button @click="router.push('/')">返回首页</el-button>
    </el-empty>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage, ElMessageBox } from 'element-plus'
import {
  getSkill,
  getVersions,
  getFiles,
  getRaw,
  getStats,
  downloadUrl,
  rollbackVersion
} from '@/api/skills'
import { getInteraction, putFavorite, deleteFavorite, putRating, getRecommendations } from '@/api/interactions'
import type { Skill, SkillVersion, SkillFile, StatsData } from '@/api/skills'
import { useAuthStore } from '@/stores/auth'
import { formatDate, formatBytes } from '@/utils/format'
import MarkdownView from '@/components/MarkdownView.vue'
import CommandBox from '@/components/CommandBox.vue'
import FileTree from '@/components/FileTree.vue'
import SkillCard from '@/components/SkillCard.vue'

const route = useRoute()
const router = useRouter()
const auth = useAuthStore()

const owner = computed(() => String(route.params.owner || ''))
const name = computed(() => String(route.params.name || ''))

const loading = ref(false)
const skill = ref<Skill | null>(null)
const versions = ref<SkillVersion[]>([])
const files = ref<SkillFile[]>([])
const stats = ref<StatsData | null>(null)
const readme = ref('')
const activeTab = ref('readme')
const filesVersion = ref('')
const previewPath = ref('')
const previewContent = ref('')

// ---- 互动状态（AC2） ----
const favorited = ref(false)
const myRating = ref(0)
const recs = ref<Skill[]>([])
const favSet = ref<Set<number>>(new Set())

const ratingAvg = computed(() =>
  skill.value && typeof skill.value.rating_avg === 'number' ? skill.value.rating_avg : null
)
const ratingCount = computed(() => skill.value?.rating_count ?? 0)
const favoriteCount = computed(() => skill.value?.favorite_count ?? 0)

const isAuthor = computed(() => {
  if (!auth.user || !skill.value) return false
  return auth.user.username === skill.value.owner || auth.user.role === 'admin'
})

// 作者查看自身私有技能时隐藏收藏按钮（私有技能不可收藏，点击必 404）
const showFav = computed(() => !(skill.value?.visibility === 'private' && isAuthor.value))

// AC1：Git 克隆命令使用当前 origin（HTTPS 部署下不再降级明文 http://）
const gitCloneCmd = computed(
  () => `git clone ${window.location.origin}/git/${owner.value}/${name.value}.git`
)

function dlUrl(format: 'zip' | 'tgz', version?: string) {
  return downloadUrl(owner.value, name.value, format, version)
}

// ---- 过期响应守卫（AC1）：快速切换技能时旧响应不得覆盖新上下文 ----
let loadSeq = 0

async function loadAll() {
  const my = ++loadSeq
  loading.value = true
  previewPath.value = ''
  previewContent.value = ''
  readme.value = ''
  filesVersion.value = ''
  try {
    const loaded = await getSkill(owner.value, name.value)
    if (my !== loadSeq) return
    skill.value = loaded
  } catch {
    // 404 = 不存在或私有；过期响应不得清掉新路由已加载的技能
    if (my !== loadSeq) return
    skill.value = null
    loading.value = false
    return
  }
  // 互动状态 + 推荐（失败静默，不阻塞详情）
  getInteraction(owner.value, name.value)
    .then((st) => {
      if (my !== loadSeq) return
      favorited.value = !!st.favorited
      myRating.value = st.rating ?? 0
    })
    .catch(() => {
      if (my !== loadSeq) return
      favorited.value = false
      myRating.value = 0
    })
  loadRecs(my)
  const st = await getStats(owner.value, name.value).catch(() => null)
  if (my !== loadSeq) return
  stats.value = st
  try {
    const vs = await getVersions(owner.value, name.value)
    if (my !== loadSeq) return
    versions.value = vs
  } catch {
    if (my !== loadSeq) return
    versions.value = []
  }
  getRaw(owner.value, name.value, 'SKILL.md')
    .then((t) => {
      if (my !== loadSeq) return
      readme.value = t
    })
    .catch(() => {
      if (my !== loadSeq) return
      readme.value = ''
    })
  await loadFiles(my)
  if (my !== loadSeq) return
  loading.value = false
}

async function loadRecs(my = loadSeq) {
  try {
    const data = await getRecommendations({ skill_id: skill.value?.id, size: 6 })
    if (my !== loadSeq) return
    recs.value = data.items || []
    // 推荐结果已排除当前与已收藏（后端契约）；本地同步收藏态供爱心展示
    favSet.value = new Set()
  } catch {
    if (my !== loadSeq) return
    recs.value = []
  }
}

// ---- 收藏 ----
function requireLogin(): boolean {
  if (auth.isLoggedIn) return true
  ElMessage.info('请先登录')
  router.push({ path: '/login', query: { redirect: route.fullPath } })
  return false
}

async function toggleFav() {
  if (!requireLogin() || !skill.value) return
  try {
    const res = favorited.value
      ? await deleteFavorite(owner.value, name.value)
      : await putFavorite(owner.value, name.value)
    favorited.value = res.favorited
    if (skill.value) skill.value.favorite_count = res.favorite_count
    ElMessage.success(res.favorited ? '已收藏' : '已取消收藏')
  } catch {
    // 拦截器已提示
  }
}

// 推荐卡片收藏落定信号：失败时驱动卡片按受控态复位乐观翻转
const recFavRev = ref(0)

async function onRecToggleFav(s: Skill) {
  if (!requireLogin()) return
  try {
    const res = favSet.value.has(s.id)
      ? await deleteFavorite(s.owner, s.name)
      : await putFavorite(s.owner, s.name)
    if (res.favorited) favSet.value.add(s.id)
    else favSet.value.delete(s.id)
    favSet.value = new Set(favSet.value)
    ElMessage.success(res.favorited ? '已收藏' : '已取消收藏')
  } catch {
    // 拦截器已提示
  } finally {
    recFavRev.value++
  }
}

// ---- 评分（整数 1-5，一票可改，不可撤） ----
async function submitRating(score: number) {
  if (!requireLogin() || !skill.value) return
  if (!score) return
  try {
    const res = await putRating(owner.value, name.value, Math.round(score))
    ElMessage.success(`已评分 ${res.score} 星`)
    if (skill.value && typeof res.rating_avg !== 'undefined') {
      skill.value.rating_avg = res.rating_avg ?? null
      skill.value.rating_count = res.rating_count ?? skill.value.rating_count
    }
  } catch {
    // 拦截器已提示（自评 403 等）；恢复互动状态
    getInteraction(owner.value, name.value)
      .then((st) => {
        favorited.value = !!st.favorited
        myRating.value = st.rating ?? 0
      })
      .catch(() => {})
  }
}

/**
 * 加载文件列表。
 * @param seq loadAll 传入的请求序号（守卫过期响应）；版本选择器 @change 直调时不传参，
 *   模板会把选中的版本字符串作为首参传入，此处按非 number 忽略并取当前 loadSeq。
 */
async function loadFiles(seq?: number | string) {
  const my = typeof seq === 'number' ? seq : loadSeq
  try {
    const fs = await getFiles(owner.value, name.value, filesVersion.value || undefined)
    if (my !== loadSeq) return
    files.value = fs
  } catch {
    if (my !== loadSeq) return
    files.value = []
  }
  // 版本切换后清空旧预览
  previewPath.value = ''
  previewContent.value = ''
}

function onFileSelect(f: { path: string; is_binary: boolean }) {
  if (f.is_binary) {
    ElMessage.info('二进制文件不支持在线预览')
    return
  }
  previewPath.value = f.path
  previewContent.value = '加载中...'
  getRaw(owner.value, name.value, f.path, filesVersion.value || undefined)
    .then((t) => {
      previewContent.value = t
    })
    .catch(() => {
      previewContent.value = ''
    })
}

function isMd(path: string) {
  return path.toLowerCase().endsWith('.md')
}

// 纯文本预览做基础 HTML 转义，保持朴素实现
const previewHtml = computed(() =>
  previewContent.value.replace(/[&<>]/g, (ch) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;' })[ch] || ch)
)

const maxDay = computed(() => Math.max(1, ...(stats.value?.last30 || []).map((d) => d.count)))
function barHeight(count: number) {
  return `${Math.max(2, Math.round((count / maxDay.value) * 100))}%`
}
const maxVer = computed(() => Math.max(1, ...(stats.value?.by_version || []).map((v) => v.count)))
function vBarWidth(count: number) {
  return `${Math.max(2, Math.round((count / maxVer.value) * 100))}%`
}

async function doRollback(v: string) {
  try {
    await ElMessageBox.confirm(
      `确定回滚到 v${v}？将生成一个新版本，内容恢复为该版本。`,
      '回滚确认',
      { type: 'warning' }
    )
  } catch {
    return
  }
  try {
    const r = await rollbackVersion(owner.value, name.value, v)
    ElMessage.success(`已回滚，新版本 v${r.version}`)
    loadAll()
  } catch {
    // 拦截器已提示
  }
}

watch(
  () => route.fullPath,
  () => {
    if (route.name === 'skill-detail') loadAll()
  }
)

onMounted(loadAll)
</script>

<style scoped>
.detail-head {
  display: flex;
  justify-content: space-between;
  gap: 16px;
  background: var(--paper);
  border: 1px solid var(--line);
  border-radius: 14px;
  padding: 20px;
  flex-wrap: wrap;
}
.head-main {
  flex: 1;
  /* 320px 固定下限在 375px 视口超过容器内宽导致溢出，允许收缩（AC1 响应式） */
  min-width: 0;
}
.title-row {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
}
.skill-h1 {
  margin: 0;
  font-size: 22px;
  color: var(--ink);
}
.meta-row {
  margin-top: 6px;
  color: var(--sub);
  font-size: 13px;
}
.meta-row .dot {
  margin: 0 6px;
}
.stat-chip {
  color: var(--ink);
}
.desc-row {
  margin-top: 10px;
  color: var(--ink);
  font-size: 14px;
}
.tags-row {
  margin-top: 10px;
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}
.head-actions {
  display: flex;
  align-items: flex-start;
  gap: 8px;
  flex-wrap: wrap;
}
.fav-big {
  border: 1px solid var(--green);
  background: none;
  color: var(--green);
  border-radius: 8px;
  padding: 8px 15px;
  font-size: 14px;
  cursor: pointer;
}
.fav-big:hover {
  background: var(--soft);
}
.fav-big.active {
  background: var(--green);
  color: #fff;
}
html.dark .fav-big.active {
  color: #101816;
}
.cmd-hero {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 12px;
  margin-top: 12px;
  background: var(--paper);
  border: 1px solid var(--line);
  border-radius: 14px;
  padding: 14px 16px;
}
.cmd-label {
  font-size: 12px;
  color: var(--sub);
  margin-bottom: 6px;
}
.rate-row {
  display: flex;
  align-items: center;
  gap: 10px;
  margin-top: 12px;
  font-size: 13px;
}
.rate-label {
  color: var(--ink);
}
.detail-tabs {
  margin-top: 16px;
  background: var(--paper);
  border: 1px solid var(--line);
  border-radius: 12px;
  padding: 8px 20px 20px;
}
.files-toolbar {
  margin-bottom: 12px;
}
.preview-panel {
  border: 1px solid var(--line);
  border-radius: 6px;
  padding: 12px;
  max-height: 560px;
  overflow: auto;
}
.preview-title {
  font-size: 13px;
  color: var(--sub);
  padding-bottom: 8px;
  border-bottom: 1px solid var(--line);
  margin-bottom: 8px;
}
.preview-code {
  margin: 0;
  background: var(--el-fill-color-light);
  padding: 12px;
  border-radius: 6px;
  overflow: auto;
  font-size: 13px;
  font-family: Consolas, Monaco, 'Courier New', monospace;
}
.stat-total {
  font-size: 15px;
}
.stat-title {
  margin: 18px 0 10px;
}
.bar-chart {
  display: flex;
  align-items: flex-end;
  gap: 2px;
  height: 120px;
  padding: 8px;
  background: var(--el-fill-color-light);
  border-radius: 6px;
}
.bar-col {
  flex: 1;
  height: 100%;
  display: flex;
  align-items: flex-end;
}
.bar {
  width: 100%;
  background: var(--green);
  border-radius: 2px 2px 0 0;
  min-height: 2px;
}
.version-bars {
  display: flex;
  flex-direction: column;
  gap: 8px;
  max-width: 640px;
}
.version-bar-row {
  display: flex;
  align-items: center;
  gap: 10px;
  font-size: 13px;
}
.v-name {
  width: 70px;
  text-align: right;
  color: var(--ink);
}
.v-track {
  flex: 1;
  height: 14px;
  background: var(--el-fill-color);
  border-radius: 7px;
  overflow: hidden;
}
.v-fill {
  height: 100%;
  background: var(--green);
  border-radius: 7px;
}
.v-count {
  width: 50px;
  color: var(--sub);
}
.rec-section {
  margin-top: 20px;
}
.rec-title {
  font-size: 16px;
  color: var(--ink);
}
.rec-col {
  margin-bottom: 16px;
}
@media (max-width: 768px) {
  .cmd-hero {
    grid-template-columns: 1fr;
  }
}
</style>
