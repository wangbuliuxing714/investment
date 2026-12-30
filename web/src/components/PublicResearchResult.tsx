import { usd } from '../format'

type Data = Record<string, unknown>
type Props = { name: 'websearch' | 'get_stock_flow'; data: Data; time: string }

function rows(value: unknown): Data[] {
  if (!Array.isArray(value)) return []
  return value.filter(item => item && typeof item === 'object' && !Array.isArray(item))
}

function sourceURL(raw: unknown): URL | undefined {
  if (typeof raw !== 'string' || !/^https?:\/\//i.test(raw)) return
  try {
    const url = new URL(raw)
    if (!url.username && !url.password) return url
  } catch {
    return undefined
  }
}

export function PublicResearchResult({ name, data, time }: Props) {
  const search = name === 'websearch'
  const warning = data.warning || (data.status === 'partial' && '仅返回部分数据')
  return <section className="public-research">
    {warning ? <p className="tool-warning">{String(warning)}</p> : null}
    {search ? <SearchResults data={data} /> : <StockFlow data={data} />}
    <p className="tool-caption">
      {search && data.source ? String(data.source) + ' · ' : ''}
      {data.cached === true ? '缓存于' : '获取于'} {time} UTC
    </p>
  </section>
}

function SearchResults({ data }: { data: Data }) {
  if (!Array.isArray(data.results)) return <p className="tool-warning">无法解析搜索结果，请查看原始数据。</p>
  const items = rows(data.results)
  if (!items.length) return <p className="detail-text">没有匹配的网页，试试其他关键词。</p>
  return <ol className="public-sources">{items.map((item, i) => {
    const url = sourceURL(item.url)
    const title = String(item.title || url?.hostname || '未命名网页')
    const published = typeof item.publishedAt === 'string' ? item.publishedAt.slice(0, 10) : ''
    return <li key={i}>
      {url
        ? <a href={url.href} target="_blank" rel="noopener noreferrer">{title}</a>
        : <strong>{title}</strong>}
      <p className="tool-caption">{url?.hostname || '链接不可用'} · {published || '发布日期未知'}</p>
      {typeof item.snippet === 'string' && <p>{item.snippet}</p>}
    </li>
  })}</ol>
}

function amount(value: unknown) {
  return typeof value === 'number' ? usd(value) : '—'
}

function StockFlow({ data }: { data: Data }) {
  const samples = rows(data.rows)
  const latest = samples.at(-1)
  if (!latest) return <p className="detail-text">该股票暂无资金流记录。</p>
  const source = sourceURL(data.source)
  return <>
    <div className="tool-file-heading">
      <strong>{String(latest.date)} · 美元</strong>
      <span>{latest.intraday === true ? '盘中暂估' : ''}</span>
    </div>
    <div className="tool-metrics">
      <div><span>当日净流入</span><strong>{amount(latest.netUSD)}</strong></div>
      <div><span>{samples.length} 日累计净流入</span><strong>{amount(data.windowNetUSD)}</strong></div>
    </div>
    <dl className="tool-fields">
      <div><dt>主动买入额</dt><dd>{amount(latest.buyUSD)}</dd></div>
      <div><dt>主动卖出额</dt><dd>{amount(latest.sellUSD)}</dd></div>
      <div><dt>大单净流入</dt><dd>{amount(latest.largeNetUSD)}</dd></div>
      <div><dt>中单净流入</dt><dd>{amount(latest.mediumNetUSD)}</dd></div>
      <div><dt>小单净流入</dt><dd>{amount(latest.smallNetUSD)}</dd></div>
    </dl>
    {typeof data.method === 'string' && <p className="tool-caption">{data.method}</p>}
    {source && <a href={source.href} target="_blank" rel="noopener noreferrer">{source.hostname}</a>}
  </>
}
