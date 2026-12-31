package main

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"sort"
	"time"

	"desk/internal/stockflow"
)

type screener struct {
	f     *feeds
	query func(context.Context, stockflow.Request) (stockflow.Result, error)
	gate  chan struct{}
}
type screenRequest struct {
	Symbols   []string `json:"symbols,omitempty" jsonschema:"自选代码最多24个。留空按全部币安美股合约代码分页，包含需剔除的 ETF"`
	Offset    int      `json:"offset,omitempty" jsonschema:"从零开始的分页位置，仅自动清单可用"`
	Days      int      `json:"days,omitempty" jsonschema:"最近完整交易日数量 1–20，默认3"`
	MaxMove   *float64 `json:"maxChangePct,omitempty" jsonschema:"整个窗口收盘累计涨跌的绝对值上限，默认1"`
	MinLarge  float64  `json:"minLargeUSD,omitempty" jsonschema:"窗口累计大单净买入下限，默认只要求大于零"`
	MinStreak int      `json:"minLargeStreak,omitempty" jsonschema:"末尾连续大单净流入天数下限，默认0"`
}

const batchSize = 24

func (q *screenRequest) validate() error {
	if len(q.Symbols) > batchSize || q.Offset < 0 || len(q.Symbols) > 0 && q.Offset != 0 {
		return errors.New("自选最多24个，不支持 offset")
	}
	if q.Days == 0 {
		q.Days = 3
	}
	if q.MaxMove == nil {
		v := 1.0
		q.MaxMove = &v
	}
	if err := q.validateRange(); err != nil {
		return err
	}
	return q.normalizeSymbols()
}
func (q screenRequest) validateRange() error {
	if q.Days < 1 || q.Days > 20 || q.MinLarge < 0 || q.MinStreak < 0 || q.MinStreak > q.Days {
		return errors.New("天数、连续天数或大单门槛不合法")
	}
	if *q.MaxMove < 0 || *q.MaxMove > 100 {
		return errors.New("涨跌幅上限须为0至100个百分点")
	}
	return nil
}
func (q screenRequest) normalizeSymbols() error {
	seen := map[string]bool{}
	for i, v := range q.Symbols {
		sym, err := stockflow.Symbol(v)
		if err != nil {
			return err
		}
		if seen[sym] {
			return fmt.Errorf("重复标的 %s", sym)
		}
		q.Symbols[i], seen[sym] = sym, true
	}
	return nil
}

type match struct {
	TradingDates                                            []string
	Symbol, Contract, Source, Start, Through                string
	StartCloseUSD, CloseUSD, ChangePct, NetUSD, LargeNetUSD float64
	LargeStreak                                             int
}
type checked struct {
	code string
	item match
	err  error
}

