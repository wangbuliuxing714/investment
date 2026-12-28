package agenttools

func init() {
	Definitions = append(Definitions, Definition{
		Name: "get_etf_flow", Label: "美国 ETF 资金流",
		Description: "BTC/ETH 日净流入，ANTU、SKHU 日估算，TSLL、NVDU 近一月日数据，NVDL、MULL、SNDU 月度申赎。" +
			"查英伟达最新日数据用 NVDU。sourceThrough 是来源截止期，fetchedAt 是抓取时间，filed 是月报披露日。" +
			"注明基金、来源、周期和截止日期。单股 ETF 流量不能代表股票资金流。" +
			"signedStreakInWindow 正值表示窗口末尾连续流入期数，负值表示连续流出。",
		Effect: "只读", Scope: "交易与策略优化，公开数据，无需交易账户",
		Example: `{"name":"get_etf_flow","arguments":{"symbol":"BTC","fund":"IBIT","limit":7}}`,
		Parameters: []Parameter{
			{Name: "symbol", Type: "string", Required: true,
				Description: "BTC、ETH、ANT/Claude、英伟达 NVDA、海力士 SKHY、美光 MU、闪迪 SNDK、特斯拉 TSLA。也可填基金代码。"},
			{Name: "fund", Type: "string", Description: "BTC/ETH 省略查合计，可指定 IBIT 等。NVDA 默认 NVDL 月报，指定 NVDU 查日数据。"},
			{Name: "start", Type: "string", Description: "起始交易日 YYYY-MM-DD，月度数据用 YYYY-MM。含该期。"},
			{Name: "end", Type: "string", Description: "截止交易日 YYYY-MM-DD，月度数据用 YYYY-MM。含该期。"},
			{Name: "limit", Type: "integer", Description: "最近 1–120 个交易日或月份，默认 30。累计只覆盖返回行。"},
		},
	})
}
