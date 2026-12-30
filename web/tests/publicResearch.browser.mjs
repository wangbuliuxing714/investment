import assert from 'node:assert/strict'
import { createRequire } from 'node:module'
import { test } from 'node:test'

const require = createRequire(import.meta.url)
const { chromium, expect } = require(process.env.DESK_PLAYWRIGHT_MODULE || '@playwright/test')

const at = '2026-12-29T10:00:00Z'
const stock = {
  status: 'partial', symbol: 'TSLA', sourceThrough: '2026-12-29', source: 'https://example.org/TSLA',
  warning: '数据更新中', method: '主动买入额减去主动卖出额', fetchedAt: at, windowNetUSD: null,
  rows: [{ date: '2026-12-29', buyUSD: 13500, sellUSD: 16000, netUSD: -2500, intraday: true }],
}
const search = {
  status: 'ok', source: 'Exa', cached: true, fetchedAt: at,
  results: [
    { title: '财报', url: 'https://example.org/ir', publishedAt: at, snippet: '季度报告' },
    { title: '非法链接', url: 'javascript:alert(1)', snippet: '<img src=x />' },
    { title: '带凭据的链接', url: 'https://example.org@other.test', snippet: 'x'.repeat(400) },
  ],
}

function logs() {
  const entries = []
  function append(name, args, result) {
    entries.push({ id: entries.length + 1, role: 'tool', name, at, text: JSON.stringify(args) })
    if (result) entries.push({ id: entries.length + 1, role: 'result', name, at, text: JSON.stringify(result) })
  }
  append('websearch', { query: 'TSLA' }, search)
  append('get_stock_flow', { symbol: 'TSLA' }, stock)
  append('websearch', { query: 'empty' }, { ...search, results: [] })
  append('websearch', { query: 'failed' }, { status: 'unavailable', error: '稍后重试' })
  append('get_stock_flow', { symbol: 'MU' })
  return entries
}

async function load(page) {
  const responses = {
    '/api/trader': { mode: 'trading', conversationId: 'trading', running: false, busy: false },
    '/api/agent/log': logs(),
    '/api/settings': { hasBinanceKey: false, modelName: 'Test', testnet: true },
    '/api/strategy': { coins: ['BTCUSDT'], name: 'Test' },
  }
  await page.routeWebSocket('**/api/**', () => {})
  await page.route('**/api/**', route => {
    const path = new URL(route.request().url()).pathname
    return route.fulfill({ json: responses[path] || [] })
  })
  await page.goto(process.env.DESK_TEST_URL || 'http://127.0.0.1:3210')
}

for (const width of [1440, 390]) test(`search and stock research at ${width}px`, async t => {
  const browser = await chromium.launch({ headless: true })
  t.after(() => browser.close())
  const page = await browser.newPage({ viewport: { width, height: 950 } })
  const errors = []
  page.on('pageerror', error => errors.push(error.message))
  page.on('requestfailed', request => errors.push(request.url()))
  await load(page)
  const searches = page.locator('[data-tool="websearch"]')
  const stocks = page.locator('[data-tool="get_stock_flow"]')
  const first = searches.first()
  await expect(first.locator('.call-preview')).toContainText('TSLA · 3 条结果')
  await first.locator('.call-head').click()
  const links = first.getByRole('link')
  await expect(links).toHaveCount(1)
  await expect(links).toHaveAttribute('href', 'https://example.org/ir')
  await expect(links).toHaveAttribute('rel', 'noopener noreferrer')
  await expect(first.locator('img')).toHaveCount(0)
  await expect(first).toContainText('example.org · 2026-12-29')
  await expect(first).toContainText('发布日期未知')
  assert.ok(await first.evaluate(el => el.scrollWidth <= el.clientWidth + 1))
  await searches.nth(1).locator('.call-head').click()
  await expect(searches.nth(1)).toContainText('没有匹配的网页')
  await searches.last().locator('.call-head').click()
  await expect(searches.last().getByRole('alert')).toContainText('稍后重试')
  await expect(stocks.last()).toContainText('等待结果')
  const flow = stocks.first()
  await flow.locator('.call-head').click()
  await expect(flow).toContainText('盘中暂估')
  await expect(flow.locator('.tool-metrics strong')).toHaveText(['-2,500.00', '—'])
  await expect(flow.locator('.tool-warning')).toContainText('数据更新中')
  await flow.locator('.tool-raw summary').click()
  await expect(flow.locator('.tool-raw pre')).toContainText('"netUSD"')
  assert.ok(await flow.evaluate(el => el.scrollWidth <= el.clientWidth + 1))
  assert.deepEqual(errors, [])
})
