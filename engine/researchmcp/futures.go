package main

import (
	"context"
	"errors"
	"regexp"
	"strings"

	"desk/internal/binance"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

var futureCode = regexp.MustCompile("^[A-Z0-9]{1,20}USDT$")

type derivativeRequest struct {
	Symbol      string  `json:"symbol" jsonschema:"完整合约名，如 APPUSDT"`
	Limit       int     `json:"limit,omitempty"`
	Interval    string  `json:"interval,omitempty" jsonschema:"K 线周期，如 15m"`
	Period      string  `json:"period,omitempty" jsonschema:"持仓量或主动成交周期，如 5m"`
	Start       int64   `json:"start,omitempty" jsonschema:"Unix 秒或毫秒"`
	End         int64   `json:"end,omitempty" jsonschema:"Unix 秒或毫秒"`
	NotionalUSD float64 `json:"notionalUSD,omitempty" jsonschema:"可选盘口滑点估算金额"`
}

func registerFutures(s *mcp.Server, client *binance.Client) {
	// Never dispatch a tool name supplied in user arguments.
	for name, description := range map[string]string{
		"get_funding":       "标记价、指数价、资金费率及历史费率。",
		"get_open_interest": "未平仓量与历史。period 默认 5m。",
		"get_order_book":    "盘口深度、点差和双向滑点估算，limit 取 5、10、20、50 或 100。",
		"get_order_flow":    "合约主动成交量与买卖差，区别于正股资金流。",
		"get_indicators":    "合约 K 线技术指标。interval 默认 15m，limit 默认 200。",
	} {
		expose(s, name, "币安 U 本位公开数据。"+description,
			func(ctx context.Context, q derivativeRequest) (binance.AnalyticsResult, error) {
				return marketStats(ctx, client, name, q)
			})
	}
}

func marketStats(ctx context.Context, c *binance.Client, name string,
	q derivativeRequest,
) (binance.AnalyticsResult, error) {
	r := binance.AnalyticsRequest{
		Symbol: strings.ToUpper(strings.TrimSpace(q.Symbol)), Interval: q.Interval, Limit: q.Limit,
		Period: q.Period, Start: q.Start, End: q.End, NotionalUSD: q.NotionalUSD, Environment: "live_reference",
	}
	if !futureCode.MatchString(r.Symbol) || r.Limit < 0 || r.Limit > 300 || r.Start < 0 || r.End < 0 || r.NotionalUSD < 0 {
		return binance.AnalyticsResult{}, errors.New("请使用 APPUSDT 等完整合约名和不超过300条的查询范围")
	}
	result := c.Analytics(ctx, name, r)
	result.Source.TradingEnvironment = "none"
	return result, nil
}
