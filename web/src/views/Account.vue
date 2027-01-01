<template>
  <div class="account-page">
    <h2 class="page-h2">个人中心</h2>
    <el-tabs v-model="tab" class="account-tabs">
      <el-tab-pane label="我的发布" name="skills">
        <MySkills />
      </el-tab-pane>
      <el-tab-pane label="我的收藏" name="favorites">
        <FavoritesPanel />
      </el-tab-pane>
      <el-tab-pane label="访问令牌" name="tokens">
        <Tokens />
      </el-tab-pane>
      <el-tab-pane label="修改密码" name="password">
        <div class="pwd-block">
          <p class="muted">
            修改密码后所有登录状态（含已签发的会话）都会失效，需要用新密码重新登录；CLI 的 PAT 令牌不受影响。
          </p>
          <el-button type="primary" @click="pwdDlg = true">修改密码</el-button>
        </div>
      </el-tab-pane>
    </el-tabs>
    <ChangePasswordDialog v-model="pwdDlg" />
  </div>
</template>

<script setup lang="ts">
import { ref } from 'vue'
import MySkills from '@/views/MySkills.vue'
import Tokens from '@/views/Tokens.vue'
import FavoritesPanel from '@/components/FavoritesPanel.vue'
import ChangePasswordDialog from '@/components/ChangePasswordDialog.vue'

// AC1 个人中心：整合发布、收藏、令牌和改密
const tab = ref('skills')
const pwdDlg = ref(false)
</script>

<style scoped>
.page-h2 {
  margin: 0 0 16px;
}
.account-tabs {
  background: var(--paper);
  border: 1px solid var(--line);
  border-radius: 12px;
  padding: 8px 20px 20px;
}
.pwd-block {
  padding: 12px 0;
}
</style>
