package agenttools

func init() {
	Definitions = append(Definitions, Definition{
		Name: "get_etf_flow", Label: "美国 ETF 资金流",
		Description: "BTC/ETH 现货 ETF 每日净流入、ANTU 日估算、NVDL 月度申赎。" +
			"注明基金、来源、周期和截止日期。单股 ETF 流量不能代表股票资金流。" +
			"signedStreakInWindow 正值表示窗口末尾连续流入期数，负值表示连续流出。",
		Effect: "只读", Scope: "交易与策略优化，公开数据，无需交易账户",
		Example: `{"name":"get_etf_flow","arguments":{"symbol":"BTC","fund":"IBIT","limit":7}}`,
		Parameters: []Parameter{
			{Name: "symbol", Type: "string", Required: true,
				Description: "BTC、ETH、ANT/Anthropic/Claude（ANTU）、NVDA/英伟达（NVDL）。"},
			{Name: "fund", Type: "string", Description: "仅 BTC/ETH，填基金代码如 IBIT、FBTC、ETHA。省略查合计。"},
			{Name: "start", Type: "string", Description: "起始交易日 YYYY-MM-DD，月度数据用 YYYY-MM。含该期。"},
			{Name: "end", Type: "string", Description: "截止交易日 YYYY-MM-DD，月度数据用 YYYY-MM。含该期。"},
			{Name: "limit", Type: "integer", Description: "最近 1–120 个交易日或月份，默认 30。累计只覆盖返回行。"},
		},
	})
}
