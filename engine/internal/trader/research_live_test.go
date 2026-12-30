//go:build researchlive

package trader

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"desk/internal/ai"
	"desk/internal/stockflow"
	"desk/internal/websearch"
)

// Mock only the model. The panel reaches both public providers via the real executor.
func TestLiveResearchInPanel(t *testing.T) {
	rounds := 0
	svc := nativeTestService(t, func(req nativeRequest) any {
		rounds++
		if rounds == 1 {
			return nativeReply("同时核对美光的成交方向和公告",
				ai.ToolCall{ID: "flow", Name: "get_stock_flow", Arguments: `{"symbol":"美光","limit":3}`},
				ai.ToolCall{ID: "web", Name: "websearch",
					Arguments: `{"query":"Micron quarterly earnings investor relations","numResults":3}`})
		}
		results := nativeResults(t, req)
		var flow stockflow.Result
		var search websearch.Result
		if json.Unmarshal([]byte(results["flow"]), &flow) != nil || flow.Symbol != "MU" || len(flow.Rows) != 3 {
			t.Error("stock flow unavailable", results["flow"])
		}
		if json.Unmarshal([]byte(results["web"]), &search) != nil || len(search.Results) == 0 {
			t.Error("no search results", results["web"])
		}
		t.Log(flow.Symbol, flow.SourceThrough, len(search.Results))
		return nativeReply("查询完成")
	})
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := svc.answer(ctx); err != nil {
		t.Fatal(err)
	}
	if rounds != 2 {
		t.Fatal(rounds)
	}
}
