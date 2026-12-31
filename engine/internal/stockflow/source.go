package stockflow

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"time"
	_ "time/tzdata"

	"golang.org/x/net/html"
)

var invalid = errors.New("美股资金流数据缺失或格式异常")

type amounts struct {
	Buy, Sell, Net *float64
}

type tradeDay struct {
	Date       string
	ClosePrice float64
	amounts
	L, M, S amounts
}

type summary struct {
	Symbol, Name, Market, Currency, Type string
	RegularCloseTimeMs                   int64
	MarketStatus                         string
}

type document struct {
	Props struct {
		PageProps struct {
			Tab, Symbol string
			Summary     summary
			Page        struct{ Flow []tradeDay }
		}
	}
}

func parsePage(body []byte, symbol string, now time.Time) (Result, error) {
	d, err := parseDocument(body)
	if err != nil {
		return Result{}, err
	}
	return d.result(symbol, now)
}

func parseDocument(body []byte) (document, error) {
	tokenizer := html.NewTokenizer(bytes.NewReader(body))
	for {
		switch tokenizer.Next() {
		case html.ErrorToken:
			return document{}, invalid
		case html.StartTagToken:
			if !isPageData(tokenizer.Token()) {
				continue
			}
			if tokenizer.Next() != html.TextToken {
				return document{}, invalid
			}
			var d document
			if json.Unmarshal(tokenizer.Text(), &d) != nil {
				return document{}, invalid
			}
			return d, nil
		}
	}
}

func isPageData(tag html.Token) bool {
	if tag.Data != "script" {
		return false
	}
	for _, field := range tag.Attr {
		if field.Key == "id" && field.Val == "__NEXT_DATA__" {
			return true
		}
	}
	return false
}

func (d document) validate(symbol string) error {
	p := d.Props.PageProps
	if p.Tab != "flows" || p.Symbol != symbol || p.Summary.Symbol != symbol {
		return errors.New("来源未提供该美股的匹配资金流")
	}
	return p.Summary.validate()
}

func (d document) result(symbol string, now time.Time) (Result, error) {
	p := d.Props.PageProps
	if err := d.validate(symbol); err != nil {
		return Result{}, err
	}
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		return Result{}, err
	}
	r := Result{
		Status: "ok", Symbol: symbol, Name: p.Summary.Name, Source: sourceURL(symbol),
		FetchedAt: now.UTC(), Method: method,
	}
	if err := r.readDays(p.Page.Flow, now.In(ny), p.Summary); err != nil {
		return Result{}, err
	}
	return r, nil
}

func (r *Result) readDays(days []tradeDay, eastern time.Time, quote summary) error {
	if len(days) == 0 {
		return invalid
	}
	today := eastern.Format(time.DateOnly)
	start := max(0, len(days)-maxLimit)
	for _, v := range days[start:] {
		_, err := time.Parse(time.DateOnly, v.Date)
		if err != nil || v.Date <= r.SourceThrough || v.Date > today || !v.valid() {
			return invalid
		}
		r.SourceThrough = v.Date
		r.Rows = append(r.Rows, v.observation())
	}
	latest := &r.Rows[len(r.Rows)-1]
	if latest.Date == today {
		latest.Intraday = quote.provisional(eastern)
	}
	if latest.Date < eastern.AddDate(0, 0, -4).Format(time.DateOnly) {
		r.warn("最近一条记录已超过四个自然日，请核对交易日和来源更新情况。")
	}
	return nil
}

func (s summary) validate() error {
	if s.Type != "CS" && s.Type != "ADRC" {
		return errors.New("仅支持美国普通股和存托凭证，不含 ETF")
	}
	if s.Market != "us" || s.Currency != "usd" || s.Name == "" || len(s.Name) > 200 {
		return invalid
	}
	return nil
}

func (s summary) provisional(now time.Time) bool {
	closeAt := time.UnixMilli(s.RegularCloseTimeMs)
	return !strings.EqualFold(s.MarketStatus, "closed") || now.Before(closeAt) || now.Sub(closeAt) >= 24*time.Hour
}

func (a amounts) valid() bool {
	if a.Buy == nil || a.Sell == nil || a.Net == nil {
		return false
	}
	if *a.Buy < 0 || *a.Sell < 0 || *a.Buy > 1e14 || *a.Sell > 1e14 {
		return false
	}
	return math.Abs(*a.Buy-*a.Sell-*a.Net) < 0.02
}

func (a amounts) netUSD() *float64 {
	if !a.valid() {
		return nil
	}
	v := cents(*a.Net)
	return &v
}

func cents(n float64) float64 { return math.Round(n*100) / 100 }

func (v tradeDay) observation() Observation {
	return Observation{
		Date: v.Date, CloseUSD: v.ClosePrice, BuyUSD: cents(*v.Buy), SellUSD: cents(*v.Sell), NetUSD: cents(*v.Net),
		LargeNetUSD: v.L.netUSD(), MediumNetUSD: v.M.netUSD(), SmallNetUSD: v.S.netUSD(),
	}
}
