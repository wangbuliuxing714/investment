package trader

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"desk/internal/agenttools"
	"desk/internal/ai"
	"desk/internal/etfflow"
	"desk/internal/store"
)

func TestETFPermissions(t *testing.T) {
	s := &Service{}
	s.conversation.Mode = "optimization"
	a := &agentState{service: s}
	if !readOnlyTool("get_etf_flow") || a.modeDenial("get_etf_flow", "") != "" {
		t.Fatal("ETF research blocked")
	}
	for _, name := range []string{"get_positions", "get_market", "set_protection", "submit_decisions"} {
		if a.modeDenial(name, "") == "" {
			t.Fatal(name)
		}
	}
	for _, args := range []string{`{}`, `{"symbol":"BTC","url":"example"}`, `{"symbol":1}`} {
		if agenttools.ValidateNative("get_etf_flow", args) == nil {
			t.Fatal(args)
		}
	}
}

func TestETFSnapshot(t *testing.T) {
	path := filepath.Join(t.TempDir(), "etf.db")
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err = db.SaveETFSnapshot("BTC", "test"); err != nil {
		t.Fatal(err)
	}
	if data, err := db.ETFSnapshot("BTC"); err != nil || data != "test" {
		t.Fatal(err, data)
	}
	if data, err := db.ETFSnapshot("ETH"); err != nil || data != "" {
		t.Fatal(err, data)
	}
}

func queryETF(t *testing.T, a *agentState, args string) etfflow.Result {
	t.Helper()
	var result etfflow.Result
	raw := a.call(context.Background(), ai.ToolCall{Name: "get_etf_flow", Arguments: args})
	if err := json.Unmarshal([]byte(raw), &result); err != nil || len(result.Rows) == 0 {
		t.Fatal(raw)
	}
	return result
}