func (s screener) run(ctx context.Context, q screenRequest) (object, error) {
	if err := q.validate(); err != nil {
		return nil, err
	}
	m, err := s.f.universe(ctx)
	if err != nil {
		return nil, err
	}
	codes := q.Symbols
	var next *int
	if len(codes) == 0 {
		if q.Offset >= len(m.Codes) {
			return nil, errors.New("offset 超出合约列表")
		}
		end := min(len(m.Codes), q.Offset+batchSize)
		codes = m.Codes[q.Offset:end]
		if end < len(m.Codes) {
			next = &end
		}
	}
	results := make(chan checked, len(codes))
	for _, code := range codes {
		go func() {
			item, err := s.check(ctx, code, m.ByStock[code], q.Days)
			results <- checked{code, item, err}
		}()
	}
	checkedItems := make([]checked, 0, len(codes))
	for range codes {
		checkedItems = append(checkedItems, <-results)
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	out := rank(q, checkedItems)
	out["universeSize"], out["nextOffset"], out["exchange"] = len(m.Codes), next, m.Source
	out["note"] = "本批按相同的美东完整交易日比较，首日收盘作基准。跨页须核对日期。" +
		"总净额和大单净额均须为正。大单不识别机构。"
	return out, nil
}

func (s screener) check(ctx context.Context, code, contract string, days int) (match, error) {
	if contract == "" {
		return match{}, errors.New("未在币安交易的美股合约清单中")
	}
	select {
	case s.gate <- struct{}{}:
		defer func() { <-s.gate }()
	case <-ctx.Done():
		return match{}, ctx.Err()
	}
	r, err := s.query(ctx, stockflow.Request{Symbol: code, Limit: days + 2})
	if err != nil {
		return match{}, err
	}
	return summarizeFlows(r, contract, days)
}
func summarizeFlows(r stockflow.Result, contract string, days int) (match, error) {
	a := r.Rows
	if len(a) > 0 && a[len(a)-1].Intraday {
		a = a[:len(a)-1]
	}
	if len(a) < days+1 {
		return match{}, errors.New("完整样本不足")
	}
	a = a[len(a)-days-1:]
	if a[len(a)-1].Date < time.Now().In(eastern).AddDate(0, 0, -4).Format(time.DateOnly) {
		return match{}, errors.New("数据超过4个自然日")
	}
	v := match{Symbol: r.Symbol, Contract: contract, Start: a[0].Date, Source: r.Source,
		StartCloseUSD: a[0].CloseUSD, Through: a[days].Date, CloseUSD: a[days].CloseUSD}
	if v.StartCloseUSD <= 0 || v.CloseUSD <= 0 {
		return match{}, errors.New("缺少区间收盘价")
	}
	return v.withOrders(a[1:])
}
func (v match) withOrders(rows []stockflow.Observation) (match, error) {
	for _, row := range rows {
		v.TradingDates = append(v.TradingDates, row.Date)
		if row.CloseUSD <= 0 || row.Intraday {
			return match{}, errors.New("区间有无效收盘价或暂报数据")
		}
		if row.LargeNetUSD == nil {
			return match{}, errors.New("大单数据缺失")
		}
		v.NetUSD += row.NetUSD
		v.LargeNetUSD += *row.LargeNetUSD
		v.LargeStreak++
		if *row.LargeNetUSD <= 0 {
			v.LargeStreak = 0
		}
	}
	v.ChangePct = (v.CloseUSD/v.StartCloseUSD - 1) * 100
	return v, nil
}
func (q screenRequest) accept(v match) bool {
	return v.LargeNetUSD > 0 && v.LargeNetUSD >= q.MinLarge && v.NetUSD > 0 &&
		math.Abs(v.ChangePct) <= *q.MaxMove+1e-8 && v.LargeStreak >= q.MinStreak
}

// The newest available dates set the comparison window regardless of worker completion order.
func latestWindow(items []checked) match {
	var latest match
	for _, c := range items {
		v := c.item
		if c.err != nil || v.Through < latest.Through {
			continue
		}
		if v.Through > latest.Through || v.Start > latest.Start ||
			(v.Start == latest.Start && slices.Compare(v.TradingDates, latest.TradingDates) > 0) {
			latest = v
		}
	}
	return latest
}

func rank(q screenRequest, items []checked) object {
	window := latestWindow(items)
	missing := map[string]string{}
	results := []match{}
	for _, c := range items {
		v := c.item
		if c.err != nil {
			missing[c.code] = c.err.Error()
			continue
		}
		if v.Start != window.Start || !slices.Equal(v.TradingDates, window.TradingDates) || v.Through != window.Through {
			missing[c.code] = "与本批最新交易日区间不一致"
			continue
		}
		if !q.accept(v) {
			continue
		}
		v.ChangePct = round(v.ChangePct, 4)
		v.NetUSD, v.LargeNetUSD = round(v.NetUSD, 2), round(v.LargeNetUSD, 2)
		results = append(results, v)
	}
	sort.Slice(results, func(i, j int) bool {
		if results[i].LargeNetUSD == results[j].LargeNetUSD {
			return results[i].Symbol < results[j].Symbol
		}
		return results[i].LargeNetUSD > results[j].LargeNetUSD
	})
	return object{"matches": slices.Clip(results), "missing": missing, "evaluated": len(items) - len(missing),
		"checked": len(items), "through": window.Through, "start": window.Start, "days": q.Days}
}
