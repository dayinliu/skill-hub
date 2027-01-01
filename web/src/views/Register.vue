<template>
  <div class="auth-page">
    <el-card class="auth-card">
      <h2 class="auth-title">注册 skill-hub 账号</h2>
      <el-form ref="formRef" :model="form" :rules="rules" label-position="top" @keyup.enter="submit">
        <el-form-item label="用户名" prop="username">
          <el-input v-model="form.username" placeholder="小写字母/数字开头，3-32 位（可含 _ -）" />
        </el-form-item>
        <el-form-item label="密码" prop="password">
          <el-input v-model="form.password" type="password" show-password placeholder="至少 8 位" />
        </el-form-item>
        <el-form-item label="确认密码" prop="confirm">
          <el-input v-model="form.confirm" type="password" show-password placeholder="再次输入密码" />
        </el-form-item>
        <el-form-item>
          <el-button type="primary" style="width: 100%" :loading="submitting" @click="submit">注册</el-button>
        </el-form-item>
      </el-form>
      <div class="auth-foot">已有账号？<router-link :to="{ path: '/login', query: route.query }">直接登录</router-link></div>
    </el-card>
  </div>
</template>

<script setup lang="ts">
import { reactive, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage, type FormInstance, type FormRules } from 'element-plus'
import { useAuthStore } from '@/stores/auth'

const route = useRoute()
const router = useRouter()
const auth = useAuthStore()

const formRef = ref<FormInstance>()
const submitting = ref(false)
const form = reactive({ username: '', password: '', confirm: '' })

const rules: FormRules = {
  username: [
    { required: true, message: '请输入用户名', trigger: 'blur' },
    { pattern: /^[a-z0-9][a-z0-9_-]{2,31}$/, message: '小写字母/数字开头，3-32 位（可含 _ -）', trigger: 'blur' }
  ],
  password: [
    { required: true, message: '请输入密码', trigger: 'blur' },
    { min: 8, message: '密码至少 8 位', trigger: 'blur' }
  ],
  confirm: [
    { required: true, message: '请再次输入密码', trigger: 'blur' },
    {
      validator: (_rule, value: string, callback: (err?: Error) => void) => {
        if (value !== form.password) callback(new Error('两次输入的密码不一致'))
        else callback()
      },
      trigger: 'blur'
    }
  ]
}

/** 仅接受站内路径（/ 开头且非 //、非 /\、无协议头），并排除 /login、/register 循环回跳，避免开放重定向 */
function internalRedirect(v: unknown): string | null {
  if (typeof v !== 'string') return null
  if (/^[a-z][a-z0-9+.-]*:/i.test(v)) return null // 协议头（javascript:/https: 等）
  if (!v.startsWith('/') || v.startsWith('//') || v.startsWith('/\\')) return null
  if (v.includes('\\')) return null // 反斜杠在 WHATWG URL 语义中等效协议相对 URL，属危险白名单
  if (/[\u0000-\u001f\u007f]/.test(v)) return null // 控制字符
  const path = v.split('?')[0]
  if (path === '/login' || path === '/register') return null // 认证页循环回跳
  return v
}

async function submit() {
  const ok = await formRef.value?.validate().catch(() => false)
  if (!ok) return
  submitting.value = true
  try {
    await auth.register(form.username, form.password)
    ElMessage.success('注册成功，已自动登录')
    // AC1：注册成功回到 redirect 目标页（全程贯通，不再固定回首页）
    router.push(internalRedirect(route.query.redirect) || '/')
  } catch {
    // 拦截器已提示
  } finally {
    submitting.value = false
  }
}
</script>

<style scoped>
.auth-page {
  display: flex;
  justify-content: center;
  padding-top: 48px;
}
.auth-card {
  width: 380px;
}
.auth-title {
  margin: 0 0 16px;
  text-align: center;
}
.auth-foot {
  text-align: center;
  color: var(--sub);
  font-size: 13px;
}
.auth-foot a {
  color: var(--green);
}
</style>
