import api from './client'

export type PluginConfigScope = 'tshock-core' | 'ssc' | 'plugin' | 'unknown'
export type PluginConfigReloadHint = 'restart-recommended' | 'reload-attempt' | 'unknown'

export interface PluginConfigFile {
  name: string
  relativePath: string
  size: number
  modTime: number
  scope: PluginConfigScope
  format: string
  pluginName: string | null
  reloadHint: PluginConfigReloadHint
  isMain: boolean
}

export interface PluginConfigContent {
  filename: string
  relativePath: string
  scope: PluginConfigScope
  format: string
  pluginName: string | null
  reloadHint: PluginConfigReloadHint
  isMain: boolean
  content: string
  size: number
}

export function getPluginConfigs() {
  return api<{ files: PluginConfigFile[] }>({
    url: '/plugin-configs',
    method: 'get'
  })
}

export function getPluginConfigContent(relativePath: string) {
  return api<PluginConfigContent>({
    url: '/plugin-configs/content',
    method: 'get',
    params: {
      path: relativePath
    }
  })
}

export function savePluginConfig(relativePath: string, content: string, hotReload: boolean = false) {
  return api<{ message: string; saved: boolean; reloaded: boolean }>({
    url: '/plugin-configs/content',
    method: 'put',
    params: {
      path: relativePath
    },
    data: {
      content,
      hotReload
    }
  })
}
