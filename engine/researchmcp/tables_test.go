package main

import (
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestSessionTimesAreIndependent(t *testing.T) {
	closePrice, after, overnight := 495.14, 494.75, 493.0
	q := stockSummary{
		Price: &after, TodayClose: &closePrice, AfterHoursPrice: &after, OvernightPrice: &overnight,
		LastAfterHoursUpdateAtMs: time.Now().Add(-time.Hour).UnixMilli(),
		LastOvernightUpdateAtMs:  time.Now().UnixMilli(), UpdatedAtMs: time.Now().UnixMilli(),
	}
	out := q.display(sourceInfo{})
	if out["regular"].(object)["asOf"] != "" || out["regular"].(object)["warning"] == nil {
		t.Fatal("source update time must not replace missing trade time")
	}
	if out["afterHours"].(object)["olderThan15Min"] != true || out["overnight"].(object)["olderThan15Min"] != false {
		t.Fatal(out)
	}
	if *out["overnight"].(object)["price"].(*float64) != overnight {
		t.Fatal("summary price should not override overnight quote")
	}
}

func TestExtractRatingsAndHoldings(t *testing.T) {
	b := []byte(`<title>APP - AppLovin</title><script>ignore()</script>
 <tr><td>Date</td><td>Action</td><td>Analyst</td><td>Rating</td><td>Price Target Change</td></tr>
 <tr><td>Dec 02, 2026</td><td>Update</td><td>J <b>Jefferies</b></td>
 <td>Buy</td><td>$420 → $520</td></tr>`)
	page := parseTables(b)
	calls := ratingTable(page.rows)
	if strings.Contains(page.text, "ignore") || len(calls) != 1 ||
		calls[0].Firm != "Jefferies" || calls[0].TargetUSD != 520 {
		t.Fatal(page, calls)
	}
	table := [][]string{{"No.", "Symbol", "Name", "Weight %", "Shares"},
		{"1", "APP", "AppLovin", "3.25%", "1,501"}, {"2", "IBM", "IBM", "3%", "50"}}
	rows, m := reportedShares(table, map[string]int64{"APP": 1500})
	if m["APP"] != 1501 || rows[0]["changeShares"] != int64(1) || rows[1]["changeShares"] != nil {
		t.Fatal(rows)
	}
}

func TestOptionTotals(t *testing.T) {
	rows := [][]string{
		{"", "", "Open Interest", "Volume", "", "", "Strike", "", "", "Volume", "Open Interest", "", ""},
		{"", "", "200", "100", "", "", "500", "", "", "30", "45", "", ""},
		{"", "", "200", "-", "", "", "505", "", "", "20", "50", "", ""},
	}
	v := optionCounts(rows)
	if v.Incomplete != 1 || v.PutOI != 45 || v.CallVolume != 100 || v.PutVolume != 30 {
		t.Fatal(v)
	}
	move := [][]string{{"Dec 31, 2026 0 DTE", "±$9.12", "±1.84%", "$485.19", "$503.43", "49.87%"}}
	if readMove(move, "2026-12-30") != nil || readMove(move, "2026-12-31")["usd"] != 9.12 {
		t.Fatal(move)
	}
}

type transport func(*http.Request) (*http.Response, error)

func TestTableBoundaries(t *testing.T) {
	b := []byte(`<table><tr><th>No.</th><th>Symbol</th><th>Name</th><th>Weight %</th><th>Shares</th></tr>
	<tr><td>1</td><td>APP</td><td>AppLovin</td><td>2.2%</td><td>123</td></tr></table>
	<table><tr><td>1</td><td>AAA</td><td>Other</td><td>2.2%</td><td>123</td></tr></table>`)
	rows, shares := reportedShares(parseTables(b).rows, nil)
	if len(rows) != 1 || shares["APP"] != 123 || shares["AAA"] != 0 {
		t.Fatal(rows)
	}
}

func (fn transport) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }
func TestInvalidDataAndRedirect(t *testing.T) {
	f := newFeeds()
	var count atomic.Int32
	f.client.Transport = transport(func(req *http.Request) (*http.Response, error) {
		if req.Method != "GET" || req.URL.Host != "fapi.coinglass.com" {
			t.Fatal(req.URL)
		}
		count.Add(1)
		if strings.Contains(req.URL.Path, "NVDA") {
			return &http.Response{StatusCode: 301, Body: http.NoBody,
				Header: http.Header{"Location": {"https://example.org/"}}}, nil
		}
		b := `{"code":0,"data":{"symbol":"DIFF","price":100,"currency":"usd","market":"us"}}`
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(b))}, nil
	})
	for _, sym := range []string{"APP", "APP", "NVDA"} {
		if _, err := f.quote(t.Context(), security{sym}); err == nil {
			t.Fatal(sym)
		}
	}
	if count.Load() != 2 {
		t.Fatal(count.Load())
	}
}
