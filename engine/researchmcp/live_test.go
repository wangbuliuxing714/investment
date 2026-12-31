//go:build researchlive

package main

import (
	"encoding/json"
	"testing"
)

func TestPublicStdio(t *testing.T) {
	c := openSession(t, true)
	checkList(t, c)
	app := object{"symbol": "APP"}
	future := object{"symbol": "APPUSDT", "limit": 5}
	inputs := map[string]object{
		"get_stock_flow":  {"symbol": "英伟达", "limit": 2},
		"get_etf_flow":    {"symbol": "TSLL", "limit": 2},
		"websearch":       {"query": "AppLovin investor relations", "numResults": 1},
		"get_stock_quote": app, "get_stock_news": app, "get_analyst_targets": app,
		"get_etf_holdings": {"symbol": "QQQ"}, "get_option_activity": app,
		"get_contracts": {}, "get_contract_snapshot": app,
		"screen_inflows":    {"symbols": []string{"APP", "IBM", "NVDA", "ANET"}, "days": 1},
		"get_price_history": {"symbol": "APP", "limit": 2}, "get_target_history": app,
		"backtest_price_move": {"symbol": "NVDA", "triggerPct": -2, "targetPct": 1, "holdingDays": 1},
		"estimate_position":   estimateArgs(),
	}
	for _, name := range allowed {
		t.Run(name, func(t *testing.T) {
			args := inputs[name]
			if args == nil {
				args = future
			}
			out := call(t, c, name, args)
			summary := object{}
			for _, key := range []string{"status", "estimatedLiquidation", "sourceThrough", "through", "NetUSD", "expiry",
				"evaluated", "missing", "samples", "symbol", "count", "warning", "asOf", "volumePutCall", "note", "errors"} {
				if v, ok := out[key]; ok {
					summary[key] = v
				}
			}
			for _, key := range []string{"holdings", "calls", "matches", "rows", "items", "results", "Bars", "scenarios"} {
				if arr, ok := out[key].([]any); ok {
					summary[key] = len(arr)
				}
			}
			raw, _ := json.Marshal(summary)
			t.Log(string(raw))
			assertLiveOutput(t, name, out)
		})
	}
}

func assertLiveOutput(t *testing.T, name string, out object) {
	t.Helper()
	if out["status"] == "unavailable" || out["evaluated"] == 0.0 {
		t.Fail()
	}
	rowsKey := map[string]string{
		"get_stock_flow": "rows", "get_etf_flow": "rows", "websearch": "results",
		"get_stock_news": "items", "get_etf_holdings": "holdings", "get_price_history": "Bars",
		"get_target_history": "calls", "estimate_position": "scenarios",
	}
	if key := rowsKey[name]; key != "" {
		if rows, ok := out[key].([]any); !ok || len(rows) == 0 {
			t.Errorf("missing %s", key)
		}
	}
	if name == "get_target_history" && out["priceData"] == nil {
		t.Error("no price history")
	}
	if name == "get_contract_snapshot" && out["funding"] == nil {
		t.Error("no mark price")
	}
}

func TestWatchlistStdio(t *testing.T) {
	c := openSession(t, true)
	for _, sym := range []string{"NVDA", "ANT", "SKHY", "MU", "SNDK", "TSLA"} {
		t.Run(sym, func(t *testing.T) {
			out := call(t, c, "get_stock_flow", object{"symbol": sym, "limit": 2})
			assertLiveOutput(t, "get_stock_flow", out)
			if out["symbol"] != sym || out["sourceThrough"] == nil {
				t.Fatal("unexpected stock")
			}
			t.Log(sym, out["sourceThrough"])
		})
	}
	for _, v := range []struct{ fund, stock, frequency string }{
		{"NVDU", "NVDA", "daily"}, {"NVDL", "NVDA", "monthly"}, {"ANTU", "ANT", "daily"},
		{"SKHU", "SKHY", "daily"}, {"MULL", "MU", "monthly"}, {"SNDU", "SNDK", "monthly"}, {"TSLL", "TSLA", "daily"},
	} {
		t.Run(v.fund, func(t *testing.T) {
			out := call(t, c, "get_etf_flow", object{"symbol": v.fund, "limit": 2})
			assertLiveOutput(t, "get_etf_flow", out)
			if out["symbol"] != v.stock || out["fund"] != v.fund || out["frequency"] != v.frequency {
				t.Fatal("unexpected fund, stock or frequency")
			}
			t.Log(v.fund, v.frequency, out["sourceThrough"])
		})
	}
}
