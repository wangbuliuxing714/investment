package etfflow

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
)

type Request struct {
	Symbol string `json:"symbol"`
	Fund   string `json:"fund"`
	Start  string `json:"start"`
	End    string `json:"end"`
	Limit  int    `json:"limit"`
}

type Observation struct {
	Date        string   `json:"date"`
	Net         *float64 `json:"netUSD"`
	Filed       string   `json:"filed,omitempty"`
	Sales       *float64 `json:"creationsUSD,omitempty"`
	Redemptions *float64 `json:"redemptionsUSD,omitempty"`
	Assets      *float64 `json:"assetsUSD,omitempty"`
	Shares      *float64 `json:"sharesOutstanding,omitempty"`
	NAV         *float64 `json:"navUSD,omitempty"`
	Missing     []string `json:"missingFunds,omitempty"`
}

type Result struct {
	Status    string        `json:"status"`
	Symbol    string        `json:"symbol"`
	Fund      string        `json:"fund"`
	Source    string        `json:"source"`
	Method    string        `json:"method"`
	Frequency string        `json:"frequency"`
	Fetched   time.Time     `json:"fetchedAt"`
	Cached    bool          `json:"cached"`
	Warning   string        `json:"warning,omitempty"`
	Latest    string        `json:"sourceThrough"`
	More      bool          `json:"hasEarlier"`
	Rows      []Observation `json:"rows"`
	Net       *float64      `json:"windowNetUSD"`
	Streak    int           `json:"signedStreakInWindow"`
}

type source struct {
	symbol, fund, url, method string
	parse                     func([]byte) (series, error)
}

type series map[string][]Observation

const farside = "https://farside.co.uk/"
const daily = "Farside 美国现货 ETF 日净流入，百万美元已转美元。缺报列不作零，合计可能暂缺或修订。"

func lookup(name string) (source, error) {
	switch strings.ToUpper(strings.TrimSpace(name)) {
	case "BTC", "BTCUSDT", "比特币":
		return source{"BTC", "Total", farside + "bitcoin-etf-flow-all-data/", daily, cryptoFlows}, nil
	case "ETH", "ETHUSDT", "以太坊":
		return source{"ETH", "Total", farside + "ethereum-etf-flow-all-data/", daily, cryptoFlows}, nil
	case "ANT", "ANTHROPIC", "CLAUDE", "ANTU":
		return source{"ANT", "ANTU", "https://accounts.profunds.com/etfdata/ByFund/ANTU-historical_nav.csv",
			"ProShares Ultra Anthropic 杠杆 ETF，份额日增量乘当日净值估算。非股票资金流。", anthropic}, nil
	case "NVDA", "NVIDIA", "英伟达", "NVDL":
		return source{"NVDA", "NVDL", "https://www.frenzycap.com/quote/NVDL/flows",
			"Frenzy Capital 汇总 SEC 月报，GraniteShares 英伟达杠杆 ETF。披露有滞后，非股票资金流。", nvidia}, nil
	}
	return source{}, errors.New("支持 BTC、ETH、ANT（ANTU）、NVDA（NVDL）")
}

func (q *Request) normalize(s source) error {
	if q.Limit == 0 {
		q.Limit = 30
	}
	if q.Limit < 1 || q.Limit > 120 {
		return errors.New("limit 应为 1–120")
	}
	q.Fund = strings.ToUpper(strings.TrimSpace(q.Fund))
	if q.Fund == "" {
		q.Fund = s.fund
	}
	layout := time.DateOnly
	if s.symbol == "NVDA" {
		layout = "2006-01"
	}
	for _, d := range []string{q.Start, q.End} {
		if d == "" {
			continue
		}
		if _, err := time.Parse(layout, d); err != nil {
			return fmt.Errorf("日期格式示例 %s", layout)
		}
	}
	if q.End != "" && q.Start > q.End {
		return errors.New("开始时间不能晚于结束时间")
	}
	return nil
}

func (c *Client) Query(ctx context.Context, q Request) (Result, error) {
	var r Result
	s, err := lookup(q.Symbol)
	if err != nil {
		return r, err
	}
	if err = q.normalize(s); err != nil {
		return r, err
	}
	data, err := c.load(ctx, s, &r)
	if err != nil {
		return r, err
	}
	rows := data[q.Fund]
	if len(rows) == 0 {
		return r, fmt.Errorf("该标的无此基金，可选 %v", funds(data))
	}
	r.Symbol, r.Fund, r.Source, r.Method = s.symbol, q.Fund, s.url, s.method
	r.Frequency = "daily"
	if s.symbol == "NVDA" {
		r.Frequency = "monthly"
	}
	r.Latest = rows[len(rows)-1].Date
	for _, v := range rows {
		if v.Date >= q.Start && (q.End == "" || v.Date <= q.End) {
			r.Rows = append(r.Rows, v)
		}
	}
	if len(r.Rows) == 0 {
		return r, fmt.Errorf("所选范围没有记录，数据截至 %s", r.Latest)
	}
	if n := len(r.Rows) - q.Limit; n > 0 {
		r.More = true
		r.Rows = r.Rows[n:]
	}
	r.summarize()
	return r, nil
}

func (r *Result) summarize() {
	r.Status = "ok"
	if r.Warning != "" {
		r.Status = "partial"
	}
	total := 0.0
	complete := true
	for _, v := range r.Rows {
		if v.Net == nil || len(v.Missing) > 0 {
			r.Status = "partial"
			r.Streak = 0
			complete = false
			continue
		}
		total += *v.Net
		switch {
		case *v.Net > 0:
			r.Streak = max(0, r.Streak) + 1
		case *v.Net < 0:
			r.Streak = min(0, r.Streak) - 1
		default:
			r.Streak = 0
		}
	}
	if complete {
		total = math.Round(total*100) / 100
		r.Net = &total
	}
}
