import assert from 'node:assert/strict'
import { mkdir } from 'node:fs/promises'
import { before, after, test } from 'node:test'
import { chromium, expect } from '@playwright/test'
const base = process.env.DESK_TEST_URL || 'http://127.0.0.1:3214'
const output = new URL('../artifacts/open-source-quant/', import.meta.url).pathname.replace(/^\/(\w:)/, '$1')
let browser
before(async () => { await mkdir(output, { recursive: true }); browser = await chromium.launch({ headless: true }) })
after(async () => browser?.close())

async function setup(t, width, remoteOffline = false, waitingMemory = false, modelNames = []) {
  const page = await browser.newPage({ viewport: { width, height: 900 } })
  t.after(() => page.close())
  const errors = [], calls = [], records = []
  page.on('pageerror', e => errors.push(e.message))
  await page.route('**/api/**', route => route.abort())
  await page.routeWebSocket('**/api/**', () => {})
  const strategies = [{ id: 'freqtrade/community/Example.py:Example', name: 'Example', engine: 'freqtrade', timeframe: '5m', origin: 'community', file: '/examples/Example.py', sha256: 'a'.repeat(64) }]
  for (const name of ['Winner', 'Broken', 'Futures']) strategies.push({ ...strategies[0], id: `freqtrade/community/${name}.py:${name}`, name, short: name === 'Futures' })
  for (const name of modelNames) strategies.push({ ...strategies[0], id: `freqtrade/desk/${name}.py:${name}`, name, origin: 'desk' })
  const datasets = [{ pair: 'BTC/USDT:USDT', timeframe: '5m', start: '2026-09-10T00:00:00Z', end: '2026-11-15T06:00:00Z', bars: 19000 }]
  let job = null, hold = false, fail = false, retried = false
  const children = new Map()
  function fullResult(s, config, netReturn = 2.5) {
    return { strategy: s, config, version: '2026.8', createdAt: new Date().toISOString(), bars: 1000, startup: 30,
      summary: { netReturn, maxDrawdown: 3, finalEquity: 10250, winRate: 50, tradeCount: 2, tradeUnit: '已平仓交易', trades: [{ date: '2026-10-01', pnl: 250 }], curve: [{ time: 1790812800, equity: 10000 }, { time: 1790899200, equity: 10250 }], curveLabel: '每日已实现资金', native: {}, assumptions: '现货回测' } }
  }
  function batchReport(complete = false, cancel = false) {
    const entrants = job.config.pkStrategies?.map(id => strategies.find(s => s.id === id)) || strategies
    const items = entrants.map((s, i) => {
      const id = `child-${i}`, status = cancel ? 'cancelled' : !complete ? !waitingMemory && i < 2 ? 'running' : 'queued' : i === 3 ? 'skipped' : i === 2 ? 'error' : 'complete'
      const result = fullResult(s, { ...job.config, strategy: s.id }, i === 1 ? 8 : 2.5)
      const item = { id, strategyName: s.name, status, ...(status === 'running' ? { progress: { stage: 'checking', message: '正在加载 Freqtrade 引擎与策略' } } : {}), ...(status === 'complete' ? { summary: result.summary } : {}), ...(status === 'error' ? { error: '策略依赖未安装，后续策略继续' } : status === 'skipped' ? { error: '合约专用策略' } : {}) }
      children.set(id, { ...item, action: 'run', config: result.config, result })
      return item
    })
    const counts = Object.fromEntries(['complete', 'error', 'skipped', 'cancelled', 'queued', 'running'].map(status => [status, items.filter(i => i.status === status).length]))
    return { items, concurrency: waitingMemory ? 0 : 2, adaptive: true, memory: { availableMB: waitingMemory ? 100 : 3072, percent: waitingMemory ? 99 : 81 }, total: items.length, counts, finished: items.filter(i => !['queued', 'running'].includes(i.status)).length }
  }
  function examReport(complete) {
    const windows = [
      { id: 'y2020', kind: 'year', label: '2020 年', start: '2020-01-01', end: '2020-02-29', partial: true },
      { id: 'm2020-01', kind: 'month', label: '2020 年 1 月', start: '2020-01-01', end: '2020-01-31', partial: false },
    ]
    const items = [
      { id: 'exam-nvda-month', pair: 'NVDA/USDT:USDT', windowId: windows[1].id, status: complete ? 'complete' : 'running' },
      { id: 'exam-sol-year', pair: 'SOL/USDT:USDT', windowId: windows[0].id, status: complete ? 'error' : 'queued' },
    ]
    if (complete) {
      const childConfig = { ...job.config, pair: items[0].pair, start: windows[1].start, end: windows[1].end }
      const result = fullResult(strategies[0], childConfig, 3.25)
      children.set(items[0].id, { action: 'run', status: 'complete', config: childConfig, result })
      items[0].metrics = { ...result.summary, marketReturn: 2, excessReturn: 1.25, sharpe: null, profitFactor: 1.3, sortino: null }
      items[0].dataSource = 'stock_proxy'
      items[1].error = '合约历史数据存在缺口'
      if (retried) {
        items[1] = { ...items[1], status: 'complete', attempt: 2, error: '', metrics: { tradeCount: 0, netReturn: 0, maxDrawdown: 0 } }
      }
    }
    return {
      version: 'v1', asOf: job.config.end, windows, items, total: 2, finished: complete ? 2 : 0, concurrency: 2,
      counts: complete ? { complete: retried ? 2 : 1, error: retried ? 0 : 1 } : { running: 1, queued: 1 },
      summary: {
        version: 'v1', score: complete ? 36.5 : null, provisional: true, scoredMonths: complete ? 1 : 0, plannedMonths: 2,
        coveragePct: complete ? 50 : 0, assets: [], methodology: ['使用完整自然月计算。'],
        components: [{ key: 'return', label: '净收益', weight: 30, points: complete ? 10 : null, rule: '按标的等权。' }],
      },
    }
  }
  let demo = { phase: 'stopped', reserved: false, positions: [], trades: [] }
  await page.exposeFunction('quantInvoke', async (command, args) => {
    calls.push({ command, args })
    if (command === 'connect_engine') { if (remoteOffline) throw new Error('远程服务器离线'); return { engineUrl: 'http://127.0.0.1:18787', executionHost: '服务器', version: 'test' } }
    if (args.path.startsWith('/api/quant-research/')) {
      assert.equal(command, 'quant_request')
      assert.equal(args.method, 'POST')
      const action = args.path.split('/').at(-1), p = JSON.parse(args.body)
      if (action === 'status') return { feeProfiles: { 'BTC/USDT:USDT': { makerBps: 2, takerBps: 4, label: 'Binance USDT-M Demo account fee snapshot', checkedAt: '2026-11-17T06:00:00Z' } }, versions: { freqtrade: '2026.8' }, strategies, datasets, serviceReady: true, workerLimit: 2, activeJob: job && ['queued', 'running'].includes(job.status) ? job : null, records }
      if (action === 'export') return { name: strategies.find(s => s.id === p.strategy).name, source: 'class Example: pass', parameters: '' }
      if (action === 'import') {
        const s = { ...strategies[0], id: 'freqtrade/imported/Imported.py:Imported', name: 'Imported', origin: 'imported' }
        strategies.push(s)
        return { strategies, importedIds: [s.id] }
      }
      if (action === 'import-feed') return { provider: 'licensed fixture', rows: 1 }
      if (action === 'retry-benchmark') {
        assert.deepEqual(p, { job: job.id, caseIds: ['exam-sol-year'], expectedAttempt: 1 })
        retried = true
        records.splice(records.findIndex(r => r.id === job.id), 1)
        const benchmark = { ...job.benchmark, finished: 1, counts: { complete: 1, queued: 1 }, items: [
          job.benchmark.items[0], { ...job.benchmark.items[1], attempt: 2, status: 'queued', error: '' },
        ] }
        job = { ...job, status: 'running', benchmark }
        return { count: 1, requeued: p.caseIds }
      }
      if (action === 'submit') {
        job = { id: crypto.randomUUID(), action: p.operation, status: 'running', createdAt: Date.now()/1000, strategyName: strategies.find(s => s.id === p.strategy).name, config: { ...Object.fromEntries(Object.entries(p).filter(([k]) => k !== 'operation')), feeSource: { kind: p.feeMode === 'custom' ? 'custom' : 'account-snapshot', checkedAt: '2026-11-17T06:00:00Z' } } }
        if (p.operation === 'batch') { job.strategyName = '全部策略 · 4 个'; job.batch = batchReport() }
        if (p.operation === 'benchmark') job.benchmark = examReport(false)
        return job
      }
      if (action === 'cancel') { job = { ...job, status: 'cancelled', error: '已取消服务器任务', ...(job.action === 'batch' ? { batch: batchReport(false, true) } : {}) }; if (job.action === 'batch') records.unshift(job); return {} }
      if (action === 'job') {
        if (children.has(p.job)) return children.get(p.job)
        if (job?.id === p.job && job.status === 'running' && !hold) {
          const s = strategies.find(s => s.id === job.config.strategy)
          if (job.action === 'batch') { job = { ...job, status: 'complete', batch: batchReport(true) }; records.unshift(job) }
          else if (job.action === 'benchmark') { job = { ...job, status: 'complete', benchmark: examReport(true) }; records.unshift(job) }
          else if (fail) job = { ...job, status: 'error', error: '历史数据缺口，请下载历史数据' }
          else {
            job = { ...job, status: 'complete', result: job.action === 'download' ? { message: '数据下载完成', datasets } : { strategy: s, config: job.config, version: '2026.8', createdAt: new Date().toISOString(), bars: 1000, startup: 30,
              summary: { netReturn: 2.5, maxDrawdown: 3, finalEquity: 10250, winRate: 50, tradeCount: 2, tradeUnit: '已平仓交易', trades: [{ date: '2026-10-01', pnl: 250 }], curve: [{ time: 1790812800, equity: 10000 }, { time: 1790899200, equity: 10250 }], curveLabel: '每日已实现资金', native: {}, assumptions: '现货回测' } } }
            if (job.action === 'run') records.unshift(job)
          }
        }
        return records.find(r => r.id === p.job) || job
      }
      throw new Error('Unknown research request: ' + action)
    }
    assert.equal(command, 'engine_request')
    if (args.path.startsWith('/api/quant-execution')) {
      if (args.method === 'POST') {
        const action = args.path.split('/').at(-1)
        if (action === 'start') {
          const body = JSON.parse(args.body)
          assert.equal(body.pair, 'BTC/USDT:USDT'); assert.equal(body.key, undefined)
          demo = { ...demo, phase: 'running', reserved: true, config: body }
        } else if (action === 'pause') demo.phase = 'paused'
        else if (action === 'resume') demo.phase = 'running'
        else if (action === 'stop') demo.phase = 'stopped'
        else if (action === 'reset') demo = { phase: 'stopped', reserved: false, positions: [], trades: [] }
      }
      return { ...demo }
    }
    assert.equal(args.method, 'GET')
    if (args.path === '/api/trader') return { running: false, mode: 'trading' }
    if (args.path === '/api/settings') return { dryRun: true, testnet: true }
    if (args.path === '/api/strategy') return { coins: ['BTCUSDT'], timeframe: '1d' }
    if (args.path === '/api/history') return { datasets: [], gaps: {} }
    if (args.path === '/api/pnl') return { items: [], net: 0 }
    if (args.path === '/api/agent/todo') return { todos: [], revision: 0 }
    return []
  })
  await page.addInitScript(() => { window.isTauri = true; window.__TAURI_INTERNALS__ = { invoke: (cmd, args) => window.quantInvoke(cmd, args) } })
  await page.goto(base + '/?page=quant')
  await expect(page.getByRole('button', { name: '运行本地回测', exact: true })).toBeEnabled()
  return { page, calls, errors, hold: value => { hold = value }, stage: (stage, message) => { job = { ...job, progress: { stage, message } } }, fail: () => { fail = true } }
}

