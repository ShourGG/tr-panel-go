import api from './client'
export function getGameInfo() {
  return api({
    url: '/game/install-info',
    method: 'get'
  })
}
export function getInstallProgress() {
  return api({
    url: '/game/install-progress',
    method: 'get'
  })
}

export function installGame(gameType: string, versionCode?: string) {
  return api({
    url: '/game/install',
    method: 'post',
    data: { gameType, versionCode },
    timeout: 600000 
  })
}
export function updateGame(gameType: string, createBackup: boolean, versionCode?: string) {
  return api({
    url: '/game/update',
    method: 'post',
    data: { gameType, createBackup, versionCode },
    timeout: 600000
  })
}
export function repairGameRuntime(gameType: string, continueInstall: boolean = false) {
  return api({
    url: '/game/runtime-repair',
    method: 'post',
    data: { gameType, continueInstall },
    timeout: 600000
  })
}
export function uninstallGame(gameType: string, mode: string = 'full') {
  return api({
    url: '/game/uninstall',
    method: 'post',
    data: { gameType, mode }
  })
}
