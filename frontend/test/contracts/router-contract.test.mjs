import test from 'node:test'
import assert from 'node:assert/strict'
import { existsSync, readdirSync, readFileSync } from 'node:fs'
import { dirname, extname, join, resolve } from 'node:path'
import { fileURLToPath, pathToFileURL } from 'node:url'

const __dirname = dirname(fileURLToPath(import.meta.url))
const frontendRoot = resolve(__dirname, '..', '..')
const apiRoot = resolve(frontendRoot, 'src', 'api')
const sourceRoot = resolve(frontendRoot, 'src')
const viteConfigPath = resolve(frontendRoot, 'vite.config.ts')
const parentRoot = resolve(frontendRoot, '..')
const backendRoot = process.env.TR_PANEL_BACKEND_ROOT
  ? resolve(process.env.TR_PANEL_BACKEND_ROOT)
  : existsSync(resolve(parentRoot, 'api', 'router.go'))
    ? parentRoot
    : resolve(parentRoot, 'terraria-panel-go')
const backendRouterPath = resolve(backendRoot, 'api', 'router.go')
const backupApiPath = resolve(apiRoot, 'backup.ts')
const tshockDbApiPath = resolve(apiRoot, 'tshockDb.ts')
const tshockDbViewsRoot = resolve(sourceRoot, 'features', 'plugin-server', 'views')
const roomScopePath = resolve(sourceRoot, 'features', 'plugin-server', 'utils', 'roomScope.ts')

