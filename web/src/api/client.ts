import axios from 'axios'
import { ElMessage } from 'element-plus'
import router from '@/router'
import { useAuthStore } from '@/stores/auth'

// 统一 API 客户端：baseURL /api/v1，会话基于 Cookie（withCredentials）
const client = axios.create({
  baseURL: '/api/v1',
  withCredentials: true,
  timeout: 120000
})

function errMsg(error: unknown): string {
  const e = error as {
    response?: { data?: { message?: string; code?: string } }
    message?: string
  }
  const dataMsg = e?.response?.data?.message
  if (dataMsg) return String(dataMsg)
  if (e?.message) return String(e.message)
  return '请求失败'
}

client.interceptors.response.use(
  (resp) => resp,
  (error) => {
    const status = error?.response?.status
    const url: string = error?.config?.url || ''
    // /auth/me 的 401 是会话探测（未登录访问受保护页时必然触发），完全静默不弹提示
    if (status === 401 && url === '/auth/me') {
      return Promise.reject(error)
    }
    // 401：会话失效 → 跳登录页；auth/* 接口的 401（未登录/密码错误）静默跳转，只弹错误提示
    if (status === 401 && !url.startsWith('/auth')) {
      if (router.currentRoute.value.path !== '/login') {
        // 跳转前同步清空 Pinia 登录态：避免顶栏残留用户名、受保护路由守卫被绕过
        try {
          useAuthStore().user = null
        } catch {
          // Pinia 未激活（如部分单测环境）时跳过，不影响跳转流程
        }
        ElMessage.warning('登录状态已失效，请重新登录')
        router.push({ path: '/login', query: { redirect: router.currentRoute.value.fullPath } })
      } else {
        ElMessage.error(errMsg(error))
      }
    } else {
      ElMessage.error(errMsg(error))
    }
    return Promise.reject(error)
  }
)

export default client
