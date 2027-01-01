<template>
  <el-container class="layout">
    <el-header class="topbar" height="60px">
      <div class="topbar-inner">
        <span class="logo-mark" aria-hidden="true">◈</span>
        <div
          class="logo"
          role="link"
          tabindex="0"
          aria-label="skill-hub 首页"
          @click="router.push('/')"
          @keydown.enter="router.push('/')"
        >skill-hub</div>

        <nav class="nav-links" aria-label="主导航">
          <router-link to="/" class="nav-link" :class="{ on: isHome }">探索</router-link>
          <router-link to="/rankings" class="nav-link" :class="{ on: isRankings }">排行榜</router-link>
          <router-link to="/favorites" class="nav-link" :class="{ on: isFavorites }">收藏</router-link>
        </nav>

        <el-input
          v-if="!isHome"
          v-model="searchText"
          class="search-input"
          placeholder="搜索技能名称 / 简介 / 标签"
          clearable
          aria-label="搜索技能"
          @keyup.enter="doSearch"
          @clear="doSearch"
        >
          <template #prefix><el-icon><Search /></el-icon></template>
        </el-input>

        <div class="topbar-end">
          <button class="theme-btn" type="button" :aria-label="themeLabel" :title="themeLabel" @click="cycleTheme">◐</button>

          <el-button v-if="!auth.isLoggedIn" class="topbar-auth" text @click="router.push('/login')">登录</el-button>
          <el-button v-if="!auth.isLoggedIn" class="topbar-auth" type="primary" plain @click="router.push('/register')">注册</el-button>

          <template v-if="auth.isLoggedIn">
            <!-- /upload 页内隐藏：页面已有「发布」按钮，避免同名子串定位冲突（e2e strict mode） -->
            <el-button v-if="!isUpload" class="cta" type="primary" @click="router.push('/upload')">
              <el-icon style="margin-right: 4px"><Plus /></el-icon>发布技能
            </el-button>
            <el-dropdown @command="onUserCommand">
              <span class="user-name">
                <el-icon><User /></el-icon>{{ auth.user?.username }}
                <el-icon class="el-icon--right"><ArrowDown /></el-icon>
              </span>
              <template #dropdown>
                <el-dropdown-menu>
                  <el-dropdown-item command="account"><el-icon><UserFilled /></el-icon>个人中心</el-dropdown-item>
                  <el-dropdown-item command="my"><el-icon><Files /></el-icon>我的技能</el-dropdown-item>
                  <el-dropdown-item command="favorites"><el-icon><Star /></el-icon>我的收藏</el-dropdown-item>
                  <el-dropdown-item command="tokens"><el-icon><Key /></el-icon>访问令牌</el-dropdown-item>
                  <el-dropdown-item command="password"><el-icon><Lock /></el-icon>修改密码</el-dropdown-item>
                  <el-dropdown-item v-if="auth.user?.role === 'admin'" command="admin">
                    <el-icon><Setting /></el-icon>管理后台
                  </el-dropdown-item>
                  <el-dropdown-item divided command="logout"><el-icon><SwitchButton /></el-icon>退出登录</el-dropdown-item>
                </el-dropdown-menu>
              </template>
            </el-dropdown>
          </template>

          <!-- 窄屏折叠导航（768px 以下隐藏横向导航，入口收进菜单） -->
          <el-dropdown class="nav-burger" @command="onBurgerCommand">
            <el-button text aria-label="打开菜单"><el-icon><Menu /></el-icon></el-button>
            <template #dropdown>
              <el-dropdown-menu>
                <el-dropdown-item command="/">探索</el-dropdown-item>
                <el-dropdown-item command="/rankings">排行榜</el-dropdown-item>
                <el-dropdown-item command="/favorites">收藏</el-dropdown-item>
                <el-dropdown-item command="/upload">发布技能</el-dropdown-item>
                <el-dropdown-item v-if="auth.isLoggedIn" command="/account">个人中心</el-dropdown-item>
                <el-dropdown-item v-if="auth.isLoggedIn" divided command="logout">退出登录</el-dropdown-item>
                <template v-else>
                  <el-dropdown-item divided command="/login">登录</el-dropdown-item>
                  <el-dropdown-item command="/register">注册</el-dropdown-item>
                </template>
              </el-dropdown-menu>
            </template>
          </el-dropdown>
        </div>
      </div>
    </el-header>

    <el-main class="page-main">
      <div class="page-container">
        <router-view />
      </div>
    </el-main>

    <el-footer class="footer" height="auto">
      <div class="page-container footer-inner">
        <span class="footer-title">全库入口</span>
        <a :href="hubZipUrl" class="footer-link">
          <el-icon><Download /></el-icon>下载全库 ZIP
        </a>
        <CommandBox v-if="hubGitCmd" class="footer-cmd" :command="hubGitCmd" />
        <a href="/api/v1/healthz" target="_blank" rel="noopener" class="footer-link">
          <el-icon><Connection /></el-icon>服务状态
        </a>
      </div>
    </el-footer>
  </el-container>

  <ChangePasswordDialog v-model="showPwdDlg" />
</template>

<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import { useAuthStore } from '@/stores/auth'
import { useTheme } from '@/composables/theme'
import CommandBox from '@/components/CommandBox.vue'
import ChangePasswordDialog from '@/components/ChangePasswordDialog.vue'

const route = useRoute()
const router = useRouter()
const auth = useAuthStore()
const { cycle: cycleTheme, label: themeLabel } = useTheme()

