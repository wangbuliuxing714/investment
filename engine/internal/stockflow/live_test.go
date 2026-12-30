//go:build stocklive

package stockflow

import (
	"context"
	"strings"
	"testing"
)

func TestStockFlowLive(t *testing.T) {
	c := New()
	for symbol, name := range map[string]string{
		"NVDA": "nvidia", "MU": "micron", "SKHY": "sk hynix",
		"ANT": "anthropic", "SNDK": "sandisk", "TSLA": "tesla",
	} {
		t.Run(symbol, func(t *testing.T) {
			r, err := c.Query(context.Background(), Request{Symbol: symbol, Limit: 5})
			if err != nil {
				t.Fatal(err)
			}
			if r.Symbol != symbol || !strings.Contains(strings.ToLower(r.Name), name) || len(r.Rows) == 0 {
				t.Fatal(r)
			}
			latest := r.Rows[len(r.Rows)-1]
			t.Log(r.Symbol, r.Name, r.SourceThrough, latest.BuyUSD, latest.SellUSD, latest.NetUSD, r.Status, r.Warning)
			cached, err := c.Query(context.Background(), Request{Symbol: symbol, Limit: 1})
			if err != nil || !cached.Cached || cached.Rows[0].Date != latest.Date {
				t.Fatal(err, cached)
			}
		})
	}
}
