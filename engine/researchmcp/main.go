// Command researchmcp serves only public research tools over stdin/stdout.
package main

import (
	"context"
	"log"
	"time"

	"desk/internal/binance"
	"desk/internal/etfflow"
	"desk/internal/stockflow"
	"desk/internal/websearch"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func main() {
	if err := server().Run(context.Background(), &mcp.StdioTransport{}); err != nil {
		log.Fatal(err)
	}
}

func server() *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "investment", Version: "1.0.0"}, nil)
	stocks := stockflow.New()
	registerDesk(s, stocks, etfflow.New(&snapshots{}), websearch.New())
	registerFutures(s, binance.NewPublicResearch())
	data := newFeeds()
	registerEquities(s, data, stocks)
	registerModels(s, data)
	return s
}

func expose[I, O any](s *mcp.Server, name, description string, run func(context.Context, I) (O, error)) {
	tool := &mcp.Tool{Name: name, Description: description, Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}}
	mcp.AddTool(s, tool, func(ctx context.Context, _ *mcp.CallToolRequest, in I) (*mcp.CallToolResult, any, error) {
		ctx, cancel := context.WithTimeout(ctx, 48*time.Second)
		defer cancel()
		out, err := run(ctx, in)
		if err != nil {
			return nil, nil, err
		}
		return nil, out, nil
	})
}
