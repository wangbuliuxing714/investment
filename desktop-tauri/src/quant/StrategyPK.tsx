import { useEffect, useMemo, useRef, useState } from 'react'
import { Activity, Award, Check, ChevronRight, Crown, Flame, Layers, Play, Shield, Sparkles, Swords, Target, Scale, Square } from 'lucide-react'
import type { Series } from '@ferrochart/core'
import { DESK_LIGHT_THEME, mountFerroChart, toValueColumns } from '../components/ferroChart'
import type { BatchReport } from './BatchResults'
import { clampLogValue, computeCurveStability, type CurveStability } from './curveAnalytics'

export type PKStrategyInfo = {
  id: string
  name: string
  displayName?: string
  origin: string
  timeframe: string
  short?: boolean
}

export type PKCurvePoint = { time: number; equity: number }

export type PKChildSummary = {
  netReturn: number
  maxDrawdown: number
  finalEquity: number
  winRate: number | null
  tradeCount: number
  curve?: PKCurvePoint[]
  trades?: Record<string, unknown>[]
}

export type PKChildResult = {
  summary: PKChildSummary
  strategy: PKStrategyInfo
}

const APPLE_PALETTE = [
  '#007AFF', // Apple Blue
  '#34C759', // Apple Green
  '#FF9500', // Apple Orange
  '#AF52DE', // Apple Purple
  '#FF2D55', // Apple Pink
  '#5856D6', // Apple Indigo
] as const

const money = (v: number) => v.toLocaleString('zh-CN', { maximumFractionDigits: 2 })
const percent = (v: number) => `${v > 0 ? '+' : ''}${v.toFixed(2)}%`
const labelOf = (s: { name: string; displayName?: string }) => s.displayName || s.name

function useAnimatedNumber(target: number, duration = 720): number {
  const [display, setDisplay] = useState(target)
  const prevRef = useRef(target)
  useEffect(() => {
    const startVal = prevRef.current
    if (!Number.isFinite(target) || Math.abs(target - startVal) < 0.005) {
      setDisplay(target)
      prevRef.current = target
      return
    }
    let raf = 0
    const t0 = performance.now()
    const tick = (now: number) => {
      const p = Math.min(1, (now - t0) / duration)
      const eased = 1 - Math.pow(1 - p, 4)
      setDisplay(startVal + (target - startVal) * eased)
      if (p < 1) raf = requestAnimationFrame(tick)
      else prevRef.current = target
    }
    raf = requestAnimationFrame(tick)
    return () => cancelAnimationFrame(raf)
  }, [target, duration])
  return display
}

type ScoredContender = {
  jobId: string
  strategyId?: string
  name: string
  color: string
  status: string
  error?: string
  progressMsg?: string
  netReturn: number
  maxDrawdown: number
  avgDrawdown: number
  finalEquity: number
  winRate: number | null
  tradeCount: number
  profitFactor: number | null
  calmar: number
  totalScore: number
  dims: {
    ret: number
    risk: number
    calmar: number
    wr: number
    pf: number
  }
  badges: { icon: 'crown' | 'flame' | 'shield' | 'scale' | 'target'; text: string }[]
  curve: PKCurvePoint[]
  stability: CurveStability
}

