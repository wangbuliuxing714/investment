package main

import (
	"context"
	"desk/internal/stockflow"
	"encoding/json"
	"errors"
	"time"
)

var eastern = func() *time.Location {
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		panic(err)
	}
	return loc
}()

type dayBar struct {
	Date                   string
	Open, High, Low, Close float64
	Volume                 *int64
}
type dailyData struct {
	Info   sourceInfo
	Bars   []dayBar
	Symbol string
	Splits []string
}
type dailyQuotes struct {
	Open, High, Low, Close []*float64
	Volume                 []*int64
}

func (q dailyQuotes) aligned(n int) bool {
	return len(q.Open) == n && len(q.High) == n && len(q.Low) == n && len(q.Close) == n && len(q.Volume) == n
}

func (q dailyQuotes) day(i int, date string) (dayBar, error) {
	if q.Open[i] == nil || q.High[i] == nil || q.Low[i] == nil || q.Close[i] == nil {
		return dayBar{}, errors.New("日线有缺口")
	}
	b := dayBar{date, *q.Open[i], *q.High[i], *q.Low[i], *q.Close[i], q.Volume[i]}
	if b.Low <= 0 || b.High < max(b.Open, b.Close) || b.Low > min(b.Open, b.Close) {
		return dayBar{}, errors.New("日线价格异常")
	}
	return b, nil
}

type chartReply struct {
	Meta       struct{ Symbol, Currency, ExchangeTimezoneName string }
	Timestamp  []int64
	Indicators struct {
		Quote []dailyQuotes
	}
	Events struct {
		Splits map[string]struct{ Date int64 }
	}
}

func (f *feeds) chart(ctx context.Context, name string) (dailyData, error) {
	sym, err := stockflow.Symbol(name)
	if err != nil {
		return dailyData{}, err
	}
	endpoint := "https://query1.finance.yahoo.com/v8/finance/chart/" + sym + "?range=5y&interval=1d&events=splits"
	body, src, err := f.read(ctx, endpoint, false)
	if err != nil {
		return dailyData{}, err
	}
	var v struct{ Chart struct{ Result []chartReply } }
	if json.Unmarshal(body, &v) != nil || len(v.Chart.Result) != 1 {
		return dailyData{}, errors.New("无法解析历史价格")
	}
	out := dailyData{Info: src, Symbol: sym}
	err = out.decode(v.Chart.Result[0], src.Fetched.In(eastern))
	if err != nil {
		return dailyData{}, err
	}
	return out, nil
}

func (d *dailyData) decode(r chartReply, now time.Time) error {
	if r.Meta.Symbol != d.Symbol || r.Meta.Currency != "USD" || r.Meta.ExchangeTimezoneName != "America/New_York" {
		return errors.New("代码、币种或交易所时区不一致")
	}
	n := len(r.Timestamp)
	if n < 1 || n > 1500 || len(r.Indicators.Quote) != 1 {
		return errors.New("交易日样本数量异常")
	}
	q := r.Indicators.Quote[0]
	if !q.aligned(n) {
		return errors.New("日线不完整")
	}
	return d.closedDays(r, now)
}

func (d *dailyData) closedDays(r chartReply, now time.Time) error {
	q := r.Indicators.Quote[0]
	last := ""
	for i, t := range r.Timestamp {
		date := time.Unix(t, 0).In(eastern).Format(time.DateOnly)
		if date == now.Format(time.DateOnly) && now.Hour() < 16 {
			continue
		}
		if date <= last || date > now.Format(time.DateOnly) {
			return errors.New("日线日期异常")
		}
		bar, err := q.day(i, date)
		if err != nil {
			return err
		}
		d.Bars = append(d.Bars, bar)
		last = date
	}
	for _, v := range r.Events.Splits {
		d.Splits = append(d.Splits, time.Unix(v.Date, 0).In(eastern).Format(time.DateOnly))
	}
	if last == "" {
		return errors.New("没有已完成的日线")
	}
	return nil
}

func (f *feeds) history(ctx context.Context, in stockRequest) (dailyData, error) {
	if in.Limit == 0 {
		in.Limit = 20
	}
	if in.Limit < 1 || in.Limit > 250 {
		return dailyData{}, errors.New("limit 仅支持1–250")
	}
	d, err := f.chart(ctx, in.Symbol)
	d.Bars = d.Bars[max(0, len(d.Bars)-in.Limit):]
	return d, err
}