test('PK selects and submits all models beyond six', async t => {
  const modelNames = Array.from({ length: 19 }, (_, i) => `Model${String(i + 1).padStart(2, '0')}`)
  const { page, calls } = await setup(t, 1200, false, false, modelNames)
  await page.getByRole('button', { name: '策略 PK 擂台' }).click()
  await page.getByRole('button', { name: '一键全选我的数学模型' }).click()
  const chips = page.locator('.pk-contender-chip[aria-pressed="true"]')
  await expect(chips).toHaveCount(modelNames.length)
  const last = page.getByRole('button', { name: /Model19/ })
  await last.click()
  await expect(chips).toHaveCount(modelNames.length - 1)
  await last.click()
  await page.getByRole('button', { name: '立即开启 19 策略同场 PK' }).click()
  await expect(page.locator('.pk-fighter-card')).toHaveCount(modelNames.length)
  const submission = calls.find(c => c.args?.path === '/api/quant-research/submit')
  assert.deepEqual(JSON.parse(submission.args.body).pkStrategies, modelNames.map(name => `freqtrade/desk/${name}.py:${name}`))
})

for (const width of [1440, 900]) test(`Freqtrade server research, imports, records and errors at ${width}px`, async t => {
  const { page, calls, errors, fail } = await setup(t, width)
  const lab = page.locator('.quant-open-lab')
  assert.equal(await lab.getByText(/Backtrader|vn\.py|docker compose|研究容器/).count(), 0)
  await lab.getByRole('button', { name: '运行本地回测', exact: true }).click()
  await expect(lab.getByRole('heading', { name: 'Example · 回测结果' })).toBeVisible()
  await expect(lab.locator('.quant-chart canvas').first()).toBeVisible()
  await page.screenshot({ path: `${output}/native-server-${width}.png` })
  await page.getByRole('tab', { name: '回测记录', exact: true }).click()
  await expect(lab.locator('.quant-open-note')).toHaveCount(1)
  await page.reload()
  await page.getByRole('tab', { name: '回测记录', exact: true }).click()
  await lab.getByRole('button', { name: '查看结果', exact: true }).click()
  await expect(lab.getByRole('heading', { name: 'Example · 回测结果' })).toBeVisible()
  await lab.locator('input[type=file][accept=".py"]').setInputFiles({ name: 'Imported.py', mimeType: 'text/plain', buffer: Buffer.from('from freqtrade.strategy import IStrategy\nclass Imported(IStrategy): pass') })
  await expect(lab.getByLabel('Freqtrade 策略', { exact: true })).toHaveValue(/imported/)
  fail()
  await lab.getByRole('button', { name: '运行本地回测', exact: true }).click()
  await expect(lab.getByRole('alert')).toContainText('历史数据缺口')
  await expect(lab.getByRole('heading', { name: 'Example · 回测结果' })).toBeVisible()
  await page.getByRole('tab', { name: '模拟盘', exact: true }).click()
  await expect(lab.getByRole('alert')).toHaveCount(0)
  await expect(lab.getByText('历史数据缺口', { exact: false })).toHaveCount(0)
  assert.equal(calls.some(c => c.command === 'quant_request'), true)
  assert.equal(calls.some(c => c.args?.path?.startsWith('/api/quant-execution/') && c.args.method === 'POST'), false)
  assert.deepEqual(errors, [])
  assert.equal(await lab.evaluate(el => el.scrollWidth > el.clientWidth), false)
})

