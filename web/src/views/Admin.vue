<template>
  <div class="admin-page">
    <div class="page-head">
      <h2 class="page-h2">管理后台</h2>
      <el-button :icon="Refresh" :loading="loading" @click="reloadTab">刷新</el-button>
    </div>

    <el-tabs v-model="tab" class="admin-tabs" @tab-change="onTabChange">
      <!-- ---------------- 概览 ---------------- -->
      <el-tab-pane label="概览" name="stats">
        <div class="stat-grid" v-loading="loading">
          <div class="stat-card">
            <div class="stat-num">{{ stats?.users ?? '-' }}</div>
            <div class="stat-label">用户数</div>
            <div class="stat-sub">管理员 {{ stats?.admins ?? 0 }} · 禁用 {{ stats?.disabled_users ?? 0 }}</div>
          </div>
          <div class="stat-card">
            <div class="stat-num">{{ stats?.skills ?? '-' }}</div>
            <div class="stat-label">技能数</div>
            <div class="stat-sub">公开 {{ stats?.public_skills ?? 0 }} · 私有 {{ stats?.private_skills ?? 0 }}</div>
          </div>
          <div class="stat-card">
            <div class="stat-num">{{ stats?.versions ?? '-' }}</div>
            <div class="stat-label">版本总数</div>
            <div class="stat-sub">占用 {{ formatBytes(stats?.disk_bytes ?? 0) }}</div>
          </div>
          <div class="stat-card">
            <div class="stat-num">{{ stats?.downloads ?? '-' }}</div>
            <div class="stat-label">下载次数</div>
            <div class="stat-sub">全站累计（去重后）</div>
          </div>
        </div>
      </el-tab-pane>

      <!-- ---------------- 用户（分页/筛选独立于技能 tab） ---------------- -->
      <el-tab-pane :label="`用户 (${userTotal})`" name="users">
        <div class="tab-toolbar">
          <el-input
            v-model="userQ"
            placeholder="按用户名筛选"
            clearable
            style="max-width: 260px"
            @keyup.enter="onUserFilter"
            @clear="onUserFilter"
          >
            <template #prefix><el-icon><Search /></el-icon></template>
          </el-input>
          <el-button @click="onUserFilter">筛选</el-button>
        </div>
        <el-table :data="users" v-loading="userLoading" stripe>
          <el-table-column prop="id" label="ID" width="70" />
          <el-table-column label="用户名" min-width="150">
            <template #default="{ row }">
              <span class="mono">{{ row.username }}</span>
              <el-tag v-if="row.role === 'admin'" size="small" type="warning" style="margin-left: 6px">管理员</el-tag>
              <el-tag v-if="row.disabled" size="small" type="danger" style="margin-left: 6px">已禁用</el-tag>
            </template>
          </el-table-column>
          <el-table-column label="技能数" width="90" align="center">
            <template #default="{ row }">{{ row.skill_count }}</template>
          </el-table-column>
          <el-table-column label="下载量" width="90" align="center">
            <template #default="{ row }">{{ row.download_count }}</template>
          </el-table-column>
          <el-table-column label="注册时间" width="170">
            <template #default="{ row }">{{ formatDate(row.created_at) }}</template>
          </el-table-column>
          <el-table-column label="操作" width="330" fixed="right">
            <template #default="{ row }">
              <el-button
                size="small"
                text
                type="primary"
                :disabled="row.id === me?.id"
                @click="toggleRole(row)"
              >
                {{ row.role === 'admin' ? '取消管理员' : '设为管理员' }}
              </el-button>
              <el-button
                size="small"
                text
                :type="row.disabled ? 'success' : 'warning'"
                :disabled="row.id === me?.id"
                @click="toggleStatus(row)"
              >
                {{ row.disabled ? '启用' : '禁用' }}
              </el-button>
              <el-button size="small" text @click="doResetPassword(row)">重置密码</el-button>
              <el-button
                size="small"
                text
                type="danger"
                :disabled="row.id === me?.id"
                @click="doDeleteUser(row)"
              >
                删除
              </el-button>
            </template>
          </el-table-column>
        </el-table>
        <div class="pager" v-if="userTotal > userSize">
          <el-pagination
            background
            layout="prev, pager, next"
            :total="userTotal"
            :page-size="userSize"
            :current-page="userPage"
            @current-change="onUserPage"
          />
        </div>
      </el-tab-pane>

      <!-- ---------------- 技能（分页/筛选独立于用户 tab） ---------------- -->
      <el-tab-pane :label="`技能 (${skillTotal})`" name="skills">
        <div class="tab-toolbar">
          <el-input
            v-model="skillQ"
            placeholder="按名称 / 所有者筛选"
            clearable
            style="max-width: 260px"
            @keyup.enter="onSkillFilter"
            @clear="onSkillFilter"
          >
            <template #prefix><el-icon><Search /></el-icon></template>
          </el-input>
          <el-select v-model="skillVisibility" style="width: 130px" @change="onSkillFilter">
            <el-option label="全部可见性" value="" />
            <el-option label="公开" value="public" />
            <el-option label="私有" value="private" />
          </el-select>
          <el-button @click="onSkillFilter">筛选</el-button>
        </div>
        <el-table :data="skills" v-loading="skillLoading" stripe>
          <el-table-column prop="id" label="ID" width="70" />
          <el-table-column label="技能" min-width="220">
            <template #default="{ row }">
              <span class="mono">{{ row.owner }}/{{ row.name }}</span>
              <el-tag v-if="row.deleted_at" size="small" type="info" style="margin-left: 6px">已删除</el-tag>
            </template>
          </el-table-column>
          <el-table-column prop="description" label="简介" min-width="260" show-overflow-tooltip />
          <el-table-column label="可见性" width="110">
            <template #default="{ row }">
              <el-tag size="small" :type="row.visibility === 'public' ? 'success' : 'info'">
                {{ row.visibility === 'public' ? '公开' : '私有' }}
              </el-tag>
            </template>
          </el-table-column>
          <el-table-column label="版本" width="70" align="center">
            <template #default="{ row }">{{ row.version_count }}</template>
          </el-table-column>
          <el-table-column label="下载" width="70" align="center">
            <template #default="{ row }">{{ row.download_count }}</template>
          </el-table-column>
          <el-table-column label="操作" width="230" fixed="right">
            <template #default="{ row }">
              <el-button size="small" text type="primary" @click="router.push(`/skills/${row.owner}/${row.name}`)">
                查看
              </el-button>
              <el-button size="small" text @click="toggleVisibility(row)">
                {{ row.visibility === 'public' ? '转私有' : '转公开' }}
              </el-button>
              <el-button size="small" text type="danger" :disabled="!!row.deleted_at" @click="doDeleteSkill(row)">
                下架
              </el-button>
            </template>
          </el-table-column>
        </el-table>
        <div class="pager" v-if="skillTotal > skillSize">
          <el-pagination
            background
            layout="prev, pager, next"
            :total="skillTotal"
            :page-size="skillSize"
            :current-page="skillPage"
            @current-change="onSkillPage"
          />
        </div>
      </el-tab-pane>
    </el-tabs>

    <el-dialog v-model="pwdDialog" title="密码已重置" width="460px" @closed="newPassword = ''">
      <el-alert
        type="warning"
        :closable="false"
        show-icon
        title="新密码仅此一次展示，请立即转交给用户并提醒其修改。"
        style="margin-bottom: 12px"
      />
      <div class="pwd-box mono">{{ newPassword }}</div>
      <div style="text-align: right; margin-top: 10px">
        <el-button type="primary" size="small" @click="copyPassword">复制密码</el-button>
      </div>
    </el-dialog>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { ElMessage, ElMessageBox } from 'element-plus'
