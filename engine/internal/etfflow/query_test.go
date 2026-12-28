package etfflow

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type memory struct{ raw string }

func (m *memory) ETFSnapshot(string) (string, error)          { return m.raw, nil }
func (m *memory) SaveETFSnapshot(_ string, data string) error { m.raw = data; return nil }

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

const prices = `<table>
<tr><th>Date</th><th>IBIT</th><th>FBTC</th><th>Total</th></tr>
<tr><td>04 Jan 2024</td><td>1.0</td><td>(0.2)</td><td>0.8</td></tr>
<tr><td>05 Jan 2024</td><td>2</td><td>0</td><td>2</td></tr>
<tr><td>08 Jan 2024</td><td>-</td><td>-</td><td>0</td></tr>
<tr><td>09 Jan 2024</td><td>-</td><td>1</td><td>1</td></tr>
</table>`

func TestWindow(t *testing.T) {
	ctx := context.Background()
	cache := &memory{}
	c := New(cache)
	calls := 0
	c.http.Transport = transport(func(r *http.Request) (*http.Response, error) {
		calls++
		code := 200
		if calls > 1 {
			code = 503
		}
		return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(prices))}, nil
	})
	q := Request{Symbol: "btc", End: "2024-01-05"}
	r, err := c.Query(ctx, q)
	if err != nil || len(r.Rows) != 2 || *r.Net != 2800000 || r.Streak != 2 {
		t.Fatal(r, err)
	}
	q.Fund = "fbtc"
	q.End = "2024-01-04"
	r, err = c.Query(ctx, q)
	if err != nil || !r.Cached || calls != 1 || *r.Net != -200000 || r.Streak != -1 {
		t.Fatal(r, err)
	}
	q = Request{Symbol: "BTC", Limit: 1}
	r, err = c.Query(ctx, q)
	if err != nil || !r.More || r.Net != nil || r.Status != "partial" || r.Rows[0].Date != "2024-01-09" {
		t.Fatal(r, err)
	}
	q.Fund = "IBIT"
	r, err = c.Query(ctx, q)
	if err != nil || r.Rows[0].Net != nil || r.Streak != 0 {
		t.Fatal(r, err)
	}
	var old snapshot
	if err = json.Unmarshal([]byte(cache.raw), &old); err != nil {
		t.Fatal(err)
	}
	old.At = time.Now().Add(-2 * time.Hour)
	raw, _ := json.Marshal(old)
	cache.raw = string(raw)
	r, err = c.Query(ctx, q)
	if err != nil || !r.Cached || r.Warning == "" || calls != 2 {
		t.Fatal(r, err)
	}
	cache.raw = ""
	if _, err = c.Query(ctx, q); err == nil {
		t.Fatal("missing source hidden")
	}
}

func TestInvalidRequest(t *testing.T) {
	for _, q := range []Request{
		{Symbol: "AMZN"}, {Symbol: "NVDA", End: "2026-01-01"},
		{Symbol: "ANT", Start: "2026-02-30"}, {Symbol: "BTC", Limit: 121},
		{Symbol: "ETH", Start: "2026-03-01", End: "2026-02-01"},
	} {
		if _, err := New(nil).Query(context.Background(), q); err == nil {
			t.Fatal(q)
		}
	}
	if _, err := cryptoFlows([]byte("<html>unavailable</html>")); err == nil {
		t.Fatal("empty table")
	}
}

func TestEquity(t *testing.T) {
	rows, err := fromNAV("ANTU", []byte(`Date,Name,Ticker,NAV,Prior,Change,Amount,Shares Outstanding (000),Assets
12/24/2026,Fund,ANTU,10,9,1,1,75,750000
12/23/2026,Fund,ANTU,9,9,0,0,70,630000
12/22/2026,Fund,ANTU,18,18,0,0,35,630000`))
	if err != nil || len(rows["ANTU"]) != 2 || *rows["ANTU"][1].Net != 50000 || rows["ANTU"][0].Net != nil {
		t.Fatal(rows, err)
	}
	rows, err = fromFilings("NVDL", []byte(`<title>NVDL</title><canvas data-months='[
 {"month":"2026-01","filed":"2026-03-01","net":-234},
 {"month":"2026-02","filed":"2026-04-01","net":1,"suspect":true}]'></canvas>`))
	if err != nil || *rows["NVDL"][0].Net != -234 || rows["NVDL"][1].Net != nil {
		t.Fatal(rows, err)
	}
}
