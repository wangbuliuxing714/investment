package main

import (
	"context"
	"errors"
	"slices"
)

type study struct {
	Symbol   string  `json:"symbol"`
	Trigger  float64 `json:"triggerPct" jsonschema:"2表示当天涨幅至少2%，-2表示跌幅至少2%"`
	Target   float64 `json:"targetPct" jsonschema:"之后盘中相对信号日收盘的触及幅度，可正可负"`
	Days     int     `json:"holdingDays" jsonschema:"触价窗口1–60个交易日"`
	Lookback int     `json:"lookback,omitempty" jsonschema:"纳入最近多少个交易日，默认500，最多1250"`
}
type event struct {
	Date, Until, FirstTouch string
	ReturnPct               float64
}

func (f *feeds) backtest(ctx context.Context, in study) (object, error) {
	if in.Lookback == 0 {
		in.Lookback = 500
	}
	if in.Lookback <= in.Days || in.Lookback > 1250 || in.Days < 1 || in.Days > 60 {
		return nil, errors.New("样本或持有期不合理")
	}
	for _, p := range []float64{in.Trigger, in.Target} {
		if !validMove(p) {
			return nil, errors.New("阈值用有符号百分数，不能为0")
		}
	}
	d, err := f.chart(ctx, in.Symbol)
	if err != nil {
		return nil, err
	}
	out := in.run(d.Bars)
	out["data"] = d.Info
	return out, nil
}

func (q study) run(bars []dayBar) object {
	a := bars[max(0, len(bars)-q.Lookback):]
	events := []event{}
	var total float64
	var hits, up int
	for i := 1; i+q.Days < len(a); i++ {
		if !reached(a[i].Close, a[i-1].Close, q.Trigger) {
			continue
		}
		b := a[i]
		end := a[i+q.Days]
		ret := (end.Close/b.Close - 1) * 100
		touch := firstTouch(a[i+1:i+q.Days+1], b.Close, q.Target)
		events = append(events, event{b.Date, end.Date, touch, round(ret, 4)})
		if touch != "" {
			hits++
		}
		if ret > 0 {
			up++
		}
		total += ret
	}
	n := len(events)
	out := object{"input": q, "from": a[0].Date, "through": a[len(a)-1].Date, "availableDays": len(a),
		"samples": n, "touched": hits, "positiveCloses": up, "lastSignals": slices.Clip(events[max(0, n-10):]),
		"note": "日线事件研究，触价从下一交易日起算。剔除未到期信号，区间可能重叠，不含费用，不等于未来概率。"}
	if n > 0 {
		out["hitPct"] = round(100*float64(hits)/float64(n), 2)
		out["meanReturnPct"] = round(total/float64(n), 4)
	}
	return out
}
func reached(price, base, threshold float64) bool {
	move := (price/base - 1) * 100
	if threshold > 0 {
		return move+1e-9 >= threshold
	}
	return move-1e-9 <= threshold
}
func firstTouch(bars []dayBar, base, threshold float64) string {
	for _, b := range bars {
		px := b.High
		if threshold < 0 {
			px = b.Low
		}
		if reached(px, base, threshold) {
			return b.Date
		}
	}
	return ""
}
func validMove(p float64) bool { return p != 0 && p > -100 && p <= 1000 }