import { Refresh, Search } from '@element-plus/icons-vue'
import {
  deleteSkillAsAdmin,
  deleteUser,
  getAdminStats,
  listAdminSkillsPaged,
  listAdminUsersPaged,
  resetUserPassword,
  setSkillVisibility,
  setUserRole,
  setUserStatus
} from '@/api/admin'
import type { AdminSkill, AdminStats, AdminUser } from '@/api/admin'
import { useAuthStore } from '@/stores/auth'
import { formatBytes, formatDate } from '@/utils/format'

const router = useRouter()
const auth = useAuthStore()
const me = computed(() => auth.user)

const tab = ref('stats')
const loading = ref(false)
const stats = ref<AdminStats | null>(null)

// ---- 用户 tab：独立的分页与筛选状态 ----
const users = ref<AdminUser[]>([])
const userQ = ref('')
const userPage = ref(1)
const userSize = 10
const userTotal = ref(0)
const userLoading = ref(false)

// ---- 技能 tab：独立的分页与筛选状态 ----
const skills = ref<AdminSkill[]>([])
const skillQ = ref('')
const skillVisibility = ref('')
const skillPage = ref(1)
const skillSize = 10
const skillTotal = ref(0)
const skillLoading = ref(false)

async function loadStats() {
  try {
    stats.value = await getAdminStats()
    // 初始 tab 徽标用概览统计预置，避免用户/技能 tab 首次点击前一直显示 (0)
    if (stats.value) {
      userTotal.value = stats.value.users
      skillTotal.value = stats.value.skills
    }
  } catch {
    // 拦截器已提示
  }
}