const HTTP_METHODS = ['get', 'post', 'put', 'delete', 'patch']
const HTTP_CALL_RE = /api\.(get|post|put|delete|patch)(?:<[^()]*>)?\(\s*([`'"])([^\n]*?)\2/g
const CONFIG_CALL_RE = /url:\s*([`'"])([^\n]*?)\1,\s*[\s\S]{0,200}?method:\s*['"](get|post|put|delete|patch)['"]/g
const WS_LITERAL_RE = /buildAuthenticatedWebSocketUrl\(\s*([`'"])([^\n]*?)\1\s*\)/g
const GROUP_DECL_RE = /\b([A-Za-z_][A-Za-z0-9_]*)\s*:=\s*([A-Za-z_][A-Za-z0-9_]*)\.Group\("([^"]*)"\)/g
const BACKEND_ROUTE_RE = /\b([A-Za-z_][A-Za-z0-9_]*)\.(GET|POST|PUT|DELETE|PATCH)\("([^"]+)"/g

function walk(dir) {
  const entries = readdirSync(dir, { withFileTypes: true })
    .sort((a, b) => a.name.localeCompare(b.name, 'en'))

  return entries.flatMap(entry => {
    const fullPath = join(dir, entry.name)
    if (entry.isDirectory()) {
      return walk(fullPath)
    }
    return [fullPath]
  })
}

function toPosixPath(value) {
  return value.replaceAll('\\', '/')
}

function relativize(filePath) {
  return toPosixPath(filePath).replace(`${toPosixPath(frontendRoot)}/`, '')
}

function normalizeFrontendPath(path) {
  return path
    .trim()
    .replace(/\$\{[^}]+\}/g, '__PARAM__')
    .replace(/\/+/g, '/')
}

function escapeRegExp(value) {
  return value.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
}

function routePatternToRegExp(pathPattern) {
  const segments = pathPattern.split('/').map(segment => {
    if (!segment) {
      return ''
    }
    if (segment.startsWith(':')) {
      return '[^/]+'
    }
    return escapeRegExp(segment)
  })

  return new RegExp(`^${segments.join('/')}$`)
}

function normalizeJoinedPath(prefix, path) {
  return `${prefix}${path}`.replace(/\/+/g, '/')
}

function extractBackendRoutes() {
  const content = readFileSync(backendRouterPath, 'utf8')
  const routes = []
  const prefixes = new Map([['r', '']])
  let groupMatch
  let match

  while ((groupMatch = GROUP_DECL_RE.exec(content)) !== null) {
    const groupName = groupMatch[1]
    const parentName = groupMatch[2]
    const groupPath = groupMatch[3]
    const parentPrefix = prefixes.get(parentName)
    if (parentPrefix === undefined) {
      continue
    }
    prefixes.set(groupName, normalizeJoinedPath(parentPrefix, groupPath))
  }

  while ((match = BACKEND_ROUTE_RE.exec(content)) !== null) {
    const receiver = match[1]
    const rawPath = match[3]
    const prefix = prefixes.get(receiver) ?? ''
    routes.push({
      method: match[2],
      path: normalizeJoinedPath(prefix, rawPath),
    })
  }

  return routes
}

function extractFrontendHttpCalls() {
  const files = walk(apiRoot).filter(file => extname(file) === '.ts' && !file.endsWith('/client.ts'))
  const calls = []

  for (const file of files) {
    const content = readFileSync(file, 'utf8')
    let match

    while ((match = HTTP_CALL_RE.exec(content)) !== null) {
      calls.push({
        file: relativize(file),
        method: match[1].toUpperCase(),
        path: `/api${normalizeFrontendPath(match[3])}`,
      })
    }

    while ((match = CONFIG_CALL_RE.exec(content)) !== null) {
      calls.push({
        file: relativize(file),
        method: match[3].toUpperCase(),
        path: `/api${normalizeFrontendPath(match[2])}`,
      })
    }
  }

  return uniqueBy(calls, call => `${call.method} ${call.path} ${call.file}`)
}

function extractFrontendWebSocketLiterals() {
  const files = walk(sourceRoot).filter(file => ['.ts', '.vue', '.tsx'].includes(extname(file)))
  const calls = []

  for (const file of files) {
    const content = readFileSync(file, 'utf8')
    let match

    while ((match = WS_LITERAL_RE.exec(content)) !== null) {
      calls.push({
        file: relativize(file),
        path: normalizeFrontendPath(match[2]),
      })
    }
  }

  return uniqueBy(calls, call => `${call.path} ${call.file}`)
}

function uniqueBy(items, keyFn) {
  const seen = new Set()
  return items.filter(item => {
    const key = keyFn(item)
    if (seen.has(key)) {
      return false
    }
    seen.add(key)
    return true
  })
}

function hasBackendMatch(routes, method, path) {
  return routes.some(route => route.method === method && routePatternToRegExp(route.path).test(path))
}

function formatEntries(entries) {
  return entries.map(entry => `${entry.method || 'WS'} ${entry.path} <- ${entry.file}`).join('\n')
}

function exportedFunctionSource(source, name) {
  const marker = `export function ${name}(`
  const start = source.indexOf(marker)
  assert.notStrictEqual(start, -1, `src/api/tshockDb.ts 缺少 ${name} 导出。`)

  const next = source.indexOf('\nexport function ', start + marker.length)
  return source.slice(start, next === -1 ? source.length : next)
}

function interfaceSource(source, name) {
  const marker = `export interface ${name} {`
  const start = source.indexOf(marker)
  assert.notStrictEqual(start, -1, `src/api/tshockDb.ts 缺少 ${name} 接口。`)

  const end = source.indexOf('\n}', start)
  assert.notStrictEqual(end, -1, `src/api/tshockDb.ts 中 ${name} 接口没有结束。`)
  return source.slice(start, end + 2)
}

test('frontend API routes are backed by current Gin routes', () => {
  const backendRoutes = extractBackendRoutes()
  const frontendCalls = extractFrontendHttpCalls()
  const unmatched = frontendCalls.filter(call => !hasBackendMatch(backendRoutes, call.method, call.path))

  assert.deepStrictEqual(
    unmatched,
    [],
    `发现前端 API 封装没有后端路由对应：\n${formatEntries(unmatched)}`,
  )
})

test('frontend websocket literals use canonical /api/ws routes that backend still registers', () => {
  const backendRoutes = extractBackendRoutes()
  const frontendWsCalls = extractFrontendWebSocketLiterals()
  const nonCanonical = frontendWsCalls.filter(call => call.path.startsWith('/ws'))
  const unmatched = frontendWsCalls.filter(call => !hasBackendMatch(backendRoutes, 'GET', call.path))

  assert.deepStrictEqual(
    nonCanonical,
    [],
    `发现前端仍在直接使用 legacy /ws 路径：\n${formatEntries(nonCanonical)}`,
  )

  assert.deepStrictEqual(
    unmatched,
    [],
    `发现前端 WebSocket 路径没有后端路由对应：\n${formatEntries(unmatched)}`,
  )
})

test('vite dev proxy keeps websocket upgrade support for /api/ws paths', () => {
  const viteConfig = readFileSync(viteConfigPath, 'utf8')

  assert.match(
    viteConfig,
    /['"]\/api['"]:\s*\{[\s\S]*?\bws:\s*true\b[\s\S]*?\}/,
    'vite.config.ts 的 /api 代理必须显式开启 ws: true，否则开发环境的 /api/ws* 连接会直接落到 Vite 自身端口。',
  )
})

test('backup id API calls URL-encode dynamic backup ids', () => {
  const backupApi = readFileSync(backupApiPath, 'utf8')

  assert.match(
    backupApi,
    /encodeBackupId\s*=\s*\([^)]*id[^)]*\)\s*=>\s*encodeURIComponent\(id\)/,
    '备份 ID 可能包含 #、% 或空格，所有 /backups/:id 请求必须先 encodeURIComponent。',
  )
  assert.doesNotMatch(
    backupApi,
    /`\/backups\/\$\{id\}\//,
    '发现未编码的 /backups/${id}/... 请求，会导致特殊字符备份名恢复失败。',
  )
})

test('TShock DB mutation helpers send roomId as a query parameter', () => {
  const tshockDbApi = readFileSync(tshockDbApiPath, 'utf8')
  const mutationFunctions = [
    'createTShockUser',
    'updateTShockUser',
    'deleteTShockUser',
    'addTShockBan',
    'removeTShockBan',
  ]

  for (const name of mutationFunctions) {
    const source = exportedFunctionSource(tshockDbApi, name)
    assert.match(source, /roomId\?: TShockRoomId/,
      `${name} 必须接收可选 roomId。`)
    assert.match(source, /params:\s*withRoomId\(undefined,\s*roomId\)/,
      `${name} 必须通过 query params 发送 roomId，不能放进请求体。`)
  }
})

test('TShock DB user and ban views forward route roomId through CRUD calls', () => {
  const usersView = readFileSync(resolve(tshockDbViewsRoot, 'Users.vue'), 'utf8')
  const bansView = readFileSync(resolve(tshockDbViewsRoot, 'Bans.vue'), 'utf8')

  assert.match(usersView, /getTShockUsers\(\{[\s\S]*?roomId:\s*roomId\.value[\s\S]*?\}\)/,
    '用户列表必须传递当前 roomId。')
  for (const name of ['createTShockUser', 'updateTShockUser']) {
    assert.match(usersView, new RegExp(`${name}\\([\\s\\S]*?\\},\\s*roomId\\.value\\)`),
      `${name} 页面调用必须传递当前 roomId。`)
  }
  assert.match(usersView, /deleteTShockUser\([^,]+,\s*roomId\.value\)/,
    '删除用户时必须传递当前 roomId。')

  assert.match(bansView, /getTShockBans\(\{[\s\S]*?roomId:\s*roomId\.value[\s\S]*?\}\)/,
    '封禁列表必须传递当前 roomId。')
  assert.match(bansView, /addTShockBan\([\s\S]*?\},\s*roomId\.value\)/,
    '新增封禁时必须传递当前 roomId。')
  assert.match(bansView, /removeTShockBan\([^,]+,\s*roomId\.value\)/,
    '解除封禁时必须传递当前 roomId。')
})

test('TShock region and warp contracts accept TShock 6 string WorldID values', () => {
  const tshockDbApi = readFileSync(tshockDbApiPath, 'utf8')

  for (const name of ['TShockRegion', 'TShockWarp']) {
    assert.match(interfaceSource(tshockDbApi, name), /worldId:\s*number\s*\|\s*string/,
      `${name}.worldId 必须同时支持数值和 TShock 6 GUID 字符串。`)
  }
})

test('TShock room scope rejects partial, unsafe, and non-positive room ids', async () => {
  const roomScope = readFileSync(roomScopePath, 'utf8')
  assert.match(roomScope, /\^\\d\+\$/,
    'roomId 查询必须是完整的十进制数字串，不能接受 1abc、负数或小数。')
  assert.match(roomScope, /const roomId = Number\(raw\)/,
    'roomId 必须整体转换，不能使用会截断尾部字符的 parseInt。')
  assert.match(roomScope, /Number\.isSafeInteger\(roomId\)/,
    'roomId 必须限制为 JavaScript 安全整数。')
  assert.match(roomScope, /roomId > 0/,
    'roomId 必须是正整数，不能把 0 当成房间作用域。')

  const { parseRoomIdQuery } = await import(pathToFileURL(roomScopePath).href)
  for (const invalid of [undefined, null, '', '0', '-1', '1abc', '1.0', ' 1', '9007199254740992', [], [null]]) {
    assert.strictEqual(parseRoomIdQuery(invalid), undefined,
      `roomId=${JSON.stringify(invalid)} 必须被拒绝。`)
  }
  assert.strictEqual(parseRoomIdQuery('1'), 1)
  assert.strictEqual(parseRoomIdQuery('001'), 1)
  assert.strictEqual(parseRoomIdQuery(['2', '3']), 2)
  assert.strictEqual(parseRoomIdQuery(String(Number.MAX_SAFE_INTEGER)), Number.MAX_SAFE_INTEGER)

  for (const name of ['Config.vue', 'Database.vue', 'Users.vue', 'Bans.vue', 'Regions.vue', 'Warps.vue', 'Logs.vue']) {
    const view = readFileSync(resolve(tshockDbViewsRoot, name), 'utf8')
    assert.match(view, /parseRoomIdQuery\(route\.query\.roomId\)/,
      `${name} 必须使用共享的严格 roomId 解析器。`)
    assert.doesNotMatch(view, /Number\.parseInt\([^\n]*roomId|parseInt\([^\n]*roomId/,
      `${name} 不得继续对 roomId 使用 parseInt。`)
  }
})

test('contract test covers at least one frontend HTTP route and websocket literal', () => {
  const frontendCalls = extractFrontendHttpCalls()
  const frontendWsCalls = extractFrontendWebSocketLiterals()

  assert.ok(frontendCalls.length > 0, '未提取到任何前端 HTTP API 路由，说明测试解析逻辑已经失效。')
  assert.ok(frontendWsCalls.length > 0, '未提取到任何前端 WebSocket 路径，说明测试解析逻辑已经失效。')

  for (const method of HTTP_METHODS) {
    assert.ok(
      frontendCalls.some(call => call.method === method.toUpperCase()) || method === 'patch',
      `当前没有提取到 ${method.toUpperCase()} 方法，请确认是仓库事实变化还是解析逻辑失效。`,
    )
  }
})

// An /api path without a route answers the JSON 404 the client reports as
// API_NOT_FOUND (workshop-api-key.test.mjs) instead of the app's index.html.
test('unknown /api paths get a JSON 404 instead of the single-page app', () => {
  const content = readFileSync(backendRouterPath, 'utf8')
  const noRoute = content.slice(content.indexOf('r.NoRoute('))
  assert.match(noRoute, /^r\.NoRoute\(func\(c \*gin\.Context\) \{\s+requestPath := c\.Request\.URL\.Path\s+if isAPIRequestPath\(requestPath\) \{[\s\S]*?respondAPINotFound\(c\)\s+return\s+\}/)
  assert.match(content, /const apiNotFoundCode = "API_NOT_FOUND"/)
  assert.match(content, /c\.AbortWithStatusJSON\(http\.StatusNotFound, gin\.H\{\s+"success": false,\s+"code":\s+apiNotFoundCode,\s+"message": "接口不存在",\s+\}\)/)
})
