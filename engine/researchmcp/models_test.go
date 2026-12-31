package main

import (
	"context"
	"testing"
	"time"

	"desk/internal/stockflow"
)

func TestMarginCases(t *testing.T) {
	rate := 2.0
	q := marginCase{Margin: 200, Leverage: 5, Entry: 495.14, Side: "long", Targets: []float64{505, 515, 400}, MMR: &rate}
	result, err := estimate(t.Context(), q)
	if err != nil {
		t.Fatal(err)
	}
	rows := result["scenarios"].([]object)
	if round(*result["estimatedLiquidation"].(*float64), 2) != 404.20 || rows[0]["netPnlUSDT"] != 19.9136 ||
		round(rows[1]["netPnlUSDT"].(float64), 2) != 40.11 || rows[2]["equityUSDT"] != nil {
		t.Fatal(result)
	}
}

func TestShortMarginAndUnknownRates(t *testing.T) {
	rate := 2.0
	q := marginCase{Margin: 200, Leverage: 5, MMR: &rate}
	q.Side = "short"
	q.FeeBps = 5
	q.Funding = 2
	q.Entry = 100
	q.Targets = []float64{90}
	result, err := estimate(t.Context(), q)
	if err != nil || result["scenarios"].([]object)[0]["netPnlUSDT"] != 97.05 {
		t.Fatal(result, err)
	}
	if round(*result["estimatedLiquidation"].(*float64), 2) != 117.40 {
		t.Fatal(result)
	}
	q.MMR = nil
	result, err = estimate(t.Context(), q)
	if err != nil || result["estimatedLiquidation"].(*float64) != nil {
		t.Fatal(result)
	}
	rate = 25
	q.MMR = &rate
	if _, err = estimate(t.Context(), q); err == nil {
		t.Fatal("insufficient margin")
	}
	q.MMR = nil
	q.Targets = []float64{0}
	if _, err = estimate(t.Context(), q); err == nil {
		t.Fatal("nonpositive target")
	}
}

func TestNoLookahead(t *testing.T) {
	bars := []dayBar{
		{Date: "2025-01-01", Close: 100},
		{Date: "2025-01-02", Close: 98, High: 120},
		{Date: "2025-01-03", Close: 99, High: 99},
		{Date: "2025-01-04", Close: 90, High: 110},
	}
	out := study{Lookback: 5, Days: 1, Trigger: -2, Target: 3}.run(bars)
	if out["touched"] != 0 || out["samples"] != 1 || out["positiveCloses"] != 1 {
		t.Fatal(out)
	}
	r := recommendation{Date: "2025-01-02", TargetUSD: 100}
	prices := dailyData{Bars: bars}
	r.evaluate(prices)
	if r.Outcome != "pending" || r.FirstTouch != "2025-01-04" {
		t.Fatal(r)
	}
	prices.Bars = append(prices.Bars, dayBar{Date: "2026-01-06", High: 999, Low: 1, Close: 90})
	r.evaluate(prices)
	if r.Outcome != "hit" {
		t.Fatal(r)
	}
	r = recommendation{Date: "2025-01-02", TargetUSD: 119}
	r.evaluate(prices)
	if r.Outcome != "miss" {
		t.Fatal(r)
	}
	prices.Splits = []string{"2025-05-01"}
	r.evaluate(prices)
	if r.Outcome != "unscored" {
		t.Fatal(r)
	}
}

func TestScreenUsesOnlyClosedDays(t *testing.T) {
	last := time.Now().AddDate(0, 0, -1).Format(time.DateOnly)
	plus := 7.0
	rows := []stockflow.Observation{
		{CloseUSD: 100}, {CloseUSD: 101, NetUSD: 10, LargeNetUSD: &plus, Date: last},
		{CloseUSD: 200, Intraday: true},
	}
	s := screener{query: func(context.Context, stockflow.Request) (stockflow.Result, error) {
		return stockflow.Result{Rows: rows}, nil
	}, gate: make(chan struct{}, 1)}
	v, err := s.check(t.Context(), "APP", "APPUSDT", 1)
	if err != nil || v.CloseUSD != 101 || v.Through != last || v.LargeStreak != 1 {
		t.Fatal(v, err)
	}
	q := screenRequest{Days: 1, MinStreak: 1}
	if err = q.validate(); err != nil {
		t.Fatal(err)
	}
	v2 := v
	v2.Through = "2000-01-01"
	v3 := v
	v3.LargeNetUSD = -2
	out := rank(q, []checked{{item: v}, {code: "OLD", item: v2}, {item: v3}})
	if len(out["matches"].([]match)) != 1 || len(out["missing"].(map[string]string)) != 1 {
		t.Fatal(out)
	}
	rows[1].LargeNetUSD = nil
	if _, err = s.check(t.Context(), "APP", "APPUSDT", 1); err == nil {
		t.Fatal("missing orders")
	}
}

func TestScreenDatesAndOrder(t *testing.T) {
	q := screenRequest{Days: 3}
	if err := q.validate(); err != nil {
		t.Fatal(err)
	}
	good := match{Symbol: "APP", Start: "2026-12-24", Through: "2026-12-30", NetUSD: 25, LargeNetUSD: 20,
		TradingDates: []string{"2026-12-28", "2026-12-29", "2026-12-30"}}
	older := good
	older.Start = "2026-12-23"
	older.TradingDates = []string{"2026-12-24", "2026-12-29", "2026-12-30"}
	a, b := checked{item: good, code: "APP"}, checked{item: older, code: "OLD"}
	for _, batch := range [][]checked{{a, b}, {b, a}} {
		out := rank(q, batch)
		if out["evaluated"] != 1 || out["missing"].(map[string]string)["OLD"] == "" {
			t.Fatal(out)
		}
	}
}