async function loadUsers() {
  userLoading.value = true
  try {
    const data = await listAdminUsersPaged({ q: userQ.value.trim() || undefined, page: userPage.value, size: userSize })
    users.value = data.items || []
    userTotal.value = data.total || 0
  } catch {
    // 拦截器已提示
  } finally {
    userLoading.value = false
  }
}

async function loadSkills() {
  skillLoading.value = true
  try {
    const data = await listAdminSkillsPaged({
      q: skillQ.value.trim() || undefined,
      visibility: skillVisibility.value || undefined,
      page: skillPage.value,
      size: skillSize
    })
    skills.value = data.items || []
    skillTotal.value = data.total || 0
  } catch {
    // 拦截器已提示
  } finally {
    skillLoading.value = false
  }
}

function reloadTab() {
  if (tab.value === 'users') loadUsers()
  else if (tab.value === 'skills') loadSkills()
  else loadStats()
}

function onTabChange(name: string | number) {
  // 首次进入 tab 时按当前筛选加载（状态保留，互不干扰）
  if (name === 'users' && !users.value.length) loadUsers()
  if (name === 'skills' && !skills.value.length) loadSkills()
}

function onUserPage(p: number) {
  userPage.value = p
  loadUsers()
}

function onUserFilter() {
  userPage.value = 1
  loadUsers()
}

function onSkillPage(p: number) {
  skillPage.value = p
  loadSkills()
}

function onSkillFilter() {
  skillPage.value = 1
  loadSkills()
}

async function toggleRole(row: AdminUser) {
  const next = row.role === 'admin' ? 'user' : 'admin'
  const label = next === 'admin' ? '设为管理员' : '取消管理员'
  try {
    await ElMessageBox.confirm(`确定将「${row.username}」${label}？`, '确认操作', { type: 'warning' })
  } catch {
    return
  }
  try {
    await setUserRole(row.id, next)
    ElMessage.success('已更新角色')
    loadUsers()
  } catch {
    // 拦截器已提示
  }
}

async function toggleStatus(row: AdminUser) {
  const disable = !row.disabled
  try {
    await ElMessageBox.confirm(
      disable ? `确定禁用「${row.username}」？该用户将立即被踢下线且无法登录。` : `确定启用「${row.username}」？`,
      '确认操作',
      { type: 'warning' }
    )
  } catch {
    return
  }
  try {
    await setUserStatus(row.id, disable)
    ElMessage.success(disable ? '已禁用' : '已启用')
    loadUsers()
  } catch {
    // 拦截器已提示
  }
}

