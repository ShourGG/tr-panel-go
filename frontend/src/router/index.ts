import { createRouter, createWebHistory, RouteRecordRaw } from 'vue-router'
import { checkHasUsers } from '@/api/auth'
import { useServerMode } from '@/shared/composables/useServerMode'

const routes: RouteRecordRaw[] = [
  {
    path: '/login',
    name: 'Login',
    component: () => import('@/views/auth/LoginModern.vue'),
    meta: { title: '登录' }
  },
  {
    path: '/register',
    name: 'Register',
    component: () => import('@/views/auth/RegisterModern.vue'),
    meta: { title: '注册' }
  },
  {
    path: '/',
    component: () => import('@/views/layout/MainLayoutNew.vue'),
    children: [
      {
        path: 'dashboard',
        name: 'Dashboard',
        component: () => import('@/features/dashboard/views/Dashboard.vue'),
        meta: { title: '仪表盘', icon: 'DashboardOutlined' }
      },
      {
        path: 'rooms',
        name: 'Rooms',
        component: () => import('@/features/rooms/views/RoomList.vue'),
        meta: { title: '房间', icon: 'HomeOutlined' }
      },
      {
        path: 'players',
        name: 'Players',
        component: () => import('@/features/players/views/PlayerList.vue'),
        meta: { title: '玩家', icon: 'UserOutlined' }
      },
      {
        path: 'modconfig',
        name: 'ModConfig',
        component: () => import('@/features/mods/views/Config.vue'),
        meta: { title: '模组配置', icon: 'AppstoreOutlined' }
      },
      {
        path: 'workshop',
        name: 'Workshop',
        component: () => import('@/features/mods/views/Workshop.vue'),
        meta: { title: 'Steam 创意工坊', icon: 'ShoppingOutlined' }
      },
      {
        path: 'system',
        name: 'System',
        component: () => import('@/features/system/views/Monitor.vue'),
        meta: { title: '系统', icon: 'SettingOutlined' }
      },
      {
        path: 'profile',
        name: 'Profile',
        component: () => import('@/features/system/views/Profile.vue'),
        meta: { title: '个人信息', icon: 'UserOutlined' }
      },
      {
        path: 'files',
        name: 'FileManager',
        component: () => import('@/features/system/views/FileManager.vue'),
        meta: { title: '文件管理', icon: 'FolderOutlined' }
      },
      {
        path: 'backup',
        name: 'Backup',
        component: () => import('@/features/system/views/Backup.vue'),
        meta: { title: '备份管理', icon: 'DatabaseOutlined' }
      },
      {
        path: 'schedule',
        name: 'Schedule',
        component: () => import('@/features/system/views/Schedule.vue'),
        meta: { title: '定时任务', icon: 'ClockCircleOutlined' }
      },
      {
        path: 'plugin-server',
        name: 'PluginServer',
        component: () => import('@/features/plugin-server/views/Index.vue'),
        meta: { title: '插件服管理', icon: 'ApiOutlined' }
      },
      {
        path: 'plugin-server/config',
        name: 'PluginServerConfig',
        component: () => import('@/features/plugin-server/views/Config.vue'),
        meta: { title: '服务端核心配置', icon: 'SettingOutlined' }
      },
      {
        path: 'plugin-server/console',
        name: 'PluginServerConsole',
        component: () => import('@/features/plugin-server/views/Console.vue'),
        meta: { title: '插件服控制台', icon: 'CodeOutlined' }
      },
      {
        path: 'install',
        name: 'Install',
        component: () => import('@/features/system/views/Install.vue'),
        meta: { title: '安装游戏', icon: 'DownloadOutlined' }
      },
      {
        path: 'stats',
        name: 'Stats',
        component: () => import('@/features/system/views/Stats.vue'),
        meta: { title: '玩家统计', icon: 'BarChartOutlined' }
      },
      {
        path: 'panel-logs',
        name: 'PanelLogs',
        component: () => import('@/features/logs/views/PanelLogs.vue'),
        meta: { title: '面板日志', icon: 'FileTextOutlined' }
      },
      {
        path: 'server-logs',
        name: 'ServerLogs',
        component: () => import('@/features/logs/views/ServerLogs.vue'),
        meta: { title: '服务器日志', icon: 'FileTextOutlined' }
      },
      {
        path: 'rooms/:id/logs',
        name: 'RoomLogs',
        component: () => import('@/features/logs/views/RoomLogs.vue'),
        meta: { title: '房间日志', icon: 'FileTextOutlined' }
      },
      {
        path: 'rooms/:id/plugins',
        name: 'TShockPlugins',
        component: () => import('@/features/rooms/views/RoomPlugins.vue'),
        meta: { title: 'TShock 插件管理', icon: 'ApiOutlined' }
      },
      {
        path: 'plugin-config',
        name: 'PluginConfig',
        component: () => import('@/features/plugin-server/views/PluginConfig.vue'),
        meta: { title: '插件配置文件', icon: 'SettingOutlined' }
      },
      {
        path: 'tshock-db',
        name: 'TShockDatabase',
        component: () => import('@/features/plugin-server/views/Database.vue'),
        meta: { title: 'TShock数据库', icon: 'DatabaseOutlined' }
      }
    ]
  },
  {
    path: '/:pathMatch(.*)*',
    name: 'NotFound',
    component: () => import('@/views/layout/NotFound.vue'),
    meta: { title: '页面未找到' }
  }
]
const router = createRouter({
  history: createWebHistory(),
  routes
})

const isPluginOnlyRoute = (path: string) => {
  return path.startsWith('/plugin-server') || path.startsWith('/plugin-config') || path.startsWith('/tshock-db')
}

const isRoomsOnlyRoute = (path: string) => {
  return path === '/dashboard' ||
    path.startsWith('/rooms') ||
    path.startsWith('/players') ||
    path.startsWith('/modconfig') ||
    path.startsWith('/workshop') ||
    path.startsWith('/server-logs')
}

router.beforeEach(async (to, from, next) => {
  document.title = to.meta.title ? `${to.meta.title} - 泰拉瑞亚管理面板` : '泰拉瑞亚管理面板'
  const token = localStorage.getItem('token')
  const whitelist = ['/login', '/register']
  
  if (to.path === '/login' && !token) {
    try {
      const data = await checkHasUsers()
      if (data.success && !data.hasUsers) {
        next('/register')
        return
      }
    } catch (error) {
    }
  }
  if (!token && !whitelist.includes(to.path)) {
    next('/login')
    return
  }

  if (!token) {
    next()
    return
  }

  const { currentMode, loadMode, initialized, refreshModeInBackground } = useServerMode()

  if (whitelist.includes(to.path)) {
    next(currentMode.value === 'rooms' ? '/dashboard' : '/plugin-server')
    return
  }

  const needsSynchronousMode = !initialized.value || to.path === '/'
  if (needsSynchronousMode) {
    await loadMode()
  } else {
    refreshModeInBackground()
  }

  if (to.path === '/') {
    next(currentMode.value === 'rooms' ? '/dashboard' : '/plugin-server')
    return
  }

  if (currentMode.value === 'plugin-server' && isRoomsOnlyRoute(to.path)) {
    next('/plugin-server')
    return
  }

  if (currentMode.value === 'rooms' && isPluginOnlyRoute(to.path)) {
    next('/dashboard')
    return
  }

  next()
})
export default router