test('benchmark persists the cutoff and opens the selected asset and window from the report', async t => {
  const { page, calls, errors, hold } = await setup(t, 1200)
  hold(true)
  const mode = page.getByRole('button', { name: '策略基准测试', exact: true })
  await mode.click()
  const workers = page.getByRole('spinbutton', { name: '并发任务上限' })
  await expect(workers).toHaveValue('')
  await workers.fill('33')
  await page.getByRole('button', { name: '开始基准测试' }).click()
  assert.equal(calls.filter(c => c.args?.path === '/api/quant-research/submit').length, 0)
  await workers.fill('3')
  await page.reload()
  await mode.click()
  await expect(workers).toHaveValue('3')
  await page.getByLabel('测试截止日（UTC）').fill('2020-02-29')
  await page.getByRole('button', { name: '开始基准测试' }).click()
  const report = page.getByRole('region', { name: '策略基准测试报告' })
  await expect(report.getByRole('progressbar')).toHaveAttribute('value', '0')
  await expect(report.getByLabel('实时并发')).toHaveText('同时运行 1 项 · 当前并发上限 2 项')
  await page.reload()
  await expect(mode).toHaveAttribute('aria-pressed', 'true')
  await expect(workers).toHaveValue('3')
  await expect(report.getByRole('progressbar')).toHaveAttribute('max', '2')
  hold(false)
  await expect(report.getByRole('progressbar')).toHaveAttribute('value', '2')
  await expect(report).toContainText('36.5')
  for (const width of [900, 1380]) {
    await page.setViewportSize({ width, height: 900 })
    assert.equal(await report.evaluate(el => el.scrollWidth > el.clientWidth), false)
  }
  await report.getByText('查看得分构成与评分规则').click()
  await expect(report.getByRole('table', { name: '评分维度' })).toContainText('10.0 / 30')
  await report.getByLabel('状态', { exact: true }).selectOption('data_coverage')
  const matrix = report.getByRole('table', { name: '分区间回测明细' })
  await expect(matrix.locator('tbody tr')).toHaveCount(1)
  await matrix.getByText('原因', { exact: true }).click()
  await expect(matrix).toContainText('合约历史数据存在缺口')
  hold(true)
  await matrix.getByRole('button', { name: '重试此项' }).click()
  await expect(report.getByRole('progressbar')).toHaveAttribute('value', '1')
  await report.getByLabel('状态', { exact: true }).selectOption('queued')
  await expect(matrix).toContainText('第 2 次')
  hold(false)
  await expect(report.getByRole('progressbar')).toHaveAttribute('value', '2')
  await report.getByLabel('状态', { exact: true }).selectOption('noTrades')
  await expect(matrix).toContainText('完成 · 零成交')
  await report.getByLabel('状态', { exact: true }).selectOption('')
  await report.getByLabel('区间', { exact: true }).selectOption('month')
  await report.getByLabel('标的', { exact: true }).selectOption('NVDA/USDT:USDT')
  await expect(matrix.locator('tbody tr')).toHaveCount(1)
  await expect(matrix).toContainText('+3.25%')
  await expect(matrix).toContainText('含美股代理行情')
  await matrix.getByRole('button', { name: '详情' }).click()
  await expect(page.getByRole('heading', { name: 'Example · 回测结果' })).toBeVisible()
  await expect(page.locator('.quant-result-head')).toContainText('2020-01-31')
  await page.getByRole('tab', { name: '回测记录', exact: true }).click()
  await page.getByRole('button', { name: '查看结果' }).click()
  await expect(report).toContainText('2020-02-29')
  const download = page.waitForEvent('download')
  await report.getByRole('button', { name: '导出报告' }).click()
  assert.ok((await download).suggestedFilename().endsWith('.json'))
  await page.getByRole('tab', { name: '回测记录', exact: true }).click()
  await page.getByRole('button', { name: '载入复验' }).click()
  await expect(mode).toHaveAttribute('aria-pressed', 'true')
  await expect(page.getByLabel('测试截止日（UTC）')).toHaveValue('2020-02-29')
  await expect(workers).toHaveValue('3')
  const requests = calls.filter(c => c.args?.path === '/api/quant-research/submit')
  assert.equal(requests.length, 1)
  const body = JSON.parse(requests[0].args.body)
  assert.equal(body.operation, 'benchmark')
  assert.equal(body.benchmarkAsOf, '2020-02-29')
  assert.equal(body.start, '2020-01-01')
  assert.equal(body.benchmarkWorkers, 3)
  assert.deepEqual(errors, [])
})

