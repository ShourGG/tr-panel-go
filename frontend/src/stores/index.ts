import { defineStore } from 'pinia'
export const useAppStore = defineStore('app', {
  state: () => ({
    isCollapse: false,
    serverStatus: 'stopped' as 'running' | 'stopped' | 'starting' | 'stopping',
    serverInfo: {
      version: '',
      type: 'vanilla' as 'vanilla' | 'tmod' | 'tshock',
      port: 7777,
      maxPlayers: 8,
      worldName: ''
    }
  }),
  actions: {
    toggleSidebar() {
      this.isCollapse = !this.isCollapse
    },
    setServerStatus(status: 'running' | 'stopped' | 'starting' | 'stopping') {
      this.serverStatus = status
    },
    setServerInfo(info: any) {
      this.serverInfo = { ...this.serverInfo, ...info }
    }
  }
})
export const useUserStore = defineStore('user', {
  state: () => ({
    token: localStorage.getItem('token') || '',
    userInfo: null as any
  }),
  actions: {
    setToken(token: string) {
      this.token = token
      localStorage.setItem('token', token)
    },
    logout() {
      this.token = ''
      this.userInfo = null
      localStorage.removeItem('token')
    }
  }
})