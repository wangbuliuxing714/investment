import { useEffect, useRef, useState } from 'react'
import { ClipboardList, Download, Layers, Play, Plus, RefreshCw, Swords, Upload, X } from 'lucide-react'
import { DESK_LIGHT_THEME, mountFerroChart, toValueColumns } from '../components/ferroChart'
import { nativeRequest } from '../desktop/transport'
import { BatchResults, type BatchReport } from './BatchResults'
import { BenchmarkReport, type BenchmarkData } from './BenchmarkReport'
import { CurveStabilityPanel } from './CurveStabilityPanel'
import { DemoExecution } from './DemoExecution'
import { IndicatorOverview, type IndicatorOverviewData } from './IndicatorOverview'
import { StrategyPKArena, StrategyPKSelector, type PKChildResult } from './StrategyPK'
import { clampLogValue, computeCurveStability } from './curveAnalytics'
import { dateRanges, recentRange } from './dateRanges'

type DetectedIndicator = { id: string; name: string; origin: 'desk' | 'builtin'; featureGroup?: string | null }
type Strategy = { id: string; name: string; displayName?: string; engine: 'freqtrade'; timeframe: string; origin: string; file: string; sha256: string; parametersSha256?: string | null; fingerprint?: string; short?: boolean; requiredFeatures?: string[]; detectedIndicators?: DetectedIndicator[] }
type Dataset = { pair: string; timeframe: string; bars: number; start: string; end: string }
type FeeProfile = { makerBps: number; takerBps: number; label: string; checkedAt: string }
type PairBreakdownItem = { pair: string; trades: number; wins: number; profitAbs: number; fundingFees: number; winRate: number | null; returnContributionPct: number }
type Config = { strategy: string; pkStrategies?: string[]; pair: string; pairs?: string[]; maxOpenTrades?: number; timeframe: string; start: string; end: string; capital: number; stake: number; stakeMode?: 'fixed' | 'percent'; stakePct?: number; feeBps: number; feeMode?: 'account' | 'custom'; market?: 'futures'; dataSource?: 'stock' | 'stock_proxy'; leverage?: number; slippageBps?: number; stopLossPct?: number | null; takeProfitPct?: number | null; features?: string[]; parameters: Record<string, never>; benchmarkWorkers?: number; benchmarkAsOf?: string }
type Summary = { netReturn: number; maxDrawdown: number; finalEquity: number; winRate: number | null; tradeCount: number; tradeUnit: string; pairCount?: number; maxOpenTrades?: number; pairBreakdown?: PairBreakdownItem[]; curve: { time: number; equity: number }[]; curveLabel: string; trades: Record<string, unknown>[]; native: Record<string, unknown>; assumptions: string; costs?: { commissionBpsPerSide: number; slippageBpsPerSide: number; fundingFees?: number; feeSource?: { label?: string; checkedAt?: string } } }
type Result = { summary: Summary; strategy: Strategy; config: Config; version: string; bars: number; startup: number; createdAt: string; dataPreparation?: { features?: { columns: string[]; sha256: string; groups: string[] } } }
type Job = { id: string; action: 'run' | 'download' | 'batch' | 'benchmark'; status: 'queued' | 'running' | 'complete' | 'error' | 'cancelled'; createdAt: number; strategyName: string; fingerprint?: string; config: Config; error?: string; batch?: BatchReport; benchmark?: BenchmarkData; progress?: { stage: string; message: string }; result?: Result & { datasets?: Dataset[]; message?: string } }
type Library = { versions: { freqtrade: string }; strategies: Strategy[]; datasets: Dataset[]; serviceReady: boolean; workerLimit?: number; activeJob: Job | null; records: Job[]; feeProfiles?: Record<string, FeeProfile>; indicatorOverview?: IndicatorOverviewData }

const request = <T,>(action: string, payload: unknown = {}) => nativeRequest<T>('/api/quant-research/' + action, { method: 'POST', body: JSON.stringify(payload) })
const money = (v: number) => v.toLocaleString('zh-CN', { maximumFractionDigits: 2 })
const percent = (v: number) => `${v > 0 ? '+' : ''}${v.toFixed(2)}%`
const configKey = 'investment-desk.quant.freqtrade.futures.v3'
const benchmarkWorkersKey = 'investment-desk.quant.benchmark.workers'
const maxBenchmarkWorkers = 32
function workerInput(value: string | number | null | undefined) {
  const n = Number(value)
  return Number.isInteger(n) && n >= 1 && n <= maxBenchmarkWorkers ? String(n) : ''
}
const strategyLabel = (s: Strategy) => s.displayName || s.name

const QUICK_PAIRS: readonly { pair: string; label: string; kind: 'crypto' | 'stock'; minStart?: string }[] = [
  { pair: 'BTC/USDT:USDT', label: 'BTC', kind: 'crypto' },
  { pair: 'ETH/USDT:USDT', label: 'ETH', kind: 'crypto' },
  { pair: 'SOL/USDT:USDT', label: 'SOL', kind: 'crypto' },
  { pair: 'BNB/USDT:USDT', label: 'BNB', kind: 'crypto' },
  { pair: 'XRP/USDT:USDT', label: 'XRP', kind: 'crypto' },
  { pair: 'DOGE/USDT:USDT', label: 'DOGE', kind: 'crypto' },
  { pair: 'NVDA/USDT:USDT', label: '英伟达 NVDA', kind: 'stock', minStart: '2026-05-05' },
  { pair: 'MU/USDT:USDT', label: '美光 MU', kind: 'stock', minStart: '2026-05-18' },
  { pair: 'TSLA/USDT:USDT', label: '特斯拉 TSLA', kind: 'stock', minStart: '2026-03-08' },
  { pair: 'AAPL/USDT:USDT', label: '苹果 AAPL', kind: 'stock', minStart: '2026-05-18' },
  { pair: 'MSFT/USDT:USDT', label: '微软 MSFT', kind: 'stock', minStart: '2026-05-28' },
  { pair: 'AMD/USDT:USDT', label: 'AMD', kind: 'stock', minStart: '2026-06-14' },
  { pair: 'AVGO/USDT:USDT', label: '博通 AVGO', kind: 'stock', minStart: '2026-05-28' },
  { pair: 'TSM/USDT:USDT', label: '台积电 TSM', kind: 'stock', minStart: '2026-05-18' },
  { pair: 'QQQ/USDT:USDT', label: '纳指 QQQ', kind: 'stock', minStart: '2026-05-18' },
  { pair: 'XAU/USDT:USDT', label: '黄金 XAU', kind: 'stock', minStart: '2026-01-20' },
]

const PAIR_LABELS: Record<string, string> = Object.fromEntries(QUICK_PAIRS.map(p => [p.pair, p.label]))
const pairDisplay = (pair: string) => PAIR_LABELS[pair] ? `${PAIR_LABELS[pair]} (${pair.split('/')[0]})` : pair

const PORTFOLIO_PRESETS = [
  {
    id: 'cross9',
    label: '跨市场全天候 9 标的（加密+美股+黄金）',
    pairs: ['BTC/USDT:USDT', 'ETH/USDT:USDT', 'SOL/USDT:USDT', 'NVDA/USDT:USDT', 'MU/USDT:USDT', 'TSLA/USDT:USDT', 'AAPL/USDT:USDT', 'QQQ/USDT:USDT', 'XAU/USDT:USDT'],
    maxOpenTrades: 3,
    minStart: '2026-05-18',
  },
  {
    id: 'core6',
    label: '核心龙头 6 标的（BTC+ETH+SOL+英伟达+美光+黄金）',
    pairs: ['BTC/USDT:USDT', 'ETH/USDT:USDT', 'SOL/USDT:USDT', 'NVDA/USDT:USDT', 'MU/USDT:USDT', 'XAU/USDT:USDT'],
    maxOpenTrades: 3,
    minStart: '2026-05-18',
  },
  {
    id: 'crypto6',
    label: '加密主流 6 标的（支持 1~2 年长周期）',
    pairs: ['BTC/USDT:USDT', 'ETH/USDT:USDT', 'SOL/USDT:USDT', 'BNB/USDT:USDT', 'XRP/USDT:USDT', 'DOGE/USDT:USDT'],
    maxOpenTrades: 3,
  },
] as const

const bpsPercent = (bps: number) => `${(bps / 100).toFixed(bps % 1 === 0 ? 2 : 3)}%`
const recentDays = (days: number) => {
  const end = new Date(Date.now() - 86400000)
  const start = new Date(end.getTime() - (days - 1) * 86400000)
  return { start: start.toISOString().slice(0, 10), end: end.toISOString().slice(0, 10) }
}
const latestExamDate = () => new Date(Date.now() - 86400000).toISOString().slice(0, 10)
const normalizePairInput = (raw: string) => {
  const clean = raw.trim().toUpperCase()
  if (!clean) return ''
  if (clean.includes('/USDT:USDT')) return clean
  if (clean.endsWith('/USDT')) return clean + ':USDT'
  if (clean.endsWith('USDT')) return clean.slice(0, -4) + '/USDT:USDT'
  return clean + '/USDT:USDT'
}

