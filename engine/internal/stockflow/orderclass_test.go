package stockflow

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

const freshRows = `{"code":0,"data":[
 {"symbol":"NVDA","tradeDate":"2020-12-29","totalBuyAmount":100.87,"totalSellAmount":80.54,
 "largeBuyAmount":73.1,"largeSellAmount":60.2,"closePrice":140},
 {"symbol":"NVDA","tradeDate":"2020-12-28","totalBuyAmount":40,"totalSellAmount":50,"closePrice":138}
 ]}`

func TestSeparatedFlow(t *testing.T) {
	c := New()
	c.http.Transport = roundTrip(func(req *http.Request) (*http.Response, error) {
		body := strings.ReplaceAll(strings.Split(sample, `"page":`)[0]+`"page":{}}}}</script>`, "2026", "2020")
		switch req.URL.String() {
		case sourceURL("NVDA"):
		case orderClassURL + "NVDA?symbol=NVDA&days=60":
			body = freshRows
		default:
			t.Fatal(req.URL)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	r, err := c.Query(context.Background(), Request{"英伟达", 2})
	if err != nil || len(r.Rows) != 2 || r.Rows[0].Date != "2020-12-28" || r.Rows[0].LargeNetUSD != nil {
		t.Fatal(r, err)
	}
	checkOrderValues(t, r.Rows[1])
}

func checkOrderValues(t *testing.T, row Observation) {
	t.Helper()
	if row.LargeNetUSD == nil {
		t.Fatal("missing large orders")
	}
	if row.CloseUSD != 140 || row.NetUSD != 20.33 || *row.LargeNetUSD != 12.90 || row.SmallNetUSD != nil {
		t.Fatal(row)
	}
}

func TestInvalidSeparatedFlow(t *testing.T) {
	for _, pair := range [][2]string{{"NVDA", "MSFT"}, {"100.87", "null"}, {"140", "0"}, {"2020-12-29", "2020-12-28"}} {
		raw := strings.Replace(freshRows, pair[0], pair[1], 1)
		if _, err := parseOrderClasses([]byte(raw), "NVDA"); err == nil {
			t.Fatal(pair)
		}
	}
}