test('missing timeframe prepares data automatically, restores download progress and continues the same job', async t => {
  const { page, calls, errors, hold, stage } = await setup(t, 1200)
  hold(true)
  await page.getByLabel('周期', { exact: true }).selectOption('30m')
  await expect(page.getByText('该周期暂无本地行情，回测时会自动下载。', { exact: false })).toBeVisible()
  await page.getByRole('button', { name: '运行本地回测', exact: true }).click()
  stage('downloading', '正在自动补齐 BTC/USDT · 30m 历史行情（含 3 根预热）')
  await expect(page.getByRole('status').filter({ hasText: '正在自动补齐' })).toBeVisible()
  await page.reload()
  await expect(page.getByRole('status').filter({ hasText: '正在自动补齐' })).toBeVisible()
  await expect(page.getByRole('button', { name: '取消任务', exact: true })).toBeVisible()
  stage('backtesting', '数据已就绪，正在运行 Freqtrade 回测')
  await expect(page.getByRole('status').filter({ hasText: '数据已就绪' })).toBeVisible()
  hold(false)
  await expect(page.getByRole('heading', { name: 'Example · 回测结果' })).toBeVisible()
  await expect(page.getByRole('alert')).toHaveCount(0)
  const submitted = calls.filter(c => c.args?.path === '/api/quant-research/submit')
  assert.equal(submitted.length, 1)
  assert.equal(JSON.parse(submitted[0].args.body).operation, 'run')
  assert.equal(JSON.parse(submitted[0].args.body).timeframe, '30m')
  assert.deepEqual(errors, [])
})