function evaluateContenders(
  report: BatchReport | undefined,
  childResults: Record<string, PKChildResult>,
  initialCapital?: number,
): { ranked: ScoredContender[]; verdict: string | null } {
  if (!report?.items?.length) return { ranked: [], verdict: null }

  const raw = report.items.map((item, idx) => {
    const full = childResults[item.id]?.summary
    const sm = full || item.summary
    const name = (item as { displayName?: string }).displayName || item.strategyName
    const color = APPLE_PALETTE[idx % APPLE_PALETTE.length]
    const curve = full?.curve || []

    let peak = 0
    let ddSum = 0
    for (const pt of curve) {
      const eq = Number(pt.equity) || 0
      if (eq > peak) peak = eq
      if (peak > 0) ddSum += ((peak - eq) / peak) * 100
    }
    const avgDrawdown = curve.length ? ddSum / curve.length : (sm?.maxDrawdown ?? 0) * 0.42

    let grossWin = 0
    let grossLoss = 0
    for (const t of full?.trades || []) {
      const p = Number(t.profit_abs ?? 0)
      if (p > 0) grossWin += p
      else grossLoss += Math.abs(p)
    }
    const profitFactor = full?.trades?.length
      ? (grossLoss > 0 ? grossWin / grossLoss : grossWin > 0 ? 5.0 : 0)
      : null

    const netReturn = sm?.netReturn ?? 0
    const maxDrawdown = sm?.maxDrawdown ?? 0
    const calmar = netReturn / Math.max(maxDrawdown, 2.0)

    return {
      jobId: item.id,
      strategyId: (item as { strategyId?: string }).strategyId,
      name,
      color,
      status: item.status,
      error: item.error,
      progressMsg: item.progress?.message,
      netReturn,
      maxDrawdown,
      avgDrawdown,
      finalEquity: sm?.finalEquity ?? 0,
      winRate: sm?.winRate ?? null,
      tradeCount: sm?.tradeCount ?? 0,
      profitFactor,
      calmar,
      curve,
      stability: computeCurveStability(curve, initialCapital),
    }
  })

  const completed = raw.filter(r => r.status === 'complete')
  const maxPosRet = Math.max(20, ...completed.map(r => Math.max(0, r.netReturn)))
  const maxCalmar = Math.max(2, ...completed.map(r => Math.max(0, r.calmar)))

  const scored: ScoredContender[] = raw.map(r => {
    if (r.status !== 'complete') {
      return {
        ...r,
        totalScore: -1,
        dims: { ret: 0, risk: 0, calmar: 0, wr: 0, pf: 0 },
        badges: [],
      }
    }
    const retDim = r.netReturn <= 0
      ? Math.max(0, 32 + r.netReturn * 0.5)
      : Math.min(100, 48 + 52 * (Math.log1p(r.netReturn) / Math.log1p(maxPosRet)))
    const riskDim = Math.min(100, Math.max(5, 100 - r.maxDrawdown * 0.95 - r.avgDrawdown * 0.45))
    const calmarDim = r.netReturn <= 0
      ? Math.max(0, 18 + r.calmar * 8)
      : Math.min(100, 35 + 65 * (Math.log1p(Math.max(0, r.calmar)) / Math.log1p(maxCalmar)))
    const wrDim = Math.min(100, Math.max(0, r.winRate ?? 0))
    const pfDim = r.profitFactor === null
      ? (r.netReturn > 0 ? 68 : 28)
      : Math.min(100, Math.max(0, (r.profitFactor / 2.4) * 100))

    let total = 0.35 * retDim + 0.25 * riskDim + 0.20 * calmarDim + 0.10 * wrDim + 0.10 * pfDim
    if (r.netReturn <= 0) total = Math.min(44.9, total * 0.65)
    if (r.tradeCount === 0) total = 15.0

    return {
      ...r,
      totalScore: Number(total.toFixed(1)),
      dims: {
        ret: Math.round(retDim),
        risk: Math.round(riskDim),
        calmar: Math.round(calmarDim),
        wr: Math.round(wrDim),
        pf: Math.round(pfDim),
      },
      badges: [],
    }
  })

  const ranked = [...scored].sort((a, b) => {
    if (a.status === 'complete' && b.status !== 'complete') return -1
    if (a.status !== 'complete' && b.status === 'complete') return 1
    return b.totalScore - a.totalScore || b.netReturn - a.netReturn
  })

  const winners = ranked.filter(r => r.status === 'complete' && r.netReturn > 0)
  if (winners.length > 0) {
    winners[0].badges.push({ icon: 'crown', text: '综合总冠军' })
    const topRet = [...winners].sort((a, b) => b.netReturn - a.netReturn)[0]
    topRet.badges.push({ icon: 'flame', text: '收益之王' })
    const topShield = [...winners].sort((a, b) => a.maxDrawdown - b.maxDrawdown)[0]
    topShield.badges.push({ icon: 'shield', text: '风控铁盾' })
    const topCalmar = [...winners].sort((a, b) => b.calmar - a.calmar)[0]
    if (topCalmar.jobId !== topRet.jobId || winners.length === 1) {
      topCalmar.badges.push({ icon: 'scale', text: '最佳收益回撤比' })
    }
    const activeTraders = winners.filter(w => w.tradeCount >= 5 && w.winRate !== null)
    if (activeTraders.length > 0) {
      const topWr = [...activeTraders].sort((a, b) => (b.winRate ?? 0) - (a.winRate ?? 0))[0]
      topWr.badges.push({ icon: 'target', text: '高胜率狙击' })
    }
  }

  let verdict: string | null = null
  const doneAll = ranked.length >= 2 && ranked.every(r => !['queued', 'running'].includes(r.status))
  if (doneAll && completed.length >= 2) {
    const first = ranked[0]
    const second = ranked[1]
    if (first.netReturn <= 0) {
      verdict = `本轮所选区间内各策略均未取得正收益，「${first.name}」回撤控制相对更优（${percent(first.netReturn)}，最大回撤 ${first.maxDrawdown.toFixed(2)}%）。建议调整周期或切换多标的组合复测。`
    } else {
      const retDiff = first.netReturn - second.netReturn
      const ddDiff = second.maxDrawdown - first.maxDrawdown
      const reasons: string[] = []
      if (retDiff >= 0) reasons.push(`净收益领先 ${retDiff.toFixed(2)} 个百分点（${percent(first.netReturn)} vs ${percent(second.netReturn)}）`)
      else reasons.push(`虽绝对收益略低于「${second.name}」，但风控优势显著`)
      if (ddDiff > 1) reasons.push(`最大回撤低 ${ddDiff.toFixed(2)}%（${first.maxDrawdown.toFixed(2)}% vs ${second.maxDrawdown.toFixed(2)}%）`)
      reasons.push(`收益/回撤比达 ${first.calmar.toFixed(2)} 倍`)
      verdict = `裁判裁定：「${first.name}」以 ${first.totalScore.toFixed(1)} 综合战力夺冠——在完全相同的本金、杠杆与手续费下，${reasons.join('，')}。`
    }
  }

  return { ranked, verdict }
}