function computeRiskMetrics(summary: Summary) {
  let peak = 0
  let ddSum = 0
  for (const pt of summary.curve || []) {
    const eq = Number(pt.equity) || 0
    if (eq > peak) peak = eq
    ddSum += peak > 0 ? ((peak - eq) / peak) * 100 : 0
  }
  const avgDrawdown = summary.curve?.length ? ddSum / summary.curve.length : 0
  let wins = 0, losses = 0, grossWin = 0, grossLoss = 0, curLoss = 0, maxConsecLosses = 0
  let bestTrade = 0, worstTrade = 0
  for (const t of summary.trades || []) {
    const p = Number(t.profit_abs ?? 0)
    if (p > bestTrade) bestTrade = p
    if (p < worstTrade) worstTrade = p
    if (p > 0) {
      wins += 1
      grossWin += p
      curLoss = 0
    } else {
      losses += 1
      grossLoss += Math.abs(p)
      curLoss += 1
      if (curLoss > maxConsecLosses) maxConsecLosses = curLoss
    }
  }
  const total = wins + losses
  const winRate = total > 0 ? (wins / total) * 100 : null
  const avgWin = wins > 0 ? grossWin / wins : 0
  const avgLoss = losses > 0 ? grossLoss / losses : 0
  const rr = avgLoss > 0 ? avgWin / avgLoss : null
  const profitFactor = grossLoss > 0 ? grossWin / grossLoss : grossWin > 0 ? Infinity : null
  const retOverDd = summary.maxDrawdown > 0 ? summary.netReturn / summary.maxDrawdown : null
  return { avgDrawdown, winRate, avgWin, avgLoss, rr, profitFactor, maxConsecLosses, bestTrade, worstTrade, retOverDd }
}

const marketLabel = (c: Config) => {
  if (c.dataSource === 'stock') return '美股现货 · 美元'
  if (c.dataSource === 'stock_proxy') return `U 本位永续 · 逐仓 · ${c.leverage ?? 1} 倍 · 含现货代理价格`
  return c.market === 'futures' ? `U 本位永续 · 逐仓 · ${c.leverage ?? 1} 倍` : '现货（旧口径）'
}
const pairSummaryLabel = (c: Config) => {
  if (c.pairs && c.pairs.length > 1) {
    const head = c.pairs.slice(0, 4).map(p => PAIR_LABELS[p] || p.split('/')[0]).join(' + ')
    return `组合 ${c.pairs.length} 标的（${head}${c.pairs.length > 4 ? ' 等' : ''} · 最多同时 ${c.maxOpenTrades ?? Math.min(3, c.pairs.length)} 笔）`
  }
  return c.pair
}

const futuresConfig = (c: Config): Config => {
  const rest = { ...(c as Config & { maxDrawdownPct?: unknown }) }
  delete rest.maxDrawdownPct
  delete rest.benchmarkWorkers
  delete rest.benchmarkAsOf
  const normalizedPair = c.pair.includes(':') ? c.pair : c.pair + ':USDT'
  const cleanPairs = Array.isArray(c.pairs)
    ? [...new Set(c.pairs.map(p => (p.includes(':') ? p : p + ':USDT')).filter(Boolean))]
    : undefined
  const isMulti = cleanPairs && cleanPairs.length > 1
  return {
    ...rest,
    market: 'futures',
    leverage: c.leverage ?? 1,
    stakeMode: c.stakeMode || 'percent',
    stakePct: c.stakePct ?? 80,
    pair: isMulti ? cleanPairs[0] : normalizedPair,
    pairs: isMulti ? cleanPairs : undefined,
    maxOpenTrades: isMulti ? Math.max(1, Math.min(cleanPairs.length, Math.round(c.maxOpenTrades ?? 3))) : undefined,
    feeMode: c.market === 'futures' ? c.feeMode || 'account' : 'account',
    slippageBps: c.slippageBps ?? 1,
  }
}

const sameSettings = (record: Config, current: Config, effectiveFee: number) =>
  (['strategy', 'pair', 'timeframe', 'start', 'end', 'capital', 'stake', 'market'] as const).every(key => record[key] === current[key]) &&
  JSON.stringify(record.pairs || []) === JSON.stringify(current.pairs || []) &&
  (record.maxOpenTrades ?? 1) === (current.maxOpenTrades ?? 1) &&
  (record.leverage ?? 1) === (current.leverage ?? 1) &&
  (record.feeMode ?? 'account') === (current.feeMode ?? 'account') &&
  (record.stakeMode ?? 'fixed') === (current.stakeMode ?? 'fixed') &&
  (record.stakePct ?? 80) === (current.stakePct ?? 80) &&
  (record.stopLossPct ?? null) === (current.stopLossPct ?? null) &&
  (record.takeProfitPct ?? null) === (current.takeProfitPct ?? null) &&
  JSON.stringify([...(record.features || [])].sort()) === JSON.stringify([...(current.features || [])].sort()) &&
  (record.slippageBps ?? 1) === (current.slippageBps ?? 1) && record.feeBps === effectiveFee

const initial = (): Config => {
  const defaults: Config = { strategy: '', pair: 'BTC/USDT:USDT', market: 'futures', leverage: 1, stakeMode: 'percent', stakePct: 80, feeMode: 'account', slippageBps: 1, timeframe: '5m', ...recentRange(1), capital: 10000, stake: 1000, feeBps: 5, parameters: {} }
  try { const c = JSON.parse(localStorage.getItem(configKey) || localStorage.getItem('investment-desk.quant.freqtrade.v2') || 'null'); return c && typeof c.strategy === 'string' && typeof c.pair === 'string' ? futuresConfig({ ...defaults, ...c, parameters: {} }) : defaults } catch { return defaults }
}
function legacyNotes(): Result[] {
  try { const rows = JSON.parse(localStorage.getItem('investment-desk.quant.opensource.v1') || '[]'); return Array.isArray(rows) ? rows.filter(r => r?.strategy?.engine === 'freqtrade' && Number.isFinite(r?.summary?.netReturn)) : [] } catch { return [] }
}

function Curve({ result, logScale }: { result: Result; logScale: boolean }) {
  const host = useRef<HTMLDivElement>(null)
  useEffect(() => {
    if (!host.current || !result.summary.curve.length) return
    let disposed = false
    const mounted = mountFerroChart(host.current, {
      theme: {
        ...DESK_LIGHT_THEME,
        text: '#86868b',
        grid: '#f1f1f3',
      },
      grid: { vertical: false, horizontal: true },
    })
    void mounted.ready.then(fc => {
      if (!fc || disposed) return
      fc.applyPriceScaleOptions({ mode: logScale ? 'logarithmic' : 'normal' })
      const series = fc.addSeries('line', {
        color: '#007aff',
        lineWidth: 2,
        priceLineVisible: false,
        lastValueVisible: false,
      })
      series.setData(toValueColumns(result.summary.curve, logScale ? clampLogValue : undefined))
      fc.fitContent()
    })
    return () => {
      disposed = true
      mounted.destroy()
    }
  }, [result, logScale])
  return <div className="quant-chart" ref={host} role="img" aria-label={result.summary.curveLabel} />
}