test('server job survives desktop reload and navigation; only explicit cancellation cancels', async t => {
  const { page, calls, errors, hold } = await setup(t, 900)
  hold(true)
  await page.getByRole('button', { name: '运行本地回测', exact: true }).click()
  await expect(page.getByRole('button', { name: '取消任务', exact: true })).toBeVisible()
  await page.getByRole('tab', { name: '模拟盘', exact: true }).click()
  await page.reload()
  await expect(page.getByRole('button', { name: '取消任务', exact: true })).toBeVisible()
  assert.equal(calls.filter(c => c.args?.path === '/api/quant-research/cancel').length, 0)
  await page.getByRole('button', { name: '取消任务', exact: true }).click()
  await expect(page.getByRole('button', { name: '运行本地回测', exact: true })).toBeEnabled()
  assert.equal(calls.filter(c => c.args?.path === '/api/quant-research/cancel').length, 1)
  assert.deepEqual(errors, [])
})

test('local research works with the remote server offline and never requests execution', async t => {
  const { page, calls, errors } = await setup(t, 1200, true)
  await page.getByRole('button', { name: '\u8fd0\u884c\u672c\u5730\u56de\u6d4b', exact: true }).click()
  await expect(page.getByRole('heading', { name: 'Example \u00b7 \u56de\u6d4b\u7ed3\u679c' })).toBeVisible()
  await page.getByRole('tab', { name: '\u6a21\u62df\u76d8', exact: true }).click()
  await expect(page.getByRole('heading', { name: '\u6a21\u62df\u76d8\u6682\u4e0d\u542f\u52a8' })).toBeVisible()
  assert.equal(calls.some(c => c.command === 'engine_request' && c.args?.path?.startsWith('/api/quant-')), false)
  assert.equal(calls.some(c => c.args?.path?.startsWith('/api/quant-execution')), false)
  assert.deepEqual(errors, [])
})