function MultiCurveChart({ contenders }: { contenders: ScoredContender[] }) {
  const hostRef = useRef<HTMLDivElement>(null)
  const [hidden, setHidden] = useState<Record<string, boolean>>({})
  const [logScale, setLogScale] = useState(false)
  const [hoveredValues, setHoveredValues] = useState<Record<string, number> | null>(null)
  const withCurves = contenders.filter(c => c.curve.length > 0)
  const recommendLog = withCurves.some(c => !hidden[c.jobId] && c.stability.recommendLogScale)

  useEffect(() => {
    if (!hostRef.current || !withCurves.length) return
    let disposed = false
    const mounted = mountFerroChart(hostRef.current, {
      theme: {
        ...DESK_LIGHT_THEME,
        text: '#86868b',
        grid: '#ececf1',
      },
      grid: { vertical: false, horizontal: true },
    })

    void mounted.ready.then(fc => {
      if (!fc || disposed) return
      fc.applyPriceScaleOptions({ mode: logScale ? 'logarithmic' : 'normal' })

      const seriesEntries: Array<{ jobId: string; series: Series }> = []
      for (const c of withCurves) {
        if (hidden[c.jobId]) continue
        const series = fc.addSeries('line', {
          color: c.color,
          lineWidth: 2,
          priceLineVisible: false,
          lastValueVisible: false,
        })
        series.setData(toValueColumns(c.curve, logScale ? clampLogValue : undefined))
        seriesEntries.push({ jobId: c.jobId, series })
      }
      fc.fitContent()

      fc.on('crosshairMove', ({ point }) => {
        if (disposed) return
        if (!point) {
          setHoveredValues(null)
          return
        }
        const next: Record<string, number> = {}
        let hasAny = false
        for (const { jobId, series } of seriesEntries) {
          const item = series.dataAt(point.logicalIndex) as { value?: number } | null
          if (typeof item?.value === 'number' && Number.isFinite(item.value)) {
            next[jobId] = item.value
            hasAny = true
          }
        }
        setHoveredValues(hasAny ? next : null)
      })
    })

    return () => {
      disposed = true
      mounted.destroy()
      setHoveredValues(null)
    }
  }, [logScale, withCurves.map(c => `${c.jobId}:${c.curve.length}:${hidden[c.jobId] ? 0 : 1}`).join('|')])

  if (!withCurves.length) return null

  return (
    <div className="pk-chart-card">
      <div className="pk-chart-head">
        <div>
          <div className="pk-chart-title-row">
            <h4>同屏资金净值竞速曲线</h4>
            <div className="quant-segmented quant-scale-toggle" role="group" aria-label="PK 净值纵轴坐标刻度">
              <button type="button" aria-pressed={!logScale} onClick={() => setLogScale(false)}>线性</button>
              <button type="button" aria-pressed={logScale} onClick={() => setLogScale(true)}>对数 (Log)</button>
            </div>
            {recommendLog && !logScale && (
              <button type="button" className="quant-log-hint-btn" onClick={() => setLogScale(true)}>
                <Sparkles size={10} />推荐对数对比
              </button>
            )}
          </div>
          <span>
            {logScale
              ? '对数坐标模式 · 等距纵轴代表相同复利倍率，点击下方图例可单独显隐曲线'
              : '同一初始本金与真实手续费口径 · 点击图例可单独显隐曲线'}
          </span>
        </div>
        <div className="pk-chart-legend" role="list" aria-label="策略曲线颜色图例">
          {withCurves.map(c => {
            const off = !!hidden[c.jobId]
            const liveVal = !off && hoveredValues ? hoveredValues[c.jobId] : undefined
            const displayEquity = liveVal ?? c.finalEquity
            return (
              <button
                key={c.jobId}
                type="button"
                role="listitem"
                aria-pressed={!off}
                title={off ? `点击显示「${c.name}」曲线` : `点击隐藏「${c.name}」曲线`}
                className={`pk-legend-chip ${off ? 'is-muted' : ''} ${liveVal !== undefined ? 'is-tracking' : ''}`}
                style={{ '--legend-color': c.color } as React.CSSProperties}
                onClick={() => setHidden(h => ({ ...h, [c.jobId]: !h[c.jobId] }))}
              >
                <i style={{ background: c.color }} aria-hidden="true" />
                <span>{c.name}</span>
                <strong>{percent(c.netReturn)}</strong>
                <em className="pk-legend-val">{money(displayEquity)}</em>
              </button>
            )
          })}
        </div>
      </div>
      <div className="pk-chart-canvas" ref={hostRef} role="img" aria-label="多策略资金净值对比曲线" />
    </div>
  )
}