async function doResetPassword(row: AdminUser) {
  try {
    await ElMessageBox.confirm(`确定重置「${row.username}」的密码？将生成随机新密码。`, '重置密码', {
      type: 'warning'
    })
  } catch {
    return
  }
  try {
    const res = await resetUserPassword(row.id)
    newPassword.value = res.password || ''
    pwdDialog.value = true
  } catch {
    // 拦截器已提示
  }
}

async function doDeleteUser(row: AdminUser) {
  let input: string
  try {
    const r = await ElMessageBox.prompt(
      `此操作不可恢复：将删除用户「${row.username}」及其全部技能。请输入用户名以确认。`,
      '删除用户',
      {
        type: 'error',
        confirmButtonText: '删除',
        cancelButtonText: '取消',
        inputPlaceholder: row.username,
        inputValidator: (v: string) => (v === row.username ? true : '用户名不一致')
      }
    )
    input = r.value
  } catch {
    return
  }
  try {
    await deleteUser(row.id, input)
    ElMessage.success('已删除用户')
    if (users.value.length === 1 && userPage.value > 1) userPage.value -= 1
    loadUsers()
  } catch {
    // 拦截器已提示
  }
}

async function toggleVisibility(row: AdminSkill) {
  const next = row.visibility === 'public' ? 'private' : 'public'
  try {
    await setSkillVisibility(row.id, next)
    ElMessage.success(next === 'public' ? '已转为公开' : '已转为私有')
    loadSkills()
  } catch {
    // 拦截器已提示
  }
}

async function doDeleteSkill(row: AdminSkill) {
  try {
    await ElMessageBox.confirm(`确定下架「${row.owner}/${row.name}」？下架后前台不再可见。`, '下架技能', {
      type: 'warning'
    })
  } catch {
    return
  }
  try {
    await deleteSkillAsAdmin(row.id)
    ElMessage.success('已下架')
    if (skills.value.length === 1 && skillPage.value > 1) skillPage.value -= 1
    loadSkills()
  } catch {
    // 拦截器已提示
  }
}

async function copyPassword() {
  try {
    await navigator.clipboard.writeText(newPassword.value)
    ElMessage.success('已复制')
  } catch {
    ElMessage.error('复制失败，请手动选择')
  }
}

onMounted(async () => {
  loading.value = true
  await loadStats()
  loading.value = false
})

const pwdDialog = ref(false)
const newPassword = ref('')
</script>

<style scoped>
.page-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-bottom: 8px;
}
.page-h2 {
  margin: 0;
}
.admin-tabs {
  background: var(--paper);
  border: 1px solid var(--line);
  border-radius: 12px;
  padding: 8px 20px 20px;
}
.tab-toolbar {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
  margin-bottom: 12px;
}
.stat-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(200px, 1fr));
  gap: 16px;
  margin-top: 8px;
}
.stat-card {
  background: var(--el-fill-color-light);
  border: 1px solid var(--line);
  border-radius: 12px;
  padding: 20px;
}
.stat-num {
  font-size: 30px;
  font-weight: 700;
  color: var(--green);
  line-height: 1.2;
}
.stat-label {
  color: var(--ink);
  font-size: 14px;
  margin-top: 4px;
}
.stat-sub {
  color: var(--sub);
  font-size: 12px;
  margin-top: 6px;
}
.pager {
  margin-top: 16px;
  display: flex;
  justify-content: flex-end;
}
.pwd-box {
  background: var(--el-fill-color-light);
  border: 1px solid var(--line);
  border-radius: 6px;
  padding: 12px;
  font-size: 16px;
  letter-spacing: 1px;
  word-break: break-all;
  color: var(--ink);
}
</style>
