import { createRouter, createWebHistory } from 'vue-router'
import { useAuthStore } from '@/stores/auth'

const router = createRouter({
  history: createWebHistory(),
  routes: [
    { path: '/', name: 'home', component: () => import('@/views/Home.vue') },
    { path: '/skills/:owner/:name', name: 'skill-detail', component: () => import('@/views/SkillDetail.vue') },
    { path: '/rankings', name: 'rankings', component: () => import('@/views/Rankings.vue') },
    { path: '/login', name: 'login', component: () => import('@/views/Login.vue') },
    { path: '/register', name: 'register', component: () => import('@/views/Register.vue') },
    { path: '/upload', name: 'upload', component: () => import('@/views/Upload.vue'), meta: { requiresAuth: true } },
    { path: '/edit/:owner/:name', name: 'skill-edit', component: () => import('@/views/Edit.vue'), meta: { requiresAuth: true } },
    { path: '/my', name: 'my-skills', component: () => import('@/views/MySkills.vue'), meta: { requiresAuth: true } },
    { path: '/favorites', name: 'favorites', component: () => import('@/views/Favorites.vue'), meta: { requiresAuth: true } },
    { path: '/account', name: 'account', component: () => import('@/views/Account.vue'), meta: { requiresAuth: true } },
    { path: '/tokens', name: 'tokens', component: () => import('@/views/Tokens.vue'), meta: { requiresAuth: true } },
    {
      path: '/admin',
      name: 'admin',
      component: () => import('@/views/Admin.vue'),
      meta: { requiresAuth: true, requiresAdmin: true }
    },
    { path: '/:pathMatch(.*)*', redirect: '/' }
  ],
  scrollBehavior: () => ({ top: 0 })
})

router.beforeEach(async (to) => {
  const auth = useAuthStore()
  if (!auth.checked) await auth.fetchMe()
  if (to.meta.requiresAuth && !auth.isLoggedIn) {
    return { path: '/login', query: { redirect: to.fullPath } }
  }
  if (to.meta.requiresAdmin && auth.user?.role !== 'admin') {
    return { path: '/' }
  }
})

export default router
