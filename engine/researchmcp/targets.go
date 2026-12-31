package main

import (
	"context"
	"desk/internal/stockflow"
	"errors"
	"sort"
	"strings"
	"time"
)

type recommendation struct {
	Date, Firm, Action, Rating   string
	TargetUSD                    float64
	FirstTouch, Through, Outcome string
}
type scoreboard struct {
	Samples, Hits int
	HitPct        float64
}

func (f *feeds) targets(ctx context.Context, in security) (object, error) {
	sym, err := stockflow.Symbol(in.Symbol)
	if err != nil {
		return nil, err
	}
	raw, src, err := f.read(ctx, "https://finviz.com/stock?t="+sym, false)
	if err != nil {
		return nil, err
	}
	page := parseTables(raw)
	if !strings.HasPrefix(page.title, sym+" -") {
		return nil, errors.New("评级页代码不一致")
	}
	calls := ratingTable(page.rows)
	if len(calls) == 0 {
		return nil, errors.New("缺少可识别的公开评级")
	}
	out := object{"data": src, "symbol": sym, "calls": calls,
		"note": "仅统计页面可见记录。以发布当日收盘价定方向，下一交易日起12个月内盘中触及算成功。" +
			"未过期、同价、缺少当日报价或遇到拆股的记录不进分母。样本不代表机构整体排名。"}
	prices, err := f.chart(ctx, sym)
	if err != nil {
		out["warning"] = err.Error()
		return out, nil
	}
	scores := map[string]scoreboard{}
	for i := range calls {
		v := &calls[i]
		v.evaluate(prices)
		if v.Outcome != "hit" && v.Outcome != "miss" {
			continue
		}
		score := scores[v.Firm]
		score.Samples++
		if v.Outcome == "hit" {
			score.Hits++
		}
		score.HitPct = round(float64(score.Hits)*100/float64(score.Samples), 2)
		scores[v.Firm] = score
	}
	out["completedByFirm"], out["priceData"] = scores, prices.Info
	return out, nil
}

func ratingTable(rows [][]string) []recommendation {
	calls := []recommendation{}
	enabled := false
	for _, r := range rows {
		if r == nil {
			enabled = false
		}
		if len(r) < 5 {
			continue
		}
		if r[2] == "Analyst" && strings.Contains(r[4], "Price Target") {
			enabled = true
			continue
		}
		if !enabled {
			continue
		}
		call, ok := parseTarget(r)
		if !ok {
			continue
		}
		calls = append(calls, call)
		if len(calls) == 100 {
			break
		}
	}
	return calls
}
func parseTarget(r []string) (recommendation, bool) {
	date, start := isoDate(r[0]), strings.LastIndex(r[4], "$")
	if date == "" || start < 0 || r[2] == "" {
		return recommendation{}, false
	}
	n, err := amount(r[4][start:])
	if err != nil || n <= 0 || len(r[2]) > 180 {
		return recommendation{}, false
	}
	firm := r[2]
	if code, rest, ok := strings.Cut(firm, " "); ok && len(code) == 1 && strings.HasPrefix(rest, code) {
		firm = rest
	}
	return recommendation{Date: date, Firm: firm, Action: r[1], Rating: r[3], TargetUSD: n}, true
}

func (v *recommendation) evaluate(prices dailyData) {
	bars := prices.Bars
	i := sort.Search(len(bars), func(i int) bool { return bars[i].Date >= v.Date })
	v.Outcome = "unscored"
	if i >= len(bars) || bars[i].Date != v.Date || v.TargetUSD == bars[i].Close {
		return
	}
	start, _ := time.Parse(time.DateOnly, v.Date)
	end := start.AddDate(1, 0, 0).Format(time.DateOnly)
	for _, split := range prices.Splits {
		if split > v.Date {
			return
		}
	}
	j := sort.Search(len(bars), func(i int) bool { return bars[i].Date > end })
	v.Through = bars[j-1].Date
	v.FirstTouch = firstTouch(bars[i+1:j], bars[i].Close, (v.TargetUSD/bars[i].Close-1)*100)
	v.Outcome = "pending"
	if bars[len(bars)-1].Date < end {
		return
	}
	v.Outcome = "miss"
	if v.FirstTouch != "" {
		v.Outcome = "hit"
	}
}