test('date shortcuts use UTC, allow custom dates and preserve them when changing strategy', async t => {
  const { page, errors } = await setup(t, 1200)
  const now = new Date(), end = new Date(Date.UTC(now.getUTCFullYear(), now.getUTCMonth(), now.getUTCDate()) - 86400000).toISOString().slice(0, 10)
  for (const [label, months] of [['近一个月', 1], ['近三个月', 3], ['近半年', 6], ['近一年', 12], ['近两年', 24]]) {
    await page.getByRole('button', { name: label, exact: true }).click()
    const anchor = new Date(Date.UTC(now.getUTCFullYear(), now.getUTCMonth() - months, 1))
    const day = Math.min(now.getUTCDate(), new Date(Date.UTC(anchor.getUTCFullYear(), anchor.getUTCMonth() + 1, 0)).getUTCDate())
    const start = new Date(Date.UTC(anchor.getUTCFullYear(), anchor.getUTCMonth(), day)).toISOString().slice(0, 10)
    await expect(page.getByLabel('开始日期 · UTC')).toHaveValue(start)
    await expect(page.getByLabel('结束日期 · UTC')).toHaveValue(end)
    await expect(page.getByRole('button', { name: label, exact: true })).toHaveAttribute('aria-pressed', 'true')
  }
  await page.getByLabel('开始日期 · UTC').fill('2026-01-02')
  await expect(page.locator('.quant-date-presets [aria-pressed=true]')).toHaveCount(0)
  await page.getByLabel('Freqtrade 策略', { exact: true }).selectOption({ label: 'Winner · 5m' })
  await expect(page.getByLabel('开始日期 · UTC')).toHaveValue('2026-01-02')
  assert.deepEqual(errors, [])
})

for (const width of [1440, 900]) test(`batch compares every strategy, restores progress and keeps details at ${width}px`, async t => {
  const { page, calls, errors, hold } = await setup(t, width)
  hold(true)
  await page.getByLabel('搜索策略', { exact: true }).fill('Futures')
  await page.getByLabel('Freqtrade 策略', { exact: true }).selectOption({ label: 'Futures · 合约 · 5m' })
  await expect(page.getByRole('button', { name: '运行本地回测', exact: true })).toBeEnabled()
  await page.getByRole('button', { name: '近一年', exact: true }).click()
  await page.screenshot({ path: `${output}/batch-empty-${width}.png` })
  await page.getByRole('button', { name: '一键并发回测全部 4 个策略', exact: true }).click()
  const report = page.getByRole('region', { name: '批量回测结果', exact: true })
  await expect(report.getByRole('progressbar')).toHaveAttribute('value', '0')
  await expect(report).toContainText('按可用内存自动并发')
  await expect(report).toContainText('当前上限 2 个')
  await expect(report.locator('.quant-batch-status.running')).toHaveCount(2)
  await expect(report).toContainText('等待中2')
  await expect(report.getByText('正在加载 Freqtrade 引擎与策略')).toHaveCount(2)
  await page.reload()
  await expect(page.getByRole('button', { name: '批量 · 全部策略', exact: true })).toHaveAttribute('aria-pressed', 'true')
  await expect(report.getByRole('progressbar')).toHaveAttribute('max', '4')
  await expect(report.locator('.quant-batch-status.running')).toHaveCount(2)
  await report.screenshot({ path: `${output}/batch-concurrent-${width}.png` })
  await expect(page.getByLabel('开始日期 · UTC')).toBeDisabled()
  hold(false)
  await expect(report.getByRole('progressbar')).toHaveAttribute('value', '4')
  await expect(report.locator('tbody tr')).toHaveCount(4)
  await report.getByLabel('批量结果排序').selectOption('return')
  await expect(report.locator('tbody tr').first()).toContainText('Winner')
  await report.screenshot({ path: `${output}/batch-results-${width}.png` })
  await report.getByRole('button', { name: '失败 / 不支持 / 取消', exact: true }).click()
  await expect(report.locator('tbody tr')).toHaveCount(2)
  await report.locator('tr').filter({ hasText: 'Broken' }).getByText('查看原因').click()
  await expect(report.getByText('策略依赖未安装，后续策略继续')).toBeVisible()
  await report.getByRole('button', { name: '成功', exact: true }).click()
  await expect(report.locator('tbody tr')).toHaveCount(2)
  const download = page.waitForEvent('download')
  await report.getByRole('button', { name: '导出汇总', exact: true }).click()
  assert.match((await download).suggestedFilename(), /Freqtrade-batch/)
  await report.locator('tr').filter({ hasText: 'Winner' }).getByRole('button', { name: '查看详情' }).click()
  await expect(page.getByRole('heading', { name: 'Winner · 回测结果' })).toBeVisible()
  await page.getByRole('tab', { name: '回测记录', exact: true }).click()
  await expect(page.locator('.quant-open-note')).toHaveCount(1)
  await page.reload()
  await page.getByRole('tab', { name: '回测记录', exact: true }).click()
  await page.getByRole('button', { name: '查看结果', exact: true }).click()
  await expect(report.locator('tbody tr')).toHaveCount(4)
  const submits = calls.filter(c => c.args?.path === '/api/quant-research/submit')
  assert.equal(submits.length, 1)
  assert.equal(JSON.parse(submits[0].args.body).operation, 'batch')
  assert.equal(calls.some(c => c.args?.path?.startsWith('/api/quant-execution/') && c.args.method === 'POST'), false)
  assert.equal(await page.locator('.quant-open-lab').evaluate(el => el.scrollWidth > el.clientWidth), false)
  assert.deepEqual(errors, [])
})

