// Package stockflow reads reported US stock trading flows, separate from ETF subscriptions.
package stockflow

import (
	"errors"
	"regexp"
	"strings"
	"time"
)

const (
	defaultLimit = 20
	maxLimit     = 60
	method       = "CoinGlass 按成交发起方估算，主动买入减主动卖出，单位美元。" +
		"大中小单按来源划分，不能识别具体机构。不同于 ETF 申赎或公司融资。" +
		"交易日为美东日期，盘中数据可能修订，抓取时间不代表交易日期。"
)

type Request struct {
	Symbol string `json:"symbol"`
	Limit  int    `json:"limit"`
}

type Observation struct {
	Date         string   `json:"date"`
	CloseUSD     float64  `json:"closeUSD,omitempty"`
	BuyUSD       float64  `json:"buyUSD"`
	SellUSD      float64  `json:"sellUSD"`
	NetUSD       float64  `json:"netUSD"`
	LargeNetUSD  *float64 `json:"largeNetUSD"`
	MediumNetUSD *float64 `json:"mediumNetUSD"`
	SmallNetUSD  *float64 `json:"smallNetUSD"`
	Intraday     bool     `json:"intraday"`
}

type Result struct {
	Status        string        `json:"status"`
	Symbol        string        `json:"symbol"`
	Name          string        `json:"name"`
	Source        string        `json:"source"`
	Method        string        `json:"method"`
	SourceThrough string        `json:"sourceThrough"`
	FetchedAt     time.Time     `json:"fetchedAt"`
	Cached        bool          `json:"cached"`
	Warning       string        `json:"warning,omitempty"`
	WindowNetUSD  *float64      `json:"windowNetUSD"`
	Rows          []Observation `json:"rows"`
}

var aliases = map[string]string{
	"特斯拉": "TSLA", "TESLA": "TSLA",
	"英伟达": "NVDA", "NVIDIA": "NVDA",
	"ANTHROPIC": "ANT", "CLAUDE": "ANT",
	"美光": "MU", "美光科技": "MU", "MICRON": "MU",
	"闪迪": "SNDK", "SANDISK": "SNDK",
	"海力士": "SKHY", "SK海力士": "SKHY", "SK 海力士": "SKHY",
	"SK HYNIX": "SKHY", "SKHYNIX": "SKHY", "HYNIX": "SKHY",
}

var ticker = regexp.MustCompile("^[A-Z]{1,5}$")

// Symbol resolves the same names for price and flow requests.
func Symbol(input string) (string, error) {
	key := strings.ToUpper(strings.TrimSpace(input))
	if symbol, ok := aliases[key]; ok {
		key = symbol
	}
	if !ticker.MatchString(key) {
		return "", errors.New("请填写 1–5 位英文字母的美股代码，如 NVDA")
	}
	return key, nil
}

func (q *Request) normalize() error {
	var err error
	q.Symbol, err = Symbol(q.Symbol)
	if err != nil {
		return err
	}
	if q.Limit == 0 {
		q.Limit = defaultLimit
	}
	if q.Limit < 1 || q.Limit > maxLimit {
		return errors.New("美股资金流 limit 应为 1–60")
	}
	return nil
}

func (r *Result) warn(msg string) {
	r.Status = "partial"
	r.Warning += msg
}

func (r Result) window(limit int) Result {
	if len(r.Rows) < limit {
		r.warn("可用交易日不足请求数量，合计仅覆盖返回的记录。")
	}
	selected := r.Rows[max(0, len(r.Rows)-limit):]
	r.Rows = make([]Observation, len(selected))
	var total float64
	var missing bool
	for i, row := range selected {
		// Keep client-owned results independent of concurrently cached data.
		row.LargeNetUSD = copyValue(row.LargeNetUSD)
		row.MediumNetUSD = copyValue(row.MediumNetUSD)
		row.SmallNetUSD = copyValue(row.SmallNetUSD)
		r.Rows[i] = row
		total += row.NetUSD
		if row.LargeNetUSD == nil || row.MediumNetUSD == nil || row.SmallNetUSD == nil {
			missing = true
		}
	}
	if missing {
		r.warn("部分分单数据缺失，空值不能按零处理。")
	}
	if r.Rows[len(r.Rows)-1].Intraday {
		r.warn("最新交易日可能尚未收盘，合计含该期暂报数。")
	}
	total = cents(total)
	r.WindowNetUSD = &total
	return r
}

func copyValue(n *float64) *float64 {
	if n == nil {
		return nil
	}
	v := *n
	return &v
}