export function OpenSourceLab({ ready, executionReady = false }: { ready: boolean; executionReady?: boolean }) {
  const [tab, setTab] = useState<'research' | 'indicators' | 'demo' | 'records'>('research')
  const [library, setLibrary] = useState<Library | null>(null)
  const [config, setConfig] = useState<Config>(initial)
  const [customPairInput, setCustomPairInput] = useState('')
  const [search, setSearch] = useState('')
  const [originFilter, setOriginFilter] = useState<'all' | 'mine' | 'community'>('all')
  const [dirFilter, setDirFilter] = useState<'all' | 'short' | 'longOnly'>('all')
  const [tfFilter, setTfFilter] = useState<string>('all')
  const [busy, setBusy] = useState('')
  const [cancelling, setCancelling] = useState(false)
  const [active, setActive] = useState<Job | null>(null)
  const [mode, setMode] = useState<'single' | 'pk' | 'batch' | 'benchmark'>('single')
  const [benchmarkJob, setBenchmarkJob] = useState<Job | null>(null)
  const [benchmarkAsOf, setBenchmarkAsOf] = useState(latestExamDate)
  const [benchmarkWorkers, setBenchmarkWorkers] = useState(() => {
    try { return workerInput(localStorage.getItem(benchmarkWorkersKey)) } catch { return '' }
  })
  const [pkStrategies, setPkStrategies] = useState<string[]>([])
  const [pkJob, setPkJob] = useState<Job | null>(null)
  const [pkChildResults, setPkChildResults] = useState<Record<string, PKChildResult>>({})
  const [batchJob, setBatchJob] = useState<Job | null>(null)
  const [error, setError] = useState('')
  const [researchError, setResearchError] = useState('')
  const [notice, setNotice] = useState('')
  const [result, setResult] = useState<Result | null>(null)
  const [logScale, setLogScale] = useState(false)
  const [page, setPage] = useState(0)
  const [legacy] = useState(legacyNotes)
  const mounted = useRef(true)
  const cancellingJob = useRef('')

  const examMode = tab === 'research' && mode === 'benchmark'
  const isPortfolio = !examMode && (config.pairs?.length ?? 0) > 1
  const activePairs = isPortfolio ? config.pairs! : [config.pair]
  const activeSlots = isPortfolio ? Math.max(1, Math.min(activePairs.length, config.maxOpenTrades ?? 3)) : 1

  const selected = library?.strategies.find(s => s.id === config.strategy)
  const effectiveFeatures = [...new Set(selected?.requiredFeatures || [])]
  const overviewItems = library?.indicatorOverview?.items || []
  const indicatorAvailable = (id: string, origin: 'desk' | 'builtin') => {
    if (origin === 'builtin') return true
    const match = overviewItems.find(item => item.id === id)
    return match ? match.available : true
  }
  const usesFlow30d = !!selected && (
    (selected.requiredFeatures || []).includes('flow') ||
    (selected.detectedIndicators || []).some(ind => ind.origin === 'desk' && ind.featureGroup === 'flow')
  )
  const startDaysAgo = config.start ? Math.floor((Date.now() - Date.parse(config.start + 'T00:00:00Z')) / 86400000) : 0
  const flowRangeExceeded = mode === 'single' && usesFlow30d && startDaysAgo > 28
  const missingIndicators = mode === 'single' && selected
    ? (selected.detectedIndicators || []).filter(ind => ind.origin === 'desk' && (!indicatorAvailable(ind.id, 'desk') || ind.id === 'stablecoin_supply'))
    : []

  const latestListingMinStart = activePairs.reduce<string | null>((acc, p) => {
    const m = QUICK_PAIRS.find(item => item.pair === p)?.minStart
    if (!m) return acc
    return !acc || m > acc ? m : acc
  }, null)
  const listingDateExceeded = !!latestListingMinStart && !!config.start && config.start < latestListingMinStart

  const feeProfile = !isPortfolio ? library?.feeProfiles?.[config.pair] : undefined
  const effectiveFee = config.feeMode === 'custom' ? config.feeBps : feeProfile?.takerBps ?? 5
  const availableTimeframes = [...new Set((library?.strategies || []).map(s => s.timeframe).filter(Boolean))]
  const choices = (library?.strategies || [])
    .filter(s => {
      if (originFilter === 'mine' && s.origin === 'community') return false
      if (originFilter === 'community' && s.origin !== 'community') return false
      if (dirFilter === 'short' && !s.short) return false
      if (dirFilter === 'longOnly' && s.short) return false
      if (tfFilter !== 'all' && s.timeframe !== tfFilter) return false
      const q = search.trim().toLowerCase()
      if (!q) return true
      return (
        s.name.toLowerCase().includes(q) ||
        (s.displayName || '').toLowerCase().includes(q) ||
        (s.detectedIndicators || []).some(ind => ind.name.toLowerCase().includes(q) || ind.id.toLowerCase().includes(q))
      )
    })
    .sort((a, b) => {
      const rank = (s: Strategy) => (s.origin === 'imported' ? 0 : s.origin === 'desk' ? 1 : 2)
      return rank(a) - rank(b) || strategyLabel(a).localeCompare(strategyLabel(b), 'zh-CN')
    })
  const locked = !!busy || !!active || !ready
  const update = <K extends keyof Config>(field: K, value: Config[K]) => { setConfig(c => ({ ...c, [field]: value })); setResearchError('') }

  function switchScopeMode(target: 'single' | 'portfolio') {
    setResearchError('')
    if (target === 'single') {
      setConfig(c => ({ ...c, pair: c.pairs?.[0] || c.pair || 'BTC/USDT:USDT', pairs: undefined, maxOpenTrades: undefined }))
    } else {
      const preset = PORTFOLIO_PRESETS[0]
      setConfig(c => ({
        ...c,
        pair: preset.pairs[0],
        pairs: [...preset.pairs],
        maxOpenTrades: preset.maxOpenTrades,
        stakeMode: 'percent',
        stakePct: c.stakePct && c.stakePct >= 60 ? c.stakePct : 90,
        start: c.start < preset.minStart ? preset.minStart : c.start,
      }))
    }
  }

  function applyPortfolioPreset(preset: typeof PORTFOLIO_PRESETS[number]) {
    setResearchError('')
    setConfig(c => ({
      ...c,
      pair: preset.pairs[0],
      pairs: [...preset.pairs],
      maxOpenTrades: preset.maxOpenTrades,
      stakeMode: 'percent',
      stakePct: c.stakePct && c.stakePct >= 60 ? c.stakePct : 90,
      start: 'minStart' in preset && preset.minStart && c.start < preset.minStart ? preset.minStart : c.start,
    }))
  }

  function toggleBasketPair(targetPair: string) {
    setResearchError('')
    setConfig(c => {
      const cur = c.pairs && c.pairs.length > 1 ? [...c.pairs] : [c.pair]
      const exists = cur.includes(targetPair)
      if (exists && cur.length <= 2) {
        setNotice('组合模式至少保留 2 个标的；如需测试单标的请切回「单标的」。')
        return c
      }
      const nextPairs = exists ? cur.filter(x => x !== targetPair) : [...cur, targetPair]
      const nextSlots = Math.max(1, Math.min(nextPairs.length, c.maxOpenTrades ?? 3))
      return { ...c, pair: nextPairs[0], pairs: nextPairs, maxOpenTrades: nextSlots }
    })
  }

  function addCustomPair() {
    const formatted = normalizePairInput(customPairInput)
    if (!/^[A-Z0-9]{2,20}\/USDT:USDT$/.test(formatted)) {
      setResearchError('请输入有效的合约代码（例如 LINK 或 LINK/USDT:USDT）')
      return
    }
    setCustomPairInput('')
    setResearchError('')
    setConfig(c => {
      const cur = c.pairs && c.pairs.length > 1 ? [...c.pairs] : [c.pair]
      const nextPairs = cur.includes(formatted) ? cur : [...cur, formatted]
      return { ...c, pair: nextPairs[0], pairs: nextPairs, maxOpenTrades: Math.max(1, Math.min(nextPairs.length, c.maxOpenTrades ?? 3)) }
    })
  }

  useEffect(() => { mounted.current = true; return () => { mounted.current = false } }, [])
  useEffect(() => { try { localStorage.setItem(configKey, JSON.stringify(config)) } catch { /* Server records remain available. */ } }, [config])
  useEffect(() => {
    if (benchmarkWorkers && !workerInput(benchmarkWorkers)) return
    try { localStorage.setItem(benchmarkWorkersKey, benchmarkWorkers) } catch { /* The current session keeps the setting. */ }
  }, [benchmarkWorkers])
  function choose(s: Strategy) {
    const timeframe = s.timeframe || '5m'
    setConfig(c => ({ ...c, strategy: s.id, timeframe, features: [...new Set([...(c.features || []), ...(s.requiredFeatures || [])])], ...(!c.start || !c.end ? recentRange(1) : {}), parameters: {} })); setNotice(''); setResearchError('')
  }
  function togglePkStrategy(id: string) {
    setResearchError('')
    setPkStrategies(prev => {
      if (prev.includes(id)) return prev.filter(x => x !== id)
      return [...prev, id]
    })
  }

  async function connect() {
    setBusy('读取本地策略库'); setError('')
    try {
      const next = await request<Library>('status')
      if (!mounted.current) return
      setLibrary(next); setActive(next.activeJob)
      setPkStrategies(prev => {
        const valid = prev.filter(id => next.strategies.some(s => s.id === id))
        if (valid.length >= 2) return valid
        const mine = next.strategies.filter(s => s.origin !== 'community').map(s => s.id)
        if (mine.length >= 2) return mine.slice(0, 4)
        return [...mine, ...next.strategies.filter(s => s.origin === 'community').map(s => s.id)].slice(0, 3)
      })
      if (next.activeJob) {
        setConfig(futuresConfig(next.activeJob.config))
        if (next.activeJob.action === 'benchmark') {
          setBenchmarkJob(next.activeJob)
          setBenchmarkAsOf(next.activeJob.benchmark?.asOf || next.activeJob.config.end)
          setBenchmarkWorkers(workerInput(next.activeJob.config.benchmarkWorkers))
          setMode('benchmark')
        } else if (next.activeJob.action === 'batch') {
          if (next.activeJob.batch?.pkMode || next.activeJob.config.pkStrategies?.length) {
            setPkJob(next.activeJob)
            if (next.activeJob.config.pkStrategies?.length) setPkStrategies(next.activeJob.config.pkStrategies)
            setMode('pk')
          } else {
            setBatchJob(next.activeJob)
            setMode('batch')
          }
        }
      }
      else if (!next.strategies.some(s => s.id === config.strategy)) {
        const first = next.strategies.find(s => s.origin !== 'community') || next.strategies.find(s => s.name === 'Strategy001') || next.strategies[0]
        if (first) choose(first)
      }
    } catch (e) { if (mounted.current) setError(String(e)) }
    finally { if (mounted.current) setBusy('') }
  }
  useEffect(() => { if (ready) void connect() }, [ready])

  // Stream full child equity curves & trade logs as each PK contender finishes
  useEffect(() => {
    const items = pkJob?.batch?.items || []
    const missing = items.filter(it => it.status === 'complete' && !pkChildResults[it.id])
    if (!ready || missing.length === 0) return
    let cancelled = false
    void Promise.all(
      missing.map(async it => {
        try {
          const child = await request<Job>('job', { job: it.id })
          if (!cancelled && mounted.current && child.result) {
            setPkChildResults(prev => ({ ...prev, [it.id]: child.result as unknown as PKChildResult }))
          }
        } catch { /* Non-fatal; summary metrics still render */ }
      }),
    )
    return () => { cancelled = true }
  }, [ready, pkJob?.id, pkJob?.batch?.finished])

  useEffect(() => {
    if (!ready || !active) return
    let cancelled = false, polling = false
    async function poll() {
      if (polling) return
      polling = true
      try {
        const job = await request<Job>('job', { job: active!.id })
        if (cancelled) return
        const isPkBatch = job.action === 'batch' && !!(job.batch?.pkMode || job.config.pkStrategies?.length)
        if (isPkBatch) setPkJob(current => !current || current.id === job.id ? job : current)
        else if (job.action === 'batch') setBatchJob(current => !current || current.id === job.id ? job : current)
        else if (job.action === 'benchmark') setBenchmarkJob(current => !current || current.id === job.id ? job : current)
        if (job.status === 'complete' || job.status === 'error' || job.status === 'cancelled') {
          const next = await request<Library>('status')
          if (cancelled) return
          setLibrary(next)
          setActive(null)
          cancellingJob.current = ''; setCancelling(false)
          if (job.status === 'error') setResearchError(job.error || '本地任务失败')
          else if (job.action === 'benchmark') setNotice(job.status === 'cancelled' ? '基准测试已取消，已完成的区间保存在回测记录中。' : '基准测试已结束，成绩单已保存到回测记录。')
          else if (isPkBatch) setNotice(`策略 PK ${job.status === 'cancelled' ? '已中止' : '对决揭晓'}：成功完赛 ${job.batch?.counts.complete || 0} 位选手，综合战力评分与净值竞速曲线已生成。`)
          else if (job.action === 'batch') setNotice(`批量回测${job.status === 'cancelled' ? '已取消' : '已结束'}，成功 ${job.batch?.counts.complete || 0} 个，失败 ${job.batch?.counts.error || 0} 个，不支持 ${job.batch?.counts.skipped || 0} 个。结果已保存在本地。`)
          else if (job.status === 'cancelled') setNotice('已取消本地任务。')
          else if (job.action === 'run' && job.result) { setResult(job.result); setPage(0); setNotice('回测完成，完整结果已自动保存在本地。') }
          else setNotice(job.result?.message || '数据下载完成')
          setActive(next.activeJob)
        } else setActive(job)
      } catch (e) { if (!cancelled) setError(`暂时无法读取本地任务，重连后可继续查看：${String(e)}`) }
      finally { polling = false }
    }
    void poll()
    const timer = setInterval(() => void poll(), 1500)
    return () => { cancelled = true; clearInterval(timer) }
  }, [active?.id, ready])

  async function run(operation: 'run' | 'download' | 'batch' | 'pk' | 'benchmark') {
    if (operation === 'pk') {
      if (pkStrategies.length < 2) {
        setResearchError('请至少选择 2 个策略参与同场 PK')
        return
      }
      setBusy('启动多策略并发 PK'); setError(''); setResearchError(''); setNotice('')
      try {
        setPkChildResults({})
        const cleanCfg = futuresConfig(config)
        delete cleanCfg.pkStrategies
        const job = await request<Job>('submit', {
          ...cleanCfg,
          strategy: pkStrategies[0],
          pkStrategies,
          features: [],
          feeBps: effectiveFee,
          parameters: {},
          operation: 'batch',
        })
        if (mounted.current) { setActive(job); setPkJob(job); setMode('pk') }
      } catch (e) { if (mounted.current) setResearchError(String(e)) }
      finally { if (mounted.current) setBusy('') }
      return
    }
    if (!selected && operation !== 'batch') return
    setBusy('提交本地任务'); setError(''); setResearchError(''); setNotice('')
    try {
      const cleanCfg = futuresConfig(config)
      delete cleanCfg.pkStrategies
      const examConfig = operation === 'benchmark' ? {
        pair: 'BTC/USDT:USDT', pairs: undefined, maxOpenTrades: undefined,
        start: '2020-01-01', end: benchmarkAsOf, benchmarkAsOf, benchmarkWorkers: Number(benchmarkWorkers) || 0,
      } : {}
      const job = await request<Job>('submit', { ...cleanCfg, ...examConfig, features: effectiveFeatures, feeBps: effectiveFee, parameters: {}, operation })
      if (mounted.current) {
        setActive(job)
        if (operation === 'batch') { setBatchJob(job); setMode('batch') }
        if (operation === 'benchmark') { setBenchmarkJob(job); setMode('benchmark') }
      }
    }
    catch (e) { if (mounted.current) setResearchError(String(e)) }
    finally { if (mounted.current) setBusy('') }
  }
  async function cancel() {
    if (!active || cancellingJob.current === active.id) return
    cancellingJob.current = active.id; setCancelling(true)
    try { await request('cancel', { job: active.id }); if (mounted.current) setNotice('正在停止任务，已完成结果会保留。') }
    catch (e) { if (mounted.current) { setError(String(e)); cancellingJob.current = ''; setCancelling(false) } }
  }
  async function importFile(file?: File) {
    if (!file) return
    setBusy('导入策略'); setError('')
    try {
      if (file.size > 256000) throw new Error('策略文件最大 256 KB')
      const next = await request<{ strategies: Strategy[]; importedIds: string[] }>('import', { source: await file.text() })
      if (!mounted.current) return
      setLibrary(l => l && ({ ...l, strategies: next.strategies }))
      const imported = next.strategies.find(s => next.importedIds.includes(s.id))
      if (imported) choose(imported)
      setNotice('自定义策略已保存到本地，可回测或用于模拟盘。')
    } catch (e) { if (mounted.current) setError(String(e)) }
    finally { if (mounted.current) setBusy('') }
  }
  async function importFeed(file?: File) {
    if (!file) return
    setBusy('导入研究数据'); setError('')
    try {
      if (file.size > 200000) throw new Error('单次数据文件最大 200 KB，可分批合并后导入')
      const next = await request<{ provider: string; rows: number }>('import-feed', { source: await file.text() })
      if (mounted.current) {
        setNotice(`${next.provider}：已导入 ${next.rows} 条本机研究数据。`)
        const updated = await request<Library>('status')
        if (mounted.current) setLibrary(updated)
      }
    } catch (e) { if (mounted.current) setError(String(e)) }
    finally { if (mounted.current) setBusy('') }
  }
  async function viewRecord(row: Job) {
    setBusy('读取回测结果'); setError('')
    try {
      const job = await request<Job>('job', { job: row.id })
      if (!mounted.current) return
      if (job.action === 'benchmark') {
        setBenchmarkJob(job)
        setMode('benchmark')
        setTab('research')
      } else if (job.action === 'batch') {
        if (job.batch?.pkMode || job.config.pkStrategies?.length) {
          setPkChildResults({})
          setPkJob(job)
          if (job.config.pkStrategies?.length) setPkStrategies(job.config.pkStrategies)
          setMode('pk')
          setTab('research')
        } else {
          setBatchJob(job)
          setMode('batch')
          setTab('research')
        }
      }
      else if (job.result) { setResult(job.result); setPage(0); setMode('single'); setTab('research') }
    }
    catch (e) { if (mounted.current) setError(String(e)) }
    finally { if (mounted.current) setBusy('') }
  }
  function exportResult() {
    if (!result) return
    const url = URL.createObjectURL(new Blob([JSON.stringify(result, null, 2)], { type: 'application/json' }))
    const link = document.createElement('a'); link.href = url; link.download = `${result.strategy.name}-${result.config.start}.json`; link.click()
    setTimeout(() => URL.revokeObjectURL(url), 1000)
  }
  async function viewBatchItem(id: string) {
    setBusy('读取策略结果'); setError('')
    try { const job = await request<Job>('job', { job: id }); if (job.result && mounted.current) { setResult(job.result); setConfig(futuresConfig(job.result.config)); setPage(0); setMode('single'); setTab('research') } }
    catch (e) { if (mounted.current) setError(String(e)) }
    finally { if (mounted.current) setBusy('') }
  }
  function exportBatch() {
    if (!batchJob) return
    const url = URL.createObjectURL(new Blob([JSON.stringify(batchJob, null, 2)], { type: 'application/json' }))
    const link = document.createElement('a'); link.href = url; link.download = `Freqtrade-batch-${batchJob.config.start}.json`; link.click()
    setTimeout(() => URL.revokeObjectURL(url), 1000)
  }

  function exportBenchmark() {
    if (!benchmarkJob) return
    const url = URL.createObjectURL(new Blob([JSON.stringify(benchmarkJob, null, 2)], { type: 'application/json' }))
    const link = document.createElement('a')
    link.href = url
    link.download = `基准测试-${benchmarkJob.benchmark?.asOf || benchmarkJob.config.end}-${benchmarkJob.id}.json`
    link.click()
    setTimeout(() => URL.revokeObjectURL(url), 1000)
  }

  async function retryBenchmarkCase(id: string, attempt: number) {
    if (!benchmarkJob || busy) return
    const jobId = benchmarkJob.id
    setBusy('重试所选区间'); setResearchError('')
    try {
      const outcome = await request<{ count: number }>('retry-benchmark', { job: jobId, caseIds: [id], expectedAttempt: attempt })
      const job = await request<Job>('job', { job: jobId })
      if (!mounted.current) return
      setBenchmarkJob(job)
      if (job.status === 'queued' || job.status === 'running') setActive(job)
      setNotice(outcome.count ? '已将该区间重新加入队列。' : '该区间状态已更新。')
    } catch (e) { if (mounted.current) setResearchError(String(e)) }
    finally { if (mounted.current) setBusy('') }
  }

  function loadRecordConfig(row: Job) {
    setConfig(futuresConfig(row.config))
    if (row.action === 'benchmark') {
      setBenchmarkAsOf(row.benchmark?.asOf || row.config.end)
      setBenchmarkWorkers(workerInput(row.config.benchmarkWorkers))
      setMode('benchmark')
      setNotice('已载入原测试截止日和交易设置，可用当前策略版本复验。')
    } else {
      const pk = row.config.pkStrategies
      if (pk?.length) setPkStrategies(pk)
      setMode(pk?.length ? 'pk' : row.action === 'batch' ? 'batch' : 'single')
      setNotice('已载入报告参数，含原杠杆与组合设置，使用当前源码和行情重跑。')
    }
    setTab('research')
  }

  const perSlotPct = ((config.stakePct ?? 80) / activeSlots)
  const perSlotStake = (config.capital || 0) * (perSlotPct / 100)

  return <div className="quant-open-lab">
    <div className="quant-tabs" role="tablist" aria-label="量化工作区">
      {([['research', '策略与回测'], ['indicators', '指标概览'], ['demo', '模拟盘'], ['records', '回测记录']] as const).map(([id, label]) => <button key={id} id={`quant-tab-${id}`} role="tab" aria-selected={tab === id} aria-controls={`quant-panel-${id}`} onClick={() => setTab(id)}>{label}{id === 'indicators' && library?.indicatorOverview ? <span>{library.indicatorOverview.available}/{library.indicatorOverview.total}</span> : null}</button>)}
    </div>
    <div className="quant-server-status"><span>{!ready ? '请使用桌面应用' : library?.serviceReady ? `本地已就绪 · Freqtrade ${library.versions.freqtrade}` : '本地策略库待连接'}</span><button disabled={!ready || !!busy} onClick={() => void connect()}><RefreshCw size={13} />刷新策略库</button></div>
    <p className="quant-caption">策略、行情和记录均保存在本机。关闭窗口后回测继续；电脑需保持开机，避免休眠。</p>
    {notice && <p role="status" className="quant-notice">{notice}</p>}
    {error && <pre role="alert" className="quant-error quant-engine-error">{error}</pre>}
    {active && <div className="quant-notice" role="status">{active.progress?.message || (active.status === 'queued' ? '任务已排队，正在准备数据' : active.action === 'benchmark' ? '正在准备策略基准测试' : active.action === 'batch' ? '本地正在准备批量回测' : active.action === 'run' ? '本地正在准备回测' : '本地正在下载历史数据')} · {active.strategyName} · 可离开页面，稍后重连查看。<button disabled={!ready || cancelling} onClick={() => void cancel()}>取消任务</button></div>}
    {tab !== 'records' && tab !== 'indicators' && <fieldset className="quant-selection" disabled={locked}>
      {tab === 'research' && mode === 'batch' ? <div className="quant-batch-scope"><strong>全部 {library?.strategies.length || 0} 个策略</strong><span>按可用内存自动调整并发，所有策略都会执行。</span></div> : tab === 'research' && mode === 'pk' ? <>
        <StrategyPKSelector
          strategies={library?.strategies || []}
          selectedIds={pkStrategies}
          onToggle={togglePkStrategy}
          onSelectPreset={ids => { setPkStrategies(ids); setResearchError('') }}
          disabled={locked}
        />
        <div className="quant-pk-target-hint">
          <strong>统一赛场规则</strong>
          <span>所有参赛策略共享下方完全一致的标的/组合、周期、时间范围与杠杆成本</span>
        </div>
      </> : <>
      <div className="quant-strategy-filters">
        <div className="quant-segmented" role="group" aria-label="按来源筛选策略">
          <button type="button" aria-pressed={originFilter === 'all'} onClick={() => setOriginFilter('all')}>全部</button>
          <button type="button" aria-pressed={originFilter === 'mine'} onClick={() => setOriginFilter('mine')}>我的策略</button>
          <button type="button" aria-pressed={originFilter === 'community'} onClick={() => setOriginFilter('community')}>社区策略</button>
        </div>
        <div className="quant-segmented" role="group" aria-label="按多空方向筛选">
          <button type="button" aria-pressed={dirFilter === 'all'} onClick={() => setDirFilter('all')}>全部方向</button>
          <button type="button" aria-pressed={dirFilter === 'short'} onClick={() => setDirFilter('short')}>多空双向</button>
          <button type="button" aria-pressed={dirFilter === 'longOnly'} onClick={() => setDirFilter('longOnly')}>仅做多</button>
        </div>
        <select aria-label="按周期筛选策略" className="quant-filter-tf" value={tfFilter} onChange={e => setTfFilter(e.target.value)}>
          <option value="all">全部周期</option>
          {availableTimeframes.map(tf => <option key={tf} value={tf}>{tf} 周期</option>)}
        </select>
        <span className="quant-filter-count">匹配 {choices.length} / {library?.strategies.length || 0} 个策略</span>
      </div>
      <label>搜索策略 / 指标<input value={search} onChange={e => setSearch(e.target.value)} placeholder="搜中文名、英文名或指标（如 数学模型、RSI、布林带）" /></label>
      <label>选择策略<select aria-label="Freqtrade 策略" value={config.strategy} onChange={e => { const s = library?.strategies.find(row => row.id === e.target.value); if (s) choose(s) }}><option value="" disabled>选择策略</option>{selected && !choices.some(s => s.id === selected.id) && <option value={selected.id}>{strategyLabel(selected)}（当前未匹配筛选）</option>}{choices.map(s => <option value={s.id} key={s.id}>{strategyLabel(s)}{s.origin === 'imported' && !s.displayName ? ' · 自定义' : ''}{s.short && !strategyLabel(s).includes('多空') ? ' · 多空' : ''}{s.timeframe ? ` · ${s.timeframe}` : ''}</option>)}</select></label>
      </>}
      {examMode ? null : !isPortfolio ? (
        <label>永续合约<input required pattern="[A-Z0-9]{2,20}/USDT:USDT" placeholder="BTC/USDT:USDT" value={config.pair} onChange={e => update('pair', e.target.value.toUpperCase())} /></label>
      ) : (
        <label>已选组合规模<input readOnly value={`${activePairs.length} 个标的 · 最多同时 ${activeSlots} 笔`} /></label>
      )}
      <label>周期<select aria-label="周期" value={config.timeframe} onChange={e => update('timeframe', e.target.value)}>{['1m', '3m', '5m', '15m', '30m', '1h', '2h', '4h', '6h', '8h', '12h', '1d'].map(tf => <option key={tf}>{tf}</option>)}</select></label>
      <label className="quant-import"><Upload size={13} />导入自定义 .py 策略<input type="file" accept=".py" onChange={e => { void importFile(e.target.files?.[0]); e.target.value = '' }} /></label>

      {!examMode && <div className="quant-portfolio-bar">
        <div className="quant-portfolio-top">
          <div className="quant-segmented" role="group" aria-label="标的组合模式">
            <button type="button" aria-pressed={!isPortfolio} onClick={() => switchScopeMode('single')}>单标的</button>
            <button type="button" aria-pressed={isPortfolio} onClick={() => switchScopeMode('portfolio')}><Layers size={12} />多标的组合（共享复利池）</button>
          </div>
          {isPortfolio && (
            <div className="quant-preset-group" role="group" aria-label="一键组合预设">
              <span className="quant-quick-label">一键组合：</span>
              {PORTFOLIO_PRESETS.map(preset => {
                const matched = preset.pairs.length === activePairs.length && preset.pairs.every(p => activePairs.includes(p))
                return (
                  <button
                    key={preset.id}
                    type="button"
                    className="quant-preset-btn"
                    aria-pressed={matched}
                    onClick={() => applyPortfolioPreset(preset)}
                  >
                    {preset.label}
                  </button>
                )
              })}
            </div>
          )}
        </div>

        <div className="quant-quick-pairs" role="group" aria-label="热门加密与美股快捷切换">
          <span className="quant-quick-label">{isPortfolio ? '点选组合成分（蓝底为美股/黄金）：' : '热门标的：'}</span>
          {QUICK_PAIRS.map(item => {
            const selectedPill = isPortfolio ? activePairs.includes(item.pair) : config.pair === item.pair
            return (
              <button
                key={item.pair}
                type="button"
                className={`quant-pair-pill ${item.kind === 'stock' ? 'is-stock' : ''}`}
                aria-pressed={selectedPill}
                onClick={() => isPortfolio ? toggleBasketPair(item.pair) : update('pair', item.pair)}
              >
                {isPortfolio && selectedPill ? '✓ ' : ''}{item.label}
              </button>
            )
          })}
        </div>

        {isPortfolio && (
          <div className="quant-basket-custom">
            <div className="quant-basket-tags">
              {activePairs.map(p => (
                <span key={p} className="quant-basket-tag">
                  {pairDisplay(p)}
                  {activePairs.length > 2 && (
                    <button type="button" aria-label={`移除 ${p}`} onClick={() => toggleBasketPair(p)}><X size={11} /></button>
                  )}
                </span>
              ))}
            </div>
            <div className="quant-basket-add">
              <input
                value={customPairInput}
                onChange={e => setCustomPairInput(e.target.value)}
                onKeyDown={e => { if (e.key === 'Enter') { e.preventDefault(); addCustomPair() } }}
                placeholder="添加其他合约（如 LINK 或 AVAX）"
              />
              <button type="button" onClick={addCustomPair}><Plus size={12} />加入组合</button>
            </div>
          </div>
        )}
      </div>}
    </fieldset>}
    {tab === 'research' && mode === 'single' && selected && <div className="quant-detected-bar">
      <div className="quant-detected-head">
        <strong>当前策略用到的指标（自动检测）</strong>
        <span>{selected.detectedIndicators?.length ? `共检测到 ${selected.detectedIndicators.length} 项` : '未检测到常见指标调用'}</span>
      </div>
      {selected.detectedIndicators && selected.detectedIndicators.length > 0 ? <div className="quant-detected-pills">
        {selected.detectedIndicators.map(ind => {
          const ok = indicatorAvailable(ind.id, ind.origin)
          return <span key={`${ind.origin}-${ind.id}`} className={`quant-ind-badge ${ok ? 'is-available' : 'is-unavailable'}`} title={ind.origin === 'builtin' ? '策略源码自带计算（TA-Lib / qtpylib）' : ok ? '平台共用指标已就绪' : '缺少本地数据，请先导入授权 JSON'}>
            <i className={`quant-dot ${ok ? 'is-available' : 'is-unavailable'}`} />
            {ind.name}
            <small>{ind.origin === 'builtin' ? '自带' : ok ? '平台' : '缺数据'}</small>
          </span>
        })}
      </div> : <p className="quant-caption">该策略使用纯数学状态空间滤波或原生 K 线价格公式，不依赖额外外部受限数据，全周期直接可跑。</p>}
    </div>}
    {tab === 'research' && <section id="quant-panel-research" role="tabpanel" aria-labelledby="quant-tab-research">
      {researchError && <pre role="alert" className="quant-error quant-engine-error">{researchError}</pre>}
      <p className="quant-caption">币安 U 本位永续 · 逐仓 · 支持单标的与多标的跨市场组合并发复利 · 自动扣除手续费、滑点和历史资金费率。</p>
      <div className="quant-run-mode">
        <div className="quant-segmented quant-mode-tabs" role="group" aria-label="回测方式">
          <button type="button" disabled={!!busy} aria-pressed={mode === 'single'} onClick={() => setMode('single')}>单个策略</button>
          <button type="button" disabled={!!busy} aria-pressed={examMode} onClick={() => setMode('benchmark')}><ClipboardList size={13} />策略基准测试</button>
          <button type="button" disabled={!!busy} className="quant-pk-mode-btn" aria-pressed={mode === 'pk'} onClick={() => setMode('pk')}><Swords size={13} />策略 PK 擂台</button>
          <button type="button" disabled={!!busy} aria-pressed={mode === 'batch'} onClick={() => setMode('batch')}>批量 · 全部策略</button>
        </div>
        {examMode ? (
          <button className="quant-primary quant-run-all" type="submit" form="quant-backtest-form" value="benchmark" disabled={locked || !library?.serviceReady || !selected}><Play size={14} />开始基准测试</button>
        ) : mode === 'pk' ? (
          <button className="quant-primary quant-run-all quant-pk-cta" type="submit" form="quant-backtest-form" value="pk" disabled={locked || !library?.serviceReady || pkStrategies.length < 2}>
            <Swords size={14} />开始同场 PK 对决（{pkStrategies.length} 个策略）
          </button>
        ) : (
          <button className="quant-primary quant-run-all" type="submit" form="quant-backtest-form" value="batch" disabled={locked || !library?.serviceReady || !library?.strategies.length}>
            <Play size={14} />一键并发回测全部 {library?.strategies.length || 0} 个策略
          </button>
        )}
      </div>
      <div className="quant-workbench"><form id="quant-backtest-form" className="quant-settings" onSubmit={e => { e.preventDefault(); const act = (e.nativeEvent as SubmitEvent).submitter?.getAttribute('value'); void run(examMode ? 'benchmark' : act === 'run' ? 'run' : act === 'pk' ? 'pk' : 'batch') }}>
        <h2>回测设置</h2><fieldset disabled={locked || !library?.serviceReady}>
          {examMode ? <div className="quant-panel-card">
            <h3>基准测试范围</h3>
            <p>英伟达、美光、苹果、比特币、特斯拉、以太坊、SOL</p>
            <p className="quant-caption">2020–2026 年逐月、逐季、逐年、全区间及近两年。每个标的和区间均使用独立本金。</p>
            <div className="quant-inputs">
              <label>测试截止日（UTC）<input required type="date" min="2020-01-01" max={latestExamDate()} value={benchmarkAsOf} onChange={e => setBenchmarkAsOf(e.target.value)} /></label>
              <label>并发任务上限<input type="number" min={1} max={maxBenchmarkWorkers} step={1} placeholder="自动" value={benchmarkWorkers} onChange={e => setBenchmarkWorkers(e.target.value)} /></label>
            </div>
            <p className="quant-caption">留空自动分配，也可指定 1–{maxBenchmarkWorkers} 项。同时启动数会按本机 CPU 和可用内存调整。</p>
            <p className="quant-caption">美股永续上市前使用现货代理，支持 15m、1h、2h、4h、1d。缺少行情的题目会标明原因。</p>
          </div> : <div className="quant-panel-card">
            <h3>1. 回测时间范围</h3>
            <div className="quant-date-presets" role="group" aria-label="快捷回测区间">
              <button type="button" onClick={() => { setConfig(c => ({ ...c, ...recentDays(25) })); setResearchError(''); setNotice('') }}>近 25 天</button>
              {dateRanges.map(range => { const dates = recentRange(range.months); return <button type="button" key={range.months} aria-pressed={config.start === dates.start && config.end === dates.end} onClick={() => { setConfig(c => ({ ...c, ...dates })); setResearchError(''); setNotice('') }}>{range.label}</button> })}
            </div>
            <div className="quant-inputs"><label>开始日期（UTC）<input required type="date" value={config.start} onChange={e => update('start', e.target.value)} /></label><label>结束日期（UTC）<input required type="date" max={new Date(Date.now() - 86400000).toISOString().slice(0, 10)} value={config.end} onChange={e => update('end', e.target.value)} /></label></div>
            <div className="quant-range-guide">
              <p>• <strong>加密货币主流合约</strong>（BTC / ETH / SOL / BNB 等）：支持近 1 个月 ~ 2 年完整周期。</p>
              <p>• <strong>美股永续</strong>：早期价格用现货代理，代理段资金费率按 0 计算，支持 15m、1h、2h、4h 和 1d。</p>
            </div>
            {listingDateExceeded && latestListingMinStart && activePairs.some(pair => !QUICK_PAIRS.some(row => row.pair === pair && row.kind === 'stock' && !pair.startsWith('XAU/'))) ? (
              <div className="quant-range-alert is-warn" role="alert">
                <div>
                  <strong>早于美股合约上线日期</strong>：当前所选标的中包含 2026 年新上线的美股/黄金永续合约，含预热最早可从 <strong>{latestListingMinStart}</strong> 开始完整回测。
                </div>
                <button type="button" onClick={() => { update('start', latestListingMinStart); setNotice(`已自动将开始日期调整为 ${latestListingMinStart}。`) }}>一键改为 {latestListingMinStart} 起</button>
              </div>
            ) : missingIndicators.length > 0 ? (
              <div className="quant-range-alert is-danger" role="alert">
                <strong>缺少可回测历史数据</strong>：当前策略用到了 {missingIndicators.map(i => i.name).join('、')}，这些数据尚未导入历史 JSON 或不支持旧历史回测，直接运行会失败。
              </div>
            ) : flowRangeExceeded ? (
              <div className="quant-range-alert is-warn" role="alert">
                <div>
                  <strong>时间范围超出 30 天限制</strong>：当前策略依赖币安合约资金流（OI / 主动买卖 / 大户多空比），币安只保留最近 30 天历史，当前开始日期距今约 {startDaysAgo} 天，直接回测会报错。
                </div>
                <button type="button" onClick={() => { setConfig(c => ({ ...c, ...recentDays(25) })); setResearchError(''); setNotice('已自动切换为近 25 天回测区间。') }}>一键改为近 25 天</button>
              </div>
            ) : mode === 'single' && selected ? (
              <div className="quant-range-alert is-ok">
                <i className="quant-dot is-available" />
                <span>当前策略与所选标的在时间范围内均可正常获取，可以直接回测。</span>
              </div>
            ) : null}
          </div>}

          <div className="quant-panel-card">
            <h3>2. 本金、杠杆与交易成本（无压仓 · 全额复利）</h3>
            <div className="quant-inputs">
              <label>初始本金（USDT）<input required type="number" min={10} max={1e9} value={config.capital} onChange={e => update('capital', e.target.valueAsNumber)} /></label>
              <label>保证金模式<select value={config.stakeMode || 'percent'} onChange={e => update('stakeMode', e.target.value as 'fixed' | 'percent')}><option value="percent">比率模式（按当前总资金 % · 复利）</option><option value="fixed">固定模式（固定 USDT）</option></select></label>
              {(config.stakeMode || 'percent') === 'percent' ? (
                <label>{isPortfolio ? '组合总动用资金比率（%）' : '保证金比率（%）'}<input required type="number" min={1} max={99} step={1} value={config.stakePct ?? 80} onChange={e => update('stakePct', e.target.valueAsNumber)} /></label>
              ) : (
                <label>单笔固定保证金（USDT）<input required type="number" min={10} max={config.capital * .99} value={config.stake} onChange={e => update('stake', e.target.valueAsNumber)} /></label>
              )}
              {isPortfolio && (
                <label>最大同时持仓数（1–{activePairs.length} 笔）<input required type="number" min={1} max={activePairs.length} step={1} value={activeSlots} onChange={e => update('maxOpenTrades', e.target.valueAsNumber)} /></label>
              )}
              <label>杠杆倍数（1–125 倍）<input required type="number" min={1} max={125} step={1} value={config.leverage ?? 1} onChange={e => update('leverage', e.target.valueAsNumber)} /></label>
              <label>手续费方式<select value={config.feeMode || 'account'} onChange={e => update('feeMode', e.target.value as 'account' | 'custom')}><option value="account">自动使用账户费率</option><option value="custom">手动填写</option></select></label>
              {(!examMode || config.feeMode === 'custom') && <label>单边手续费（万分之几）<input required type="number" min={0} max={100} step={.1} disabled={config.feeMode !== 'custom'} value={effectiveFee} onChange={e => update('feeBps', e.target.valueAsNumber)} /></label>}
              <label>单边滑点估算（万分之几）<input required type="number" min={0} max={100} step={.1} value={config.slippageBps ?? 1} onChange={e => update('slippageBps', e.target.valueAsNumber)} /></label>
              <label>强制止损 · 亏保证金 %（选填）<input type="number" min={0.1} max={99} step="any" placeholder="留空用策略默认，如 10" value={config.stopLossPct ?? ''} onChange={e => update('stopLossPct', e.target.value === '' ? null : e.target.valueAsNumber)} /></label>
              <label>强制止盈 · 赚保证金 %（选填）<input type="number" min={0.1} max={500} step="any" placeholder="留空用策略默认，如 15" value={config.takeProfitPct ?? ''} onChange={e => update('takeProfitPct', e.target.value === '' ? null : e.target.valueAsNumber)} /></label>
            </div>
            <div className="quant-plain-summary">
              {isPortfolio ? (
                (config.stakeMode || 'percent') === 'percent' ? (
                  <p><strong>多标的共享资金池（无压仓复利）</strong>：<strong>{activePairs.length} 个标的</strong>共用 {money(config.capital || 0)} USDT 初始资金池，最多同时持仓 <strong>{activeSlots} 笔</strong>；总动用上限 <strong>{config.stakePct ?? 80}%</strong>，即每笔分配约当前总权益的 <strong>{perSlotPct.toFixed(1)}%</strong>（首笔约 {money(perSlotStake)} USDT 保证金 × {config.leverage ?? 1} 倍杠杆 ≈ <strong>{money(perSlotStake * (config.leverage ?? 1))} USDT</strong> 仓位）。任一标的平仓盈利后立即汇入总池复利滚动，不压仓。</p>
                ) : (
                  <p><strong>多标的共享资金池（固定保证金）</strong>：<strong>{activePairs.length} 个标的</strong>共用 {money(config.capital || 0)} USDT 资金池，最多同时持仓 <strong>{activeSlots} 笔</strong>，每笔固定用 {money(config.stake || 0)} USDT 保证金 × {config.leverage ?? 1} 倍杠杆 ≈ <strong>{money((config.stake || 0) * (config.leverage ?? 1))} USDT</strong> 仓位。</p>
                )
              ) : (config.stakeMode || 'percent') === 'percent' ? (
                <p><strong>开仓规模（无压仓比率复利）</strong>：初始本金 {money(config.capital || 0)} USDT，每次按当前总资金的 <strong>{config.stakePct ?? 80}%</strong> 下单（首笔约 {money((config.capital || 0) * ((config.stakePct ?? 80) / 100))} USDT）× {config.leverage ?? 1} 倍杠杆 ≈ <strong>{money((config.capital || 0) * ((config.stakePct ?? 80) / 100) * (config.leverage ?? 1))} USDT</strong> 实际仓位；盈利全额复利滚大，无人工压仓限制。</p>
              ) : (
                <p><strong>开仓规模（固定保证金）</strong>：初始本金 {money(config.capital || 0)} USDT，每笔固定用 {money(config.stake || 0)} USDT 保证金 × {config.leverage || 1} 倍杠杆 ≈ <strong>{money((config.stake || 0) * (config.leverage || 1))} USDT</strong> 实际仓位（会覆盖策略自带杠杆）。</p>
              )}
              {examMode && config.feeMode !== 'custom' ? <p>手续费按各标的费率快照计算，缺少快照时按单边 0.05% 估算。单边滑点 {bpsPercent(config.slippageBps ?? 1)}。</p> : <p><strong>交易成本</strong>：开仓和平仓各扣 <strong>{bpsPercent(effectiveFee)}</strong> 手续费 + <strong>{bpsPercent(config.slippageBps ?? 1)}</strong> 滑点，并自动按各合约历史结算计入资金费率。</p>}
              {(config.stopLossPct != null || config.takeProfitPct != null) && <p><strong>盈亏平仓规则</strong>：{config.stopLossPct != null ? `亏保证金 ${config.stopLossPct}% 强制止损` : '止损按策略默认'} · {config.takeProfitPct != null ? `赚保证金 ${config.takeProfitPct}% 强制止盈` : '止盈按策略默认'}。</p>}
              {!examMode && <p className="quant-muted">{config.feeMode === 'custom' ? '当前使用你手动填写的手续费率。' : feeProfile ? `当前费率来源：${feeProfile.label}（更新于 ${new Date(feeProfile.checkedAt).toLocaleString('zh-CN')}）。` : '默认按币安标准吃单费率 0.05%（万分之 5）估算；也可切为手动填写（如万分之 4）。'}</p>}
            </div>
            {(config.leverage ?? 1) > 10 && <div className="quant-range-alert is-warn">
              <strong>高杠杆提示（当前 {config.leverage} 倍）</strong>：Freqtrade 策略的止损/止盈比例按<strong>保证金</strong>计算。高杠杆会等比例压缩价格止损距离（例如 40 倍下 -8% 止损只容忍币价反向波动 0.2%），同时放大手续费占比与强平风险，因此收益会与低杠杆差异极大。
            </div>}
          </div>

          {mode === 'batch' && <p className="quant-caption">批量模式会用上面的标的/组合、周期与资金设置跑完全部 {library?.strategies.length || 0} 个策略（不受搜索筛选影响）。</p>}
          {mode === 'pk' && <p className="quant-caption">已选的 {pkStrategies.length} 个策略将按相同设置分批回测，结果汇总到本场 PK 排名。</p>}
          <div className="quant-start-actions">
            {mode === 'single' && <button className="quant-primary" type="submit" value="run" disabled={!selected}><Play size={13} />{isPortfolio ? `运行组合回测（${activePairs.length} 标的）` : '运行本地回测'}</button>}
            {mode === 'pk' && <button className="quant-primary quant-pk-cta" type="submit" value="pk" disabled={pkStrategies.length < 2}><Swords size={13} />开始 {pkStrategies.length} 策略同场 PK</button>}
          </div>
        </fieldset>{busy && <p role="status" className="quant-caption">{busy}…</p>}
      </form><div className="quant-output" aria-busy={!!active}>
        {examMode ? (
          benchmarkJob?.benchmark ? <>
            <div className="quant-result-head"><h2>{benchmarkJob.strategyName} · 基准成绩单</h2><p>{benchmarkJob.config.timeframe} K 线 · 本金 {money(benchmarkJob.config.capital)} USDT · {benchmarkJob.config.leverage ?? 1} 倍杠杆 · 截至 {benchmarkJob.benchmark.asOf || benchmarkJob.config.end} UTC{benchmarkJob.fingerprint && <> · 策略版本 <code title={benchmarkJob.fingerprint}>{benchmarkJob.fingerprint.slice(0, 10)}</code></>}</p></div>
            <BenchmarkReport key={benchmarkJob.id} report={benchmarkJob.benchmark} status={benchmarkJob.status}
              onInspect={id => void viewBatchItem(id)} onExport={exportBenchmark}
              onRetry={['queued', 'running', 'complete'].includes(benchmarkJob.status) ? (id, attempt) => void retryBenchmarkCase(id, attempt) : undefined}
              retryDisabled={!ready || !!busy || cancelling || (!!active && active.id !== benchmarkJob.id)} />
          </> : <div className="quant-empty"><ClipboardList size={24} /><h2>策略基准成绩单</h2><p>选择策略并开始测试，即可查看总分、各标的成绩和每个区间的回测明细。</p></div>
        ) : mode === 'pk' ? (
          <StrategyPKArena
            report={pkJob?.batch}
            running={!!pkJob && ['queued', 'running'].includes(pkJob.status)}
            cancelling={cancelling}
            disabled={locked}
            configLine={pkJob ? `${marketLabel(pkJob.config)} · ${pairSummaryLabel(pkJob.config)} · ${pkJob.config.timeframe} · ${pkJob.config.start} — ${pkJob.config.end} UTC` : ''}
            initialCapital={pkJob?.config?.capital}
            childResults={pkChildResults}
            onStart={() => void run('pk')}
            onCancel={active && pkJob && active.id === pkJob.id ? () => void cancel() : undefined}
            onInspect={id => void viewBatchItem(id)}
            selectedCount={pkStrategies.length}
          />
        ) : mode === 'batch' ? batchJob?.batch ? <><p className="quant-caption">{marketLabel(batchJob.config)} · {pairSummaryLabel(batchJob.config)} · {batchJob.config.timeframe} · {batchJob.config.start} — {batchJob.config.end} UTC</p><BatchResults report={batchJob.batch} running={['queued', 'running'].includes(batchJob.status)} onView={id => void viewBatchItem(id)} onExport={exportBatch} onCancel={active?.id === batchJob.id ? () => void cancel() : undefined} cancelling={cancelling} disabled={!ready || !!busy} /></> : <div className="quant-empty quant-batch-empty"><h2>并发测试，集中比较</h2><p>用统一条件测试全部策略。成功、失败和不支持的策略都会列出，并自动保存在本地。</p><span>{library?.strategies.length || 0} 个策略待测试</span></div> : !result ? <div className="quant-empty"><h2>选择策略，开始一次回测</h2><p>支持单标的或「加密+美股+黄金」多标的组合共享复利回测。系统自动补齐全部标的行情与预热数据。</p></div> : <>
          <div className="quant-result-head"><h2>{strategyLabel(result.strategy)} · 回测结果</h2><p>Freqtrade {result.version} · {marketLabel(result.config)} · {pairSummaryLabel(result.config)} · {result.config.timeframe}<br />{result.config.start} — {result.config.end} UTC · 每标的 {result.bars.toLocaleString()} 根 K 线</p></div>
          {result.summary.costs && <p className="quant-caption">手续费 {result.summary.costs.commissionBpsPerSide} + 滑点假设 {result.summary.costs.slippageBpsPerSide} bps / 边 · {result.summary.costs.feeSource?.label}</p>}
          {!sameSettings(result.config, { ...futuresConfig(config), features: effectiveFeatures }, effectiveFee) && <p className="quant-notice">当前设置与此结果不同，结果参数以报告为准。</p>}
          {(() => {
            const r = computeRiskMetrics(result.summary)
            return <>
              <div className="quant-metrics">
                <div><span>净收益率</span><strong className={result.summary.netReturn < 0 ? 'negative' : 'positive'}>{percent(result.summary.netReturn)}</strong></div>
                <div><span>胜率</span><strong>{r.winRate === null ? '—' : `${r.winRate.toFixed(1)}%`}</strong></div>
                <div><span>最大回撤</span><strong>{result.summary.maxDrawdown.toFixed(2)}%</strong></div>
                <div><span>平均回撤</span><strong>{r.avgDrawdown.toFixed(2)}%</strong></div>
                <div><span>期末资金</span><strong>{money(result.summary.finalEquity)}</strong><small>交易 {result.summary.tradeCount} 笔</small></div>
                <div><span>盈利因子 (PF)</span><strong>{r.profitFactor === null ? '—' : !Number.isFinite(r.profitFactor) ? '∞' : r.profitFactor.toFixed(2)}</strong><small>总盈利 ÷ 总亏损</small></div>
                <div><span>盈亏比</span><strong>{r.rr === null ? '—' : r.rr.toFixed(2)}</strong><small>+{money(r.avgWin)} / -{money(r.avgLoss)} U</small></div>
                <div><span>最大连续亏损</span><strong>{r.maxConsecLosses} 笔</strong><small>单笔最差 {money(r.worstTrade)} U</small></div>
              </div>
              <p className="quant-caption">单笔最大盈利 +{money(r.bestTrade)} U · 单笔最大亏损 {money(r.worstTrade)} U{r.retOverDd !== null ? ` · 收益/最大回撤比 ${r.retOverDd >= 0 ? '+' : ''}${r.retOverDd.toFixed(2)}` : ''}</p>
            </>
          })()}
          {(() => {
            const stability = computeCurveStability(result.summary.curve, result.config.capital)
            return <>
              <div className="quant-chart-bar">
                <p className="quant-caption">
                  {result.summary.curveLabel} · USDT · UTC
                  {logScale && stability.hasNonPositiveEquity ? ' · 对数模式已将 ≤0 点位下限钳位至 0.01 U' : ''}
                </p>
                <div className="quant-chart-controls">
                  {stability.recommendLogScale && !logScale && (
                    <button type="button" className="quant-log-hint-btn" onClick={() => setLogScale(true)}>
                      跨度 {stability.spanMultiple.toFixed(1)}x · 推荐对数坐标
                    </button>
                  )}
                  <div className="quant-segmented quant-scale-toggle" role="group" aria-label="净值纵轴坐标刻度">
                    <button type="button" aria-pressed={!logScale} onClick={() => setLogScale(false)}>线性</button>
                    <button type="button" aria-pressed={logScale} onClick={() => setLogScale(true)}>对数 (Log)</button>
                  </div>
                </div>
              </div>
              <Curve result={result} logScale={logScale} />
              <CurveStabilityPanel
                stability={stability}
                logScale={logScale}
                onEnableLogScale={() => setLogScale(true)}
              />
            </>
          })()}

          {result.summary.pairBreakdown && result.summary.pairBreakdown.length > 1 && (
            <div className="quant-pair-breakdown">
              <h3>各标的收益贡献明细（共 {result.summary.pairBreakdown.length} 个标的）</h3>
              <div className="quant-table-scroll">
                <table>
                  <thead>
                    <tr>
                      <th>合约标的</th>
                      <th>平仓笔数</th>
                      <th>胜率</th>
                      <th>净盈亏 (USDT)</th>
                      <th>占初始本金收益贡献</th>
                      <th>资金费净额 (USDT)</th>
                    </tr>
                  </thead>
                  <tbody>
                    {result.summary.pairBreakdown.map(item => (
                      <tr key={item.pair}>
                        <td><strong>{pairDisplay(item.pair)}</strong></td>
                        <td>{item.trades} 笔</td>
                        <td>{item.winRate === null ? '—' : `${item.winRate.toFixed(1)}%`}</td>
                        <td className={item.profitAbs < 0 ? 'negative' : item.profitAbs > 0 ? 'positive' : ''}>{item.profitAbs > 0 ? '+' : ''}{money(item.profitAbs)} U</td>
                        <td className={item.returnContributionPct < 0 ? 'negative' : item.returnContributionPct > 0 ? 'positive' : ''}>{percent(item.returnContributionPct)}</td>
                        <td>{money(item.fundingFees)} U</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            </div>
          )}

          <details className="quant-assumptions"><summary>回测口径与源码</summary><p>{result.summary.assumptions}</p>{result.dataPreparation?.features && <><p>指标数据：{result.dataPreparation.features.groups.join('、')} · {result.dataPreparation.features.columns.length} 列</p><p className="quant-hash">指标快照 SHA-256：{result.dataPreparation.features.sha256}</p></>}<p className="quant-hash">源码 SHA-256：{result.strategy.sha256}</p>{result.strategy.parametersSha256 && <p className="quant-hash">旁置参数 SHA-256：{result.strategy.parametersSha256}</p>}<p>{result.strategy.file}</p></details>
          <details className="quant-trades"><summary>原生交易记录 · {result.summary.trades.length}</summary>{!result.summary.trades.length ? <p className="quant-caption">所选区间没有交易。</p> : <><div className="quant-table-scroll"><table><thead><tr>{Object.keys(result.summary.trades[0]).filter(k => k !== 'orders').map(k => <th key={k}>{k}</th>)}</tr></thead><tbody>{result.summary.trades.slice(page * 15, (page + 1) * 15).map((row, i) => <tr key={i}>{Object.entries(row).filter(([k]) => k !== 'orders').map(([k, v]) => <td key={k}>{typeof v === 'number' ? money(v) : String(v ?? '—')}</td>)}</tr>)}</tbody></table></div><div className="quant-pagination"><button disabled={page === 0} onClick={() => setPage(p => p - 1)}>上一页</button><span>{page + 1} / {Math.ceil(result.summary.trades.length / 15)}</span><button disabled={(page + 1) * 15 >= result.summary.trades.length} onClick={() => setPage(p => p + 1)}>下一页</button></div></>}</details>
          <div className="quant-lab-actions"><button onClick={exportResult}><Download size={13} />导出完整 JSON</button><button onClick={() => setTab('demo')}>使用当前所选策略模拟盘</button></div>
        </>}
      </div></div>
      <details className="quant-assumptions"><summary>策略来源与自定义说明</summary><p><a href="https://github.com/freqtrade/freqtrade-strategies" target="_blank" rel="noreferrer">Freqtrade 策略库</a> · GPL-3.0 · <a href="https://www.freqtrade.io/en/stable/strategy-customization/" target="_blank" rel="noreferrer">自定义策略文档</a></p><p>导入单文件 IStrategy 策略；额外依赖和辅助文件需要安装到本地。运行会执行策略的 Python 代码，请使用可信来源。库中排除标记未来函数的反例，兼容性仍以实际加载为准。</p></details>
    </section>}
    {tab === 'indicators' && <section id="quant-panel-indicators" role="tabpanel" aria-labelledby="quant-tab-indicators">
      <IndicatorOverview overview={library?.indicatorOverview} busy={!!busy} ready={ready} onRefresh={() => void connect()} onImportFeed={file => void importFeed(file)} />
    </section>}
    <section id="quant-panel-demo" role="tabpanel" aria-labelledby="quant-tab-demo" hidden={tab !== 'demo'}>
      <DemoExecution
        active={tab === 'demo'}
        selected={selected}
        loadSource={() => {
          if (!selected) return Promise.reject(new Error('请先选择 Freqtrade 策略'))
          return request<{ name: string; source: string; parameters?: string }>('export', { strategy: selected.id })
        }}
        loadRunningStrategySource={async (strategyName: string) => {
          const latest = await request<Library>('status')
          if (mounted.current) setLibrary(latest)
          const match = latest.strategies.find(s => s.name === strategyName)
          if (!match) return null
          const bundle = await request<{ name: string; source: string; parameters?: string }>('export', { strategy: match.id })
          return {
            ...bundle,
            sha256: match.sha256,
            parametersSha256: match.parametersSha256 || '',
          }
        }}
        pair={config.pair}
        pairs={isPortfolio ? activePairs : undefined}
        maxOpenTrades={isPortfolio ? activeSlots : 1}
        timeframe={config.timeframe}
        defaultCapital={config.capital}
        defaultStakeMode={config.stakeMode || 'percent'}
        defaultStakePct={config.stakePct ?? 80}
        defaultStake={config.stake}
        defaultLeverage={config.leverage ?? 1}
        defaultStopLossPct={config.stopLossPct ?? null}
        defaultTakeProfitPct={config.takeProfitPct ?? null}
        ready={executionReady}
      />
    </section>
    {tab === 'records' && <section id="quant-panel-records" role="tabpanel" aria-labelledby="quant-tab-records" className="quant-open-notes">
      <h2>本地回测记录</h2><p className="quant-caption">最近 30 次测试。复验时可以载入原报告的设置。</p>
      {!library?.records.length && <div className="quant-empty"><h2>还没有本地回测记录</h2><p>完成一次回测后会自动出现在这里。</p></div>}
      {library?.records.map(row => {
        const exam = row.action === 'benchmark'
        const summary = row.benchmark?.summary
        const isPk = !!(row.batch?.pkMode || row.config.pkStrategies?.length)
        return <article key={row.id} className="quant-open-note"><div>
          <strong>{exam && '策略基准测试 · '}{row.strategyName}</strong>
          <p>{exam ? '七标的独立回测' : `${marketLabel(row.config)} · ${pairSummaryLabel(row.config)}`} · {row.config.timeframe} · {row.config.start} — {row.config.end}</p>
          {exam && <p>{summary?.score == null ? '暂无评分' : `${summary.provisional ? '暂定分' : '总分'} ${summary.score.toFixed(1)} / 100`}{summary && ` · 评分样本覆盖率 ${summary.coveragePct.toFixed(1)}%`}{row.status === 'cancelled' && ' · 已取消'}</p>}
          {row.batch && <p>{isPk ? '策略 PK' : '批量'} · 成功 {row.batch.counts.complete || 0} · 失败 {row.batch.counts.error || 0} · 不支持 {row.batch.counts.skipped || 0}{row.status === 'cancelled' ? ' · 已取消' : ''}</p>}
          <p>{new Date(row.createdAt * 1000).toLocaleString('zh-CN')}{exam && row.fingerprint && <> · 策略版本 <code title={row.fingerprint}>{row.fingerprint.slice(0, 10)}</code></>}</p>
        </div><div>
          <button disabled={!ready || !!busy} onClick={() => void viewRecord(row)}>查看结果</button>
          <button disabled={locked} onClick={() => loadRecordConfig(row)}>载入复验</button>
        </div></article>
      })}
      {legacy.length > 0 && <details className="quant-assumptions"><summary>旧版本机 Freqtrade 记录 · {legacy.length}</summary>{legacy.map((row, i) => <article key={i} className="quant-open-note"><div><strong>{row.strategy.name}</strong><p>{row.config.start} — {row.config.end} · 收益 {percent(row.summary.netReturn)} · 回撤 {row.summary.maxDrawdown.toFixed(2)}%</p></div></article>)}</details>}
    </section>}
  </div>
}