test('cancelling a batch stops remaining strategies and keeps its record', async t => {
  const { page, hold, calls, errors } = await setup(t, 1200)
  hold(true)
  await page.getByRole('button', { name: '批量 · 全部策略', exact: true }).click()
  await page.getByRole('button', { name: '一键并发回测全部 4 个策略', exact: true }).click()
  await page.getByRole('button', { name: '取消任务', exact: true }).click()
  await expect(page.getByRole('button', { name: '一键并发回测全部 4 个策略', exact: true })).toBeEnabled()
  await expect(page.getByRole('region', { name: '批量回测结果', exact: true }).locator('.quant-batch-status.cancelled')).toHaveCount(4)
  await page.getByRole('tab', { name: '回测记录', exact: true }).click()
  await expect(page.locator('.quant-open-note')).toContainText('已取消')
  assert.equal(calls.filter(c => c.args?.path === '/api/quant-research/cancel').length, 1)
  assert.deepEqual(errors, [])
})

test('memory pressure shows a resumable wait and the report can cancel all tasks', async t => {
  const { page, hold, calls } = await setup(t, 900, false, true)
  hold(true)
  await page.getByRole('button', { name: '一键并发回测全部 4 个策略', exact: true }).click()
  const report = page.getByRole('region', { name: '批量回测结果', exact: true })
  await expect(report).toContainText('当前上限 0 个')
  await expect(report).toContainText('等待可用内存，内存恢复后自动继续。')
  await report.getByRole('button', { name: '取消全部回测', exact: true }).click()
  await expect(report.locator('.quant-batch-status.cancelled')).toHaveCount(4)
  assert.equal(calls.filter(c => c.args?.path === '/api/quant-research/cancel').length, 1)
})

test('futures uses account taker fees, separates slippage and permits short strategies', async t => {
  const { page, calls, errors } = await setup(t, 1200)
  await expect(page.getByLabel('永续合约', { exact: true })).toHaveValue('BTC/USDT:USDT')
  await expect(page.getByText('Binance USDT-M Demo account fee snapshot', { exact: false })).toBeVisible()
  await page.getByText('资金与成交成本', { exact: true }).click()
  await expect(page.getByLabel('单边 taker 手续费 · bps')).toHaveValue('4')
  await expect(page.getByLabel('单边 taker 手续费 · bps')).toBeDisabled()
  await expect(page.getByLabel('单边滑点成本假设 · bps')).toHaveValue('1')
  await page.getByLabel('Freqtrade 策略', { exact: true }).selectOption({ label: 'Futures · 合约 · 5m' })
  await page.getByRole('button', { name: '运行本地回测', exact: true }).click()
  await expect(page.getByRole('heading', { name: 'Futures · 回测结果' })).toBeVisible()
  await expect(page.getByText('当前设置与此结果不同，结果参数以报告为准。')).toHaveCount(0)
  let submission = JSON.parse(calls.filter(c => c.args?.path === '/api/quant-research/submit').at(-1).args.body)
  assert.equal(submission.market, 'futures')
  assert.equal(submission.leverage, 1)
  assert.equal(submission.feeBps, 4)
  assert.equal(submission.slippageBps, 1)
  assert.equal(submission.feeMode, 'account')
  await page.getByLabel('手续费来源').selectOption('custom')
  await expect(page.getByText('当前设置与此结果不同，结果参数以报告为准。')).toBeVisible()
  await page.getByLabel('单边 taker 手续费 · bps').fill('3.5')
  await page.getByLabel('单边滑点成本假设 · bps').fill('2')
  await page.getByRole('button', { name: '运行本地回测', exact: true }).click()
  await expect(page.getByRole('button', { name: '运行本地回测', exact: true })).toBeEnabled()
  await expect(page.getByText('当前设置与此结果不同，结果参数以报告为准。')).toHaveCount(0)
  submission = JSON.parse(calls.filter(c => c.args?.path === '/api/quant-research/submit').at(-1).args.body)
  assert.equal(submission.feeMode, 'custom')
  assert.equal(submission.feeBps, 3.5)
  assert.equal(submission.slippageBps, 2)
  assert.deepEqual(errors, [])
})

