import { defineStore } from 'pinia'
import client from '@/api/client'

export interface AuthUser {
  id: number
  username: string
  role: string
}

export const useAuthStore = defineStore('auth', {
  state: () => ({
    user: null as AuthUser | null,
    checked: false
  }),
  getters: {
    isLoggedIn: (state) => !!state.user
  },
  actions: {
    async fetchMe() {
      try {
        const { data } = await client.get<AuthUser>('/auth/me')
        this.user = data
      } catch {
        this.user = null
      } finally {
        this.checked = true
      }
    },
    async login(username: string, password: string, remember = false) {
      const { data } = await client.post<AuthUser>('/auth/login', { username, password, remember })
      this.user = data
      return data
    },
    async register(username: string, password: string) {
      const { data } = await client.post<AuthUser>('/auth/register', { username, password })
      this.user = data
      return data
    },
    async changePassword(oldPassword: string, newPassword: string) {
      // 后端会清空该用户全部会话：调用成功后必须重新登录
      await client.post('/auth/password', { old_password: oldPassword, new_password: newPassword })
    },
    async logout() {
      try {
        await client.post('/auth/logout')
      } finally {
        this.user = null
      }
    }
  }
})