function ChampionHero({ champion, verdict }: { champion: ScoredContender; verdict: string | null }) {
  const animScore = useAnimatedNumber(champion.totalScore)
  const animReturn = useAnimatedNumber(champion.netReturn)
  const animEquity = useAnimatedNumber(champion.finalEquity)

  return (
    <div className="pk-hero-card">
      <div className="pk-hero-glow" aria-hidden="true" />
      <div className="pk-hero-top">
        <div className="pk-winner-pill">
          <Crown size={14} />
          <span>PK 胜出总冠军</span>
        </div>
        <div className="pk-score-ring">
          <small>综合战力</small>
          <strong>{animScore.toFixed(1)}</strong>
          <span>/ 100</span>
        </div>
      </div>

      <div className="pk-hero-main">
        <div className="pk-hero-title">
          <h3>{champion.name}</h3>
          <div className="pk-badges">
            {champion.badges.map((b, i) => (
              <span key={i} className={`pk-badge is-${b.icon}`}>
                {b.icon === 'crown' && <Crown size={11} />}
                {b.icon === 'flame' && <Flame size={11} />}
                {b.icon === 'shield' && <Shield size={11} />}
                {b.icon === 'scale' && <Scale size={11} />}
                {b.icon === 'target' && <Target size={11} />}
                {b.text}
              </span>
            ))}
          </div>
        </div>

        <div className="pk-hero-kpis">
          <div>
            <span>净收益率</span>
            <strong className={champion.netReturn >= 0 ? 'positive' : 'negative'}>
              {animReturn > 0 ? '+' : ''}{animReturn.toFixed(2)}%
            </strong>
          </div>
          <div>
            <span>期末资金</span>
            <strong>{money(animEquity)} U</strong>
          </div>
          <div>
            <span>最大回撤</span>
            <strong>{champion.maxDrawdown.toFixed(2)}%</strong>
          </div>
          <div>
            <span>胜率 · 笔数</span>
            <strong>{champion.winRate === null ? '—' : `${champion.winRate.toFixed(1)}%`}</strong>
            <small>{champion.tradeCount} 笔交易</small>
          </div>
        </div>
      </div>

      {verdict && (
        <div className="pk-verdict">
          <Sparkles size={14} />
          <p>{verdict}</p>
        </div>
      )}
    </div>
  )
}

