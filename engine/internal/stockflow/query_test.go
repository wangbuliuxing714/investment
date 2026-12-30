package stockflow

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const sample = `<script id="__NEXT_DATA__" type="application/json">{"props":{"pageProps":{
 "symbol":"NVDA","tab":"flows","summary":{"type":"CS","symbol":"NVDA","name":"NVIDIA",
 "market":"us","currency":"usd","marketStatus":"open"},
 "page":{"flow":[
 {"date":"2026-12-28","buy":11,"sell":12,"net":-1},
 {"date":"2026-12-29","buy":23,"sell":21,"net":2,
 "L":{"buy":4,"sell":0,"net":4},"M":{"buy":11,"sell":10,"net":1},"S":{"buy":8,"sell":11,"net":-3}}
 ]}}}}</script>`

func TestParsedWindow(t *testing.T) {
	now := time.Date(2026, 12, 29, 17, 0, 0, 0, time.UTC)
	r, err := parsePage([]byte(sample), "NVDA", now)
	if err != nil {
		t.Fatal(err)
	}
	full := r.window(2)
	if full.Status != "partial" || len(full.Rows) != 2 || *full.WindowNetUSD != 1 {
		t.Fatal(full)
	}
	if full.Rows[0].LargeNetUSD != nil || *full.Rows[1].LargeNetUSD != 4 {
		t.Fatal(full.Rows)
	}
	*full.Rows[1].LargeNetUSD = -99
	if *r.Rows[1].LargeNetUSD != 4 {
		t.Fatal("request modified cached record")
	}
	last := r.window(1)
	if !last.Rows[0].Intraday || *last.WindowNetUSD != 2 || last.SourceThrough != "2026-12-29" {
		t.Fatal(last)
	}
	r, err = parsePage([]byte(sample), "NVDA", now.Add(24*time.Hour))
	if err != nil || r.window(1).Status != "ok" || r.Rows[1].Intraday {
		t.Fatal(err, r)
	}
	if r.window(3).Status != "partial" {
		t.Fatal("insufficient sample")
	}
	r, err = parsePage([]byte(sample), "NVDA", now.Add(7*24*time.Hour))
	if err != nil || r.Status != "partial" {
		t.Fatal(err, r)
	}
}

func TestRejectMismatchedFlow(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	for _, tc := range [][2]string{
		{"NVDA", "TSLA"}, {"usd", "eur"}, {"CS", "ETF"}, {"2026-12-28", "2026-12-29"},
		{"2026-12-29", "2027-12-29"}, {`"buy":23`, `"buy":null`}, {`"net":-1`, `"net":1`},
		{"__NEXT_DATA__", "OTHER"}, {"flows", "other"},
	} {
		bad := strings.Replace(sample, tc[0], tc[1], 1)
		if _, err := parsePage([]byte(bad), "NVDA", now); err == nil {
			t.Fatal(tc)
		}
	}
}

func TestNamesAndLimits(t *testing.T) {
	for key, symbol := range map[string]string{
		"Claude": "ANT", "海力士": "SKHY", "美光": "MU", "特斯拉": "TSLA", "英伟达": "NVDA",
		"闪迪": "SNDK", " aapl ": "AAPL",
	} {
		q := Request{Symbol: key}
		if q.normalize() != nil || q.Symbol != symbol || q.Limit != 20 {
			t.Fatal(key, q)
		}
	}
	for _, q := range []Request{{"TSLA", -1}, {"NVDA", 61}, {"", 1}, {"000660.KS", 2}, {"../test", 1}} {
		if q.normalize() == nil {
			t.Fatal(q)
		}
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestCoalescedReads(t *testing.T) {
	c := New()
	var calls atomic.Int32
	c.http.Transport = roundTrip(func(req *http.Request) (*http.Response, error) {
		calls.Add(1)
		if req.URL.String() != sourceURL("NVDA") || req.Method != http.MethodGet {
			t.Error(req.URL)
		}
		body := strings.ReplaceAll(sample, "2026", "2020")
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	var wg sync.WaitGroup
	for i := range 40 {
		limit := 1 + i%2
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, err := c.Query(context.Background(), Request{"英伟达", limit})
			if err != nil || len(r.Rows) != limit {
				t.Error(err, r)
			}
		}()
	}
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatal(calls.Load())
	}
}

func TestBoundedFailure(t *testing.T) {
	c := New()
	calls := 0
	c.http.Transport = roundTrip(func(*http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: 503, Body: io.NopCloser(strings.NewReader(""))}, nil
	})
	for range 2 {
		_, err := c.Query(context.Background(), Request{"TSLA", 1})
		if err == nil || !strings.Contains(err.Error(), "503") {
			t.Fatal(err)
		}
	}
	if calls != 2 {
		t.Fatal(calls)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.Query(ctx, Request{"MU", 1}); err != context.Canceled {
		t.Fatal(err)
	}
}