for (const width of [1440, 900]) test(`selected leverage persists and reaches single and batch backtests at ${width}px`, async t => {
  const { page, calls, errors } = await setup(t, width)
  const leverage = page.getByLabel('杠杆 · 倍', { exact: true })
  await expect(leverage).toHaveValue('1')
  await leverage.fill('5')
  await expect(page.getByText('5,000 USDT 名义金额', { exact: false })).toBeVisible()
  await page.reload()
  await expect(leverage).toHaveValue('5')
  await page.getByRole('button', { name: '运行本地回测', exact: true }).click()
  await expect(page.getByRole('heading', { name: 'Example · 回测结果' })).toBeVisible()
  await expect(page.locator('.quant-result-head')).toContainText('逐仓 · 5 倍')
  let submission = JSON.parse(calls.filter(c => c.args?.path === '/api/quant-research/submit').at(-1).args.body)
  assert.equal(submission.leverage, 5)
  await page.getByRole('tab', { name: '回测记录', exact: true }).click()
  await expect(page.locator('.quant-open-note').first()).toContainText('逐仓 · 5 倍')
  await page.getByRole('button', { name: '载入复验', exact: true }).click()
  await expect(leverage).toHaveValue('5')
  await leverage.fill('10')
  await page.screenshot({ path: `${output}/leverage-${width}.png` })
  await page.getByRole('button', { name: '一键并发回测全部 4 个策略', exact: true }).click()
  await expect(page.getByRole('region', { name: '批量回测结果', exact: true }).getByRole('progressbar')).toHaveAttribute('value', '4')
  submission = JSON.parse(calls.filter(c => c.args?.path === '/api/quant-research/submit').at(-1).args.body)
  assert.equal(submission.operation, 'batch')
  assert.equal(submission.leverage, 10)
  assert.deepEqual(errors, [])
})

for (const width of [1440, 900]) test(`feature choices persist and licensed import reaches only local research at ${width}px`, async t => {
  const { page, calls, errors } = await setup(t, width)
  await page.getByText('策略可用指标与外部数据', { exact: true }).click()
  await page.getByRole('checkbox', { name: '共用技术指标', exact: false }).check()
  const checkSize = await page.getByRole('checkbox', { name: '共用技术指标', exact: false }).boundingBox()
  assert.ok(checkSize.width <= 20 && checkSize.height <= 20, 'checkbox must not inherit text-input dimensions')
  await page.getByRole('checkbox', { name: 'OI / 主动买卖', exact: false }).check()
  await page.getByRole('checkbox', { name: '恐惧贪婪指数', exact: false }).check()
  const source = JSON.stringify({ symbol: 'BTCUSDT', series: { provider: 'licensed fixture' } })
  await page.getByLabel('导入授权数据 JSON').setInputFiles({ name: 'feed.json', mimeType: 'application/json', buffer: Buffer.from(source) })
  await expect(page.getByText('licensed fixture：已导入 1 条本机研究数据。')).toBeVisible()
  assert.equal(JSON.parse(calls.find(c => c.args?.path === '/api/quant-research/import-feed').args.body).source, source)
  await page.screenshot({ path: `${output}/features-${width}.png` })
  await page.reload()
  await page.getByText('策略可用指标与外部数据', { exact: true }).click()
  await expect(page.getByRole('checkbox', { name: '共用技术指标', exact: false })).toBeChecked()
  await page.getByRole('button', { name: '运行本地回测', exact: true }).click()
  await expect(page.getByRole('heading', { name: 'Example · 回测结果' })).toBeVisible()
  const submission = JSON.parse(calls.filter(c => c.args?.path === '/api/quant-research/submit').at(-1).args.body)
  assert.deepEqual(submission.features.sort(), ['flow', 'sentiment', 'technical'])
  await expect(page.getByText('当前设置与此结果不同，结果参数以报告为准。')).toHaveCount(0)
  assert.deepEqual(errors, [])
})