export function StrategyPKSelector({
  strategies,
  selectedIds,
  onToggle,
  onSelectPreset,
  disabled,
}: {
  strategies: PKStrategyInfo[]
  selectedIds: string[]
  onToggle: (id: string) => void
  onSelectPreset: (ids: string[]) => void
  disabled: boolean
}) {
  const [filter, setFilter] = useState<'mine' | 'all'>('mine')
  const [query, setQuery] = useState('')

  const mineStrategies = useMemo(
    () => strategies.filter(s => s.origin !== 'community'),
    [strategies],
  )
  const visible = useMemo(() => {
    const base = filter === 'mine' && mineStrategies.length > 0 ? mineStrategies : strategies
    const q = query.trim().toLowerCase()
    const filtered = q
      ? base.filter(s => labelOf(s).toLowerCase().includes(q) || s.name.toLowerCase().includes(q))
      : base
    return [...filtered].sort((a, b) => {
      const aSel = selectedIds.includes(a.id) ? 0 : 1
      const bSel = selectedIds.includes(b.id) ? 0 : 1
      if (aSel !== bSel) return aSel - bSel
      const rank = (s: PKStrategyInfo) => (s.origin !== 'community' ? 0 : 1)
      return rank(a) - rank(b) || labelOf(a).localeCompare(labelOf(b), 'zh-CN')
    })
  }, [strategies, mineStrategies, filter, query, selectedIds])

  return (
    <div className="pk-selector-wrap">
      <div className="pk-selector-header">
        <div className="pk-selector-title">
          <span className="pk-icon-pill"><Swords size={14} /></span>
          <div>
            <strong>策略 PK 参赛席位（已选 {selectedIds.length} 个）</strong>
            <span>多进程同时拉起真实回测引擎，统一本金、杠杆与手续费决出综合胜负</span>
          </div>
        </div>
        <div className="pk-selector-tools">
          <div className="quant-segmented" role="group" aria-label="筛选参赛策略范围">
            <button type="button" aria-pressed={filter === 'mine'} onClick={() => setFilter('mine')}>
              我的数学模型 ({mineStrategies.length})
            </button>
            <button type="button" aria-pressed={filter === 'all'} onClick={() => setFilter('all')}>
              全部策略库 ({strategies.length})
            </button>
          </div>
          {mineStrategies.length >= 2 && (
            <button
              type="button"
              className="pk-quick-fill"
              disabled={disabled}
              onClick={() => onSelectPreset(mineStrategies.map(s => s.id))}
            >
              <Sparkles size={12} />一键全选我的数学模型
            </button>
          )}
          <input
            className="pk-search-input"
            value={query}
            onChange={e => setQuery(e.target.value)}
            placeholder="搜索参赛策略…"
          />
        </div>
      </div>

      <div className="pk-contender-grid">
        {visible.map(s => {
          const idx = selectedIds.indexOf(s.id)
          const active = idx !== -1
          const color = active ? APPLE_PALETTE[idx % APPLE_PALETTE.length] : undefined
          return (
            <button
              key={s.id}
              type="button"
              disabled={disabled}
              aria-pressed={active}
              className={`pk-contender-chip ${active ? 'is-selected' : ''}`}
              style={active ? ({ '--pk-accent': color } as React.CSSProperties) : undefined}
              onClick={() => onToggle(s.id)}
            >
              <span className="pk-check-circle" style={active ? { background: color, borderColor: color } : undefined}>
                {active ? <Check size={11} strokeWidth={3} /> : null}
              </span>
              <div className="pk-chip-text">
                <strong>{labelOf(s)}</strong>
                <small>
                  {s.origin !== 'community' ? '自研模型' : '社区策略'}
                  {s.short ? ' · 多空双向' : ' · 仅做多'}
                  {s.timeframe ? ` · 默认 ${s.timeframe}` : ''}
                </small>
              </div>
              {active && <span className="pk-seat-tag" style={{ color }}>#{idx + 1} 号位</span>}
            </button>
          )
        })}
      </div>
    </div>
  )
}

export function StrategyPKArena({
  report,
  running,
  cancelling,
  disabled,
  configLine,
  initialCapital,
  childResults,
  onStart,
  onCancel,
  onInspect,
  selectedCount,
}: {
  report?: BatchReport
  running: boolean
  cancelling: boolean
  disabled: boolean
  configLine: string
  initialCapital?: number
  childResults: Record<string, PKChildResult>
  onStart: () => void
  onCancel?: () => void
  onInspect: (jobId: string) => void
  selectedCount: number
}) {
  const { ranked, verdict } = useMemo(
    () => evaluateContenders(report, childResults, initialCapital),
    [report, childResults, initialCapital],
  )

  if (!report) {
    return (
      <div className="pk-empty-arena">
        <div className="pk-empty-orb" aria-hidden="true">
          <Swords size={28} />
        </div>
        <h2>Apple 级多策略同场竞技台</h2>
        <p>
          在上方选择至少 2 个策略，使用左侧完全一致的标的/组合、时间区间、本金与杠杆参加同场 PK。裁判系统将从
          <strong> 净收益、最大回撤、收益回撤比、胜率、盈亏质量 </strong>
          五大维度综合评分并绘制同屏净值竞速曲线。
        </p>
        <button
          type="button"
          className="pk-launch-btn"
          disabled={disabled || selectedCount < 2}
          onClick={onStart}
        >
          <Play size={14} />
          {selectedCount < 2 ? '请至少选择 2 个参赛策略' : `立即开启 ${selectedCount} 策略同场 PK`}
        </button>
      </div>
    )
  }

  const champion = !running && ranked[0]?.status === 'complete' && ranked[0].netReturn > 0 ? ranked[0] : null
  const pctDone = report.total > 0 ? Math.round((report.finished / report.total) * 100) : 0
  const successful = report.counts.complete ?? 0
  const allSuccessful = successful === report.total && successful > 0
  const finishedLabel = successful === 0
    ? `PK 未产出结果 · 0 / ${report.total} 成功`
    : `PK 已结束 · ${successful} / ${report.total} 成功`

  return (
    <section className="pk-arena" aria-label="策略 PK 竞技结果">
      <div className="pk-status-bar">
        <div className="pk-status-left">
          <span className={`pk-live-dot ${running ? 'is-running' : allSuccessful ? 'is-done' : 'is-incomplete'}`} />
          <div>
            <strong>
              {running
                ? `正在并发竞速回测（已完成 ${report.finished} / ${report.total}）`
                : finishedLabel}
            </strong>
            <span>{configLine}</span>
          </div>
        </div>
        <div className="pk-status-right">
          {running && onCancel ? (
            <button type="button" className="pk-stop-btn" disabled={cancelling} onClick={onCancel}>
              <Square size={11} />
              {cancelling ? '正在停止…' : '中止对决'}
            </button>
          ) : allSuccessful ? (
            <span className="pk-done-pill"><Award size={13} />五维量化评分已揭晓</span>
          ) : null}
        </div>
      </div>

      {running && (
        <div className="pk-race-track" role="progressbar" aria-valuenow={report.finished} aria-valuemin={0} aria-valuemax={report.total}>
          <div className="pk-race-fill" style={{ width: `${Math.max(8, pctDone)}%` }} />
        </div>
      )}

      {champion && <ChampionHero champion={champion} verdict={verdict} />}
      {!champion && !running && verdict && (
        <div className="pk-verdict is-standalone">
          <Sparkles size={14} />
          <p>{verdict}</p>
        </div>
      )}

      <MultiCurveChart contenders={ranked} />

      <div className="pk-cards-list">
        {ranked.map((c, idx) => {
          const isChamp = champion?.jobId === c.jobId
          const isRunningItem = c.status === 'running' || c.status === 'queued'
          return (
            <article
              key={c.jobId}
              className={`pk-fighter-card ${isChamp ? 'is-champion' : ''} ${isRunningItem ? 'is-racing' : ''}`}
              style={{ '--pk-idx': idx, '--pk-accent': c.color } as React.CSSProperties}
            >
              <div className="pk-fighter-head">
                <div className="pk-rank-badge" style={{ background: isChamp ? 'linear-gradient(135deg, #007AFF, #5856D6)' : undefined }}>
                  {c.status === 'complete' ? `#${idx + 1}` : '…'}
                </div>
                <div className="pk-fighter-info">
                  <div className="pk-fighter-name-row">
                    <i className="pk-color-dot" style={{ background: c.color }} />
                    <h4>{c.name}</h4>
                    {c.badges.map((b, bi) => (
                      <span key={bi} className={`pk-mini-badge is-${b.icon}`}>{b.text}</span>
                    ))}
                  </div>
                  {isRunningItem && (
                    <p className="pk-fighter-progress">
                      {c.status === 'queued' ? '已就位，等待并发通道…' : c.progressMsg || '正在高速执行 K 线与资金结算…'}
                    </p>
                  )}
                  {c.error && <p className="pk-fighter-error">{c.error}</p>}
                </div>

                {c.status === 'complete' && (
                  <div className="pk-fighter-score">
                    <span>战力总分</span>
                    <strong>{c.totalScore.toFixed(1)}</strong>
                  </div>
                )}
              </div>

              {isRunningItem && (
                <div className="pk-shimmer-bar"><div /></div>
              )}

              {c.status === 'complete' && (
                <>
                  <div className="pk-fighter-stats">
                    <div>
                      <span>净收益率</span>
                      <strong className={c.netReturn >= 0 ? 'positive' : 'negative'}>{percent(c.netReturn)}</strong>
                    </div>
                    <div>
                      <span>期末资金</span>
                      <strong>{money(c.finalEquity)} U</strong>
                    </div>
                    <div>
                      <span>最大回撤</span>
                      <strong>{c.maxDrawdown.toFixed(2)}%</strong>
                    </div>
                    <div>
                      <span>收益/回撤比</span>
                      <strong>{c.calmar >= 0 ? '+' : ''}{c.calmar.toFixed(2)}x</strong>
                    </div>
                    <div>
                      <span>胜率 · 交易数</span>
                      <strong>{c.winRate === null ? '—' : `${c.winRate.toFixed(1)}%`} · {c.tradeCount} 笔</strong>
                    </div>
                  </div>

                  {c.stability.pointCount >= 3 && (
                    <div className="pk-period-strip" aria-label="平稳度与分阶段收益">
                      <span className={`pk-r2-pill is-${c.stability.gradeTone}`}>
                        <Activity size={11} />
                        平稳度 R² {c.stability.logR2.toFixed(3)} · {c.stability.gradeLabel}
                      </span>
                      {(c.stability.years.length >= 2 ? c.stability.years : c.stability.halfYears).map(p => (
                        <span
                          key={p.key}
                          className={`pk-year-chip ${p.returnPct > 0 ? 'is-pos' : p.returnPct < 0 ? 'is-neg' : ''}`}
                          title={`${p.label}（${p.rangeLabel}）最大回撤 ${p.maxDrawdownPct.toFixed(1)}%`}
                        >
                          <span>{p.label}</span>
                          <b>{percent(p.returnPct)}</b>
                        </span>
                      ))}
                    </div>
                  )}

                  <div className="pk-dims-grid" aria-label="五维能力条">
                    {([
                      ['收益爆发', c.dims.ret],
                      ['风控抗跌', c.dims.risk],
                      ['卡玛性价比', c.dims.calmar],
                      ['信号胜率', c.dims.wr],
                      ['盈亏品质', c.dims.pf],
                    ] as const).map(([dimLabel, val]) => (
                      <div key={dimLabel} className="pk-dim-item">
                        <div className="pk-dim-label">
                          <span>{dimLabel}</span>
                          <b>{val}</b>
                        </div>
                        <div className="pk-dim-track">
                          <div className="pk-dim-fill" style={{ width: `${val}%`, background: c.color }} />
                        </div>
                      </div>
                    ))}
                  </div>

                  <div className="pk-fighter-foot">
                    <span className="pk-avg-dd"><Layers size={11} />平均回撤 {c.avgDrawdown.toFixed(2)}%{c.profitFactor !== null ? ` · 盈利因子 PF ${c.profitFactor.toFixed(2)}` : ''}</span>
                    <button
                      type="button"
                      className="pk-detail-btn"
                      disabled={disabled}
                      onClick={() => onInspect(c.jobId)}
                    >
                      查看完整单策略报告与逐笔交割单 <ChevronRight size={13} />
                    </button>
                  </div>
                </>
              )}
            </article>
          )
        })}
      </div>
    </section>
  )
}
