import { createMemoryHistory, createRouter, createWebHistory, START_LOCATION, type RouterHistory } from 'vue-router'
import { setUnauthorizedHandler } from '@/api/client'
import { embedded, roomy, tell, wantsDesk } from '@/desk/embed'
import { setSkin } from '@/desk/skin'
import { useAuthStore } from '@/stores/auth'
import AppLayout from '@/layouts/AppLayout.vue'
import LoginView from '@/views/LoginView.vue'

// Windows on the desktop keep their own history: the browser has just one, shared by every frame.
function windowHistory(): RouterHistory {
  const h = createMemoryHistory()
  h.replace(location.pathname + location.search)
  return h
}

const router = createRouter({
  history: embedded ? windowHistory() : createWebHistory(),
  routes: [
    { path: '/login', name: 'login', component: LoginView, meta: { public: true, title: 'Sign in' } },
    { path: '/phone', name: 'join-phone', component: () => import('@/views/JoinPhoneView.vue'), meta: { public: true, title: 'Add this phone' } },
    { path: '/desk', name: 'desk', component: () => import('@/views/DeskView.vue'), meta: { title: 'Desktop' } },
    {
      path: '/',
      component: AppLayout,
      children: [
        { path: '', name: 'overview', component: () => import('@/views/OverviewView.vue'), meta: { title: 'Overview', nav: 'overview' } },
        { path: 'servers/new', name: 'add-server', component: () => import('@/views/AddServerView.vue'), meta: { title: 'Add server' } },
        { path: 'servers/:name', name: 'server', component: () => import('@/views/ServerView.vue'), props: true, meta: { title: 'Server', nav: 'overview' } },
        { path: 'servers/:name/services', name: 'services', component: () => import('@/views/ServicesView.vue'), props: true, meta: { title: 'Services', nav: 'overview' } },
        { path: 'servers/:name/tasks', name: 'tasks', component: () => import('@/views/TasksView.vue'), props: true, meta: { title: 'Task manager', nav: 'overview' } },
        { path: 'servers/:name/containers', name: 'containers', component: () => import('@/views/ContainersView.vue'), props: true, meta: { title: 'Containers', nav: 'overview' } },
        { path: 'servers/:name/health', name: 'health', component: () => import('@/views/HealthView.vue'), props: true, meta: { title: 'Settings', nav: 'overview' } },
        { path: 'servers/:name/storage', name: 'storage', component: () => import('@/views/StorageView.vue'), props: true, meta: { title: 'Storage', nav: 'overview' } },
        { path: 'terminal/:name?', name: 'terminal', component: () => import('@/views/TerminalView.vue'), meta: { title: 'Terminal', nav: 'terminal', fitScreen: true } },
        { path: 'files/:name?', name: 'files', component: () => import('@/views/FilesView.vue'), meta: { title: 'Files', nav: 'files', fitScreen: true } },
        { path: 'sync', name: 'sync', component: () => import('@/views/SyncView.vue'), meta: { title: 'Sync', nav: 'sync' } },
        { path: 'desktop/:name?', name: 'desktop', component: () => import('@/views/DesktopView.vue'), meta: { title: 'Remote desktop', nav: 'desktop', fitScreen: true } },
        { path: 'deploy', name: 'deploy', component: () => import('@/views/DeployView.vue'), meta: { title: 'Deploy', nav: 'deploy' } },
        { path: 'run', name: 'run', component: () => import('@/views/RunView.vue'), meta: { title: 'Run', nav: 'run' } },
        { path: 'uptime', name: 'uptime', component: () => import('@/views/UptimeView.vue'), meta: { title: 'Uptime', nav: 'uptime' } },
        { path: 'lab', name: 'lab', component: () => import('@/views/LabView.vue'), meta: { title: 'App lab', nav: 'lab', fitScreen: true } },
        { path: 'phones', name: 'phones', component: () => import('@/views/PhonesView.vue'), meta: { title: 'Phones', nav: 'phones' } },
        { path: 'audit', name: 'audit', component: () => import('@/views/AuditView.vue'), meta: { title: 'Audit log', nav: 'audit' } },
        { path: 'users', name: 'users', component: () => import('@/views/UsersView.vue'), meta: { title: 'Users & access', nav: 'users' } },
      ],
    },
    { path: '/:pathMatch(.*)*', redirect: '/' },
  ],
})

router.beforeEach(async (to, from) => {
  if (to.name === 'join-phone') return true // nobody signs in there
  const auth = useAuthStore()
  if (!auth.loaded) await auth.fetchMe()
  if (to.meta.public) {
    if (to.name === 'login' && auth.user) return { name: 'overview' }
    return true
  }
  if (embedded) {
    if (!auth.user) { tell({ labhub: 'signedout' }); return false }
    if (to.name === 'desk') return { name: 'overview' }
    // Another app opens in a window of its own; another server's pages, and
    // those about every server, do so on their own screen.
    const [was, is] = [from.params.name, to.params.name]
    const app = from.meta.nav && to.meta.nav && to.meta.nav !== from.meta.nav
    const screen = (was && is && was !== is) || to.name === 'overview' || (!was && is && to.meta.nav === 'overview')
    if (from !== START_LOCATION && (app || screen)) {
      tell({ labhub: 'open', path: to.fullPath })
      return false
    }
    return true
  }
  if (!auth.user) return { name: 'login', query: to.fullPath !== '/' ? { next: to.fullPath } : {} }
  // Home is the desktop, where there is room for one.
  if (to.name === 'overview' && (from === START_LOCATION || from.name === 'login') && wantsDesk()) return { name: 'desk' }
  if (to.name === 'desk' && !roomy()) return { name: 'overview' }
  return true
})

router.afterEach((to, _from, failure) => {
  if (failure) return // it stayed where it was
  setSkin(typeof to.params.name === 'string' ? to.params.name : '')
  const t = to.meta.title
  const about = typeof to.params.name === 'string' && to.params.name ? ` — ${to.params.name}` : ''
  tell({ labhub: 'title', title: `${t ?? 'labhub'}${about}`, path: to.fullPath })
  document.title = typeof t === 'string' ? `${t} · labhub` : 'labhub'
})

setUnauthorizedHandler(() => {
  const auth = useAuthStore()
  auth.user = null
  if (embedded) { tell({ labhub: 'signedout' }); return }
  if (router.currentRoute.value.name !== 'login') {
    void router.push({ name: 'login', query: { next: router.currentRoute.value.fullPath } })
  }
})

export default router
