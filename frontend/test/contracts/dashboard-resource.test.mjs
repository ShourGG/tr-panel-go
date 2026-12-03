import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import { createContext, runInContext } from 'node:vm'
import test from 'node:test'

const require = createRequire(import.meta.url)
const ts = require('typescript')
const dashboard = new URL('../../src/features/dashboard/views/Dashboard.vue', import.meta.url)
const source = readFileSync(dashboard, 'utf8')
const dataLoader = source.slice(source.indexOf('// --- Data Loading ---'), source.indexOf('const resizeHandler'))
const { outputText } = ts.transpileModule(dataLoader, { compilerOptions: { target: ts.ScriptTarget.ES2022 } })

function mountLoader({ resources, players }) {
  const stats = { cpuUsage: null, memoryUsage: null, totalMemory: null }
  const systemInfo = { serverUptimeSeconds: 0 }
  const chart = []
  const context = createContext({
    stats,
    systemInfo,
    console: { error: () => {} },
    dashboardRequestInFlight: false,
    dashboardResourceRequestInFlight: false,
    getSystemInfo: resources,
    getRooms: async () => ({ success: true, data: [] }),
    getPlayers: players,
    pushChartPoint: (cpu, memory) => chart.push([cpu, memory]),
    rooms: { value: [] },
    isServerRunning: { value: false },
    onlinePlayerList: { value: [] },
    isRoomActive: () => false,
    loadRecentActivities: async () => {},
  })
  runInContext(outputText, context)
  return { loadData: runInContext('loadData', context), stats, systemInfo, chart }
}

const turn = () => new Promise(resolveTurn => setImmediate(resolveTurn))

test('a pending player request does not block the initial or next metrics sample', async () => {
  let releasePlayers
  const waitForPlayers = new Promise(resolvePlayers => { releasePlayers = resolvePlayers })
  let samples = 0
  const { loadData, stats, systemInfo, chart } = mountLoader({
    resources: async () => ({
      success: true, data: { cpu: ++samples * 12.5, memory: 37.5, totalMemory: 8 * 1024 ** 3, serverUptime: 89 },
    }),
    players: () => waitForPlayers,
  })
  const firstLoad = loadData()
  try {
    await turn()
    assert.equal(stats.totalMemory, 8 * 1024 ** 3)
    assert.equal(systemInfo.serverUptimeSeconds, 89)
    assert.deepEqual(chart, [[12.5, 37.5]])

    await loadData()
    await turn()
    assert.equal(stats.cpuUsage, 25)
    assert.deepEqual(chart, [[12.5, 37.5], [25, 37.5]])
  } finally {
    releasePlayers({ success: true, data: [] })
    await firstLoad
  }
})
test('actual zero percentages stay zero and unavailable samples create a chart gap', async () => {
  let samples = 0
  const { loadData, stats, chart } = mountLoader({
    resources: async () => {
      samples++
      if (samples === 1) return { success: true, data: { cpu: 0, memory: '0.0', totalMemory: '4294967296' } }
      if (samples === 2) throw new Error('metrics unavailable')
      return { success: true, data: { cpu: 'bad input', memory: 100, totalMemory: 0 } }
    },
    players: async () => ({ success: true, data: [] }),
  })
  await loadData()
  assert.equal(stats.totalMemory, 4294967296)
  assert.equal(stats.cpuUsage, 0)
  assert.equal(stats.memoryUsage, 0)
  await loadData()
  assert.equal(stats.totalMemory, null)
  await loadData()
  assert.deepEqual(chart, [[0, 0], [null, null], [null, null]])
})
