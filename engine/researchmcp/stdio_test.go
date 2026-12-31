package main

import (
	"context"
	"encoding/json"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"os"
	"os/exec"
	"slices"
	"testing"
	"time"
)

var allowed = []string{
	"get_stock_flow", "get_etf_flow", "websearch", "get_funding", "get_order_book", "get_order_flow",
	"get_open_interest", "get_indicators", "get_stock_quote", "get_stock_news", "get_analyst_targets",
	"get_etf_holdings", "get_option_activity", "get_contracts", "get_contract_snapshot", "screen_inflows",
	"get_price_history", "get_target_history", "backtest_price_move", "estimate_position",
}

func openSession(t *testing.T, live bool) *mcp.ClientSession {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	t.Cleanup(cancel)
	var tr mcp.Transport
	if live {
		exe := os.Getenv("INVESTMENT_MCP_EXE")
		if exe == "" {
			t.Fatal("INVESTMENT_MCP_EXE required")
		}
		cmd := exec.CommandContext(ctx, exe)
		cmd.Stderr = os.Stderr
		tr = &mcp.CommandTransport{Command: cmd}
	} else {
		a, b := mcp.NewInMemoryTransports()
		sess, err := server().Connect(ctx, a, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { sess.Close() })
		tr = b
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "investment-tests", Version: "1"}, nil)
	session, err := client.Connect(ctx, tr, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { session.Close() })
	return session
}

func checkList(t *testing.T, c *mcp.ClientSession) {
	r, err := c.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Tools) != len(allowed) {
		t.Fatal(len(r.Tools))
	}
	for _, tool := range r.Tools {
		if !slices.Contains(allowed, tool.Name) || tool.Annotations == nil || !tool.Annotations.ReadOnlyHint {
			t.Fatal(tool.Name)
		}
	}
}
func TestOnlyPublicSurface(t *testing.T) {
	c := openSession(t, false)
	checkList(t, c)
	for name, args := range map[string]object{
		"get_trading_history": {}, "place_order": {}, "get_balance": {},
		"get_funding":     {"symbol": "APPUSDT", "environment": "active"},
		"get_stock_quote": {"symbol": "../../secret"},
		"screen_inflows":  {"symbols": []string{"MSFT", "msft"}},
		"websearch":       {"query": "password=example"},
	} {
		out, err := c.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
		if err == nil && !out.IsError {
			t.Errorf("unexpectedly allowed %s", name)
		}
	}
}
func call(t *testing.T, c *mcp.ClientSession, name string, args object) object {
	t.Helper()
	res, err := c.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Content) == 0 {
		t.Fatal("missing tool content")
	}
	raw := res.Content[0].(*mcp.TextContent).Text
	if res.IsError {
		t.Fatal(raw)
	}
	var data object
	if e := json.Unmarshal([]byte(raw), &data); e != nil {
		t.Fatal(e)
	}
	return data
}

func estimateArgs() object {
	return object{"marginUSDT": 200, "leverage": 5, "entry": 495.14, "side": "long",
		"maintenancePct": 2, "targets": []float64{505, 515}}
}

func TestToolCalculation(t *testing.T) {
	out := call(t, openSession(t, false), "estimate_position", estimateArgs())
	if out["notionalUSDT"] != 1000.0 {
		t.Fatal(out)
	}
}
