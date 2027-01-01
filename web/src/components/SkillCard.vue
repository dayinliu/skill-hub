<template>
  <el-card class="skill-card" shadow="hover" @click="go">
    <div class="card-head">
      <!-- 语义化详情链接：键盘 Tab/Enter 可进入详情，收藏按钮保持独立（AC1） -->
      <router-link
        class="skill-title"
        :to="`/skills/${skill.owner}/${skill.name}`"
        @click.stop
      >{{ skill.display_name || skill.name }}</router-link>
      <el-tag v-if="skill.latest_version" size="small" type="success">v{{ skill.latest_version }}</el-tag>
      <button
        class="fav-btn"
        type="button"
        :class="{ active: favState }"
        :aria-label="favState ? '取消收藏' : '收藏'"
        :title="favState ? '取消收藏' : '收藏'"
        @click.stop="onFav"
      >{{ favState ? '♥' : '♡' }}</button>
    </div>
    <div class="skill-meta">{{ skill.owner }} / {{ skill.name }}</div>
    <div class="skill-desc">{{ skill.description || '（无简介）' }}</div>
    <div class="skill-tags" v-if="skill.tags && skill.tags.length">
      <el-tag v-for="t in skill.tags" :key="t" size="small" effect="plain">{{ t }}</el-tag>
    </div>
    <div class="card-foot">
      <span class="foot-item foot-cat" v-if="skill.category">{{ skill.category }}</span>
      <span class="foot-item foot-rating" :aria-label="`评分 ${ratingAvgText || '暂无'}，${ratingCount} 人评分`">
        <template v-if="ratingAvg !== null">★ {{ ratingAvgText }}</template>
        <template v-else>★ 暂无</template>
        <span class="rating-count">（{{ ratingCount }} 人评分）</span>
      </span>
      <span class="foot-item foot-fav"><span class="fav-glyph">♥</span>{{ favoriteCount }}</span>
      <span class="foot-item"><el-icon><Download /></el-icon>{{ skill.download_count }}</span>
      <span class="foot-item">{{ skill.version_count }} 个版本</span>
      <span class="foot-item update-time">{{ formatDate(skill.updated_at) }}</span>
    </div>
  </el-card>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import type { Skill } from '@/api/skills'
import { formatDate } from '@/utils/format'

const props = defineProps<{
  skill: Skill
  /** 收藏态（受控）；不传则组件内部维护展示态 */
  favorited?: boolean
  /** 是否已登录（未登录时点击收藏交由父组件引导登录） */
  authed?: boolean
  /** 受控同步信号：父组件收藏操作落定（成功/失败）时自增，驱动按 props.favorited 复位乐观翻转 */
  favRev?: number
}>()

const emit = defineEmits<{ (e: 'toggle-fav', skill: Skill): void }>()

const router = useRouter()

// 展示态：受控 prop 优先，未受控时本地翻转（无父监听也不报错）
const favState = ref(props.favorited ?? false)
watch(
  () => props.favorited,
  (v) => {
    favState.value = !!v
  }
)
// 受控模式失败复位：父组件请求失败时 props.favorited 值不变、上面的 watch 不会触发，
// 用落定信号（favRev）强制以服务端真相复位，避免爱心卡在错误的乐观态
watch(
  () => props.favRev,
  () => {
    if (props.favorited !== undefined) favState.value = !!props.favorited
  }
)

const ratingAvg = computed(() => (typeof props.skill.rating_avg === 'number' ? props.skill.rating_avg : null))
const ratingAvgText = computed(() => (ratingAvg.value === null ? '' : ratingAvg.value.toFixed(1)))
const ratingCount = computed(() => props.skill.rating_count ?? 0)
const favoriteCount = computed(() => props.skill.favorite_count ?? 0)

function onFav() {
  favState.value = !favState.value
  emit('toggle-fav', props.skill)
}

function go() {
  router.push(`/skills/${props.skill.owner}/${props.skill.name}`)
}
</script>

<style scoped>
.skill-card {
  cursor: pointer;
  height: 100%;
}
.card-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}
.skill-title {
  font-size: 16px;
  font-weight: 600;
  color: var(--ink);
  text-decoration: none;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.fav-btn {
  flex-shrink: 0;
  border: 0;
  background: none;
  cursor: pointer;
  font-size: 20px;
  line-height: 1;
  color: var(--green);
  padding: 2px 4px;
  border-radius: 6px;
}
.fav-btn:hover {
  color: var(--green);
  background: var(--soft);
}
.skill-meta {
  margin-top: 4px;
  font-size: 12px;
  color: var(--sub);
  font-family: Consolas, Monaco, monospace;
}
.skill-desc {
  margin-top: 8px;
  font-size: 13px;
  color: var(--ink);
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
  min-height: 36px;
}
.skill-tags {
  margin-top: 8px;
  display: flex;
  flex-wrap: wrap;
  gap: 4px;
}
.card-foot {
  margin-top: 10px;
  display: flex;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
  font-size: 12px;
  color: var(--sub);
}
.foot-item {
  display: inline-flex;
  align-items: center;
  gap: 3px;
}
.foot-cat {
  background: var(--soft);
  color: var(--green);
  border-radius: 8px;
  padding: 1px 8px;
}
.foot-fav .fav-glyph {
  color: var(--green);
}
.update-time {
  margin-left: auto;
}
</style>