const searchText = ref('')
const hubGitCmd = ref('')
const hubZipUrl = '/api/v1/hub/download'
const showPwdDlg = ref(false)

const isHome = computed(() => route.name === 'home')
const isRankings = computed(() => route.name === 'rankings')
const isFavorites = computed(() => route.name === 'favorites')
const isUpload = computed(() => route.name === 'upload')

onMounted(async () => {
  searchText.value = (route.query.q as string) || ''
  if (!auth.checked) await auth.fetchMe()
  hubGitCmd.value = `git clone ${window.location.origin}/git/hub.git`
})

// 离开首页后顶栏搜索回填当前 q
watch(
  () => route.fullPath,
  () => {
    searchText.value = (route.query.q as string) || ''
  }
)

function doSearch() {
  const query: Record<string, string> = {}
  if (searchText.value.trim()) query.q = searchText.value.trim()
  const cat = (route.query.category as string) || ''
  if (cat && route.path === '/') query.category = cat
  router.push({ path: '/', query })
}

async function onUserCommand(cmd: string) {
  if (cmd === 'account') {
    router.push('/account')
  } else if (cmd === 'my') {
    router.push('/my')
  } else if (cmd === 'favorites') {
    router.push('/favorites')
  } else if (cmd === 'tokens') {
    router.push('/tokens')
  } else if (cmd === 'password') {
    showPwdDlg.value = true
  } else if (cmd === 'admin') {
    router.push('/admin')
  } else if (cmd === 'logout') {
    await auth.logout()
    ElMessage.success('已退出登录')
    router.push('/')
  }
}

function onBurgerCommand(cmd: string) {
  if (cmd === 'logout') {
    onUserCommand('logout')
    return
  }
  router.push(cmd)
}
</script>

<style>
* {
  box-sizing: border-box;
}
body {
  margin: 0;
  font-family: system-ui, -apple-system, 'Segoe UI', 'PingFang SC', 'Hiragino Sans GB',
    'Microsoft YaHei', sans-serif;
  background: var(--bg);
  color: var(--ink);
}
.mono {
  font-family: Consolas, Monaco, 'Courier New', monospace;
}
.muted {
  color: var(--sub);
}
.layout {
  min-height: 100vh;
}
.topbar {
  background: var(--paper);
  border-bottom: 1px solid var(--line);
  position: sticky;
  top: 0;
  z-index: 100;
  padding: 0;
}
.topbar-inner {
  max-width: 1200px;
  margin: 0 auto;
  height: 60px;
  display: flex;
  align-items: center;
  gap: 16px;
  padding: 0 16px;
}
.logo-mark {
  font-size: 19px;
  color: var(--green);
  flex-shrink: 0;
}
.logo {
  font-size: 19px;
  font-weight: 700;
  letter-spacing: -0.7px;
  color: var(--ink);
  cursor: pointer;
  white-space: nowrap;
}
.nav-links {
  display: flex;
  align-items: center;
  gap: 4px;
}
.nav-link {
  padding: 4px 10px;
  border-radius: 8px;
  font-size: 14px;
  color: var(--ink);
  text-decoration: none;
  cursor: pointer;
}
.nav-link:hover {
  color: var(--green);
}
.nav-link.on {
  color: var(--green);
  font-weight: 700;
  background: var(--soft);
}
.search-input {
  max-width: 320px;
}
.topbar-end {
  margin-left: auto;
  display: flex;
  align-items: center;
  gap: 8px;
}
.theme-btn {
  border: 0;
  background: none;
  cursor: pointer;
  font-size: 17px;
  line-height: 1;
  color: var(--ink);
  padding: 6px;
  border-radius: 8px;
}
.theme-btn:hover {
  color: var(--green);
  background: var(--soft);
}
.cta {
  white-space: nowrap;
}
.nav-burger {
  display: none;
}
.user-name {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  cursor: pointer;
  color: var(--ink);
  font-size: 14px;
  outline: none;
}
.page-main {
  padding: 24px 0;
}
.page-container {
  max-width: 1200px;
  margin: 0 auto;
  padding: 0 16px;
}
.footer {
  border-top: 1px solid var(--line);
  background: var(--paper);
  margin-top: 24px;
  padding: 14px 0;
}
.footer-inner {
  display: flex;
  align-items: center;
  gap: 16px;
  flex-wrap: wrap;
  color: var(--sub);
  font-size: 13px;
}
.footer-title {
  font-weight: 600;
  color: var(--ink);
}
.footer-link {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  color: var(--green);
  text-decoration: none;
  white-space: nowrap;
}
.footer-cmd {
  flex: 1;
  min-width: 260px;
}

/* ---- 响应式（AC1）：768px 折叠导航，580px 以下收紧 ---- */
@media (max-width: 768px) {
  .nav-links {
    display: none;
  }
  .nav-burger {
    display: inline-flex;
  }
  .cta {
    display: none;
  }
}
@media (max-width: 580px) {
  .topbar-inner {
    gap: 8px;
    padding: 0 12px;
  }
  .logo {
    font-size: 15px;
  }
  .logo-mark {
    display: none;
  }
  /* 独立登录/注册按钮收进汉堡菜单，避免 375px 顶栏横向溢出（入口保留在 .nav-burger 下拉内） */
  .topbar-auth {
    display: none;
  }
  /* 顶栏搜索可收缩：防止被右侧按钮挤压成不可用宽度（min-width:0 允许 flex 收缩） */
  .topbar-inner .search-input {
    max-width: none;
    min-width: 0;
    flex: 1;
  }
}
</style>
