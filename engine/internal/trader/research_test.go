package trader

import (
	"context"
	"strings"
	"testing"

	"desk/internal/agenttools"
	"desk/internal/ai"
)

func TestResearchLimits(t *testing.T) {
	for _, call := range []toolCall{
		{"websearch", `{"query":"test","numResults":0}`},
		{"get_stock_flow", `{"symbol":"MU","limit":0}`},
		{"websearch", `{"query":"test","url":"https://example.org"}`},
	} {
		if agenttools.ValidateNative(call.Name, call.Args) == nil {
			t.Fatal(call.Name)
		}
	}
}

func TestPublicToolsWithoutTradingAccount(t *testing.T) {
	for _, mode := range []string{"trading", "optimization"} {
		t.Run(mode, func(t *testing.T) {
			rounds := 0
			s := nativeTestService(t, func(req nativeRequest) any {
				rounds++
				names := map[string]bool{}
				for _, tool := range req.Tools {
					names[tool.Function.Name] = true
				}
				if !names["websearch"] || !names["get_stock_flow"] || !names["get_etf_flow"] {
					t.Error("missing research tools", names)
				}
				if names["submit_decisions"] || names["get_account"] || names["set_protection"] {
					t.Error("trade tools exposed", names)
				}
				if rounds == 1 {
					return nativeReply("参数检查",
						ai.ToolCall{ID: "badweb", Name: "websearch", Arguments: `{"query":" "}`},
						ai.ToolCall{ID: "badstock", Name: "get_stock_flow", Arguments: `{"symbol":"../test"}`},
						ai.ToolCall{ID: "trade", Name: "submit_decisions", Arguments: `{"decisions":[]}`})
				}
				got := nativeResults(t, req)
				for _, key := range []string{"badweb", "badstock"} {
					if !strings.Contains(got[key], "unavailable") {
						t.Error(key, got[key])
					}
				}
				if !strings.Contains(got["trade"], "tool_unavailable") {
					t.Error(got["trade"])
				}
				return nativeReply("检查结束")
			})
			if mode == "trading" {
				if _, err := s.SwitchMode(context.Background(), "trading", s.conversationID()); err != nil {
					t.Fatal(err)
				}
				s.say("user", "", "check")
			}
			if err := s.answer(context.Background()); err != nil || rounds != 2 {
				t.Fatal(err, rounds)
			}
		})
	}
}
