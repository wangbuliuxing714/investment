package etfflow

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/html"
)

var invalid = errors.New("基金数据格式或日期异常")

func positive(raw string) (float64, error) {
	n, err := strconv.ParseFloat(raw, 64)
	if err != nil || n <= 0 || math.IsNaN(n) || math.IsInf(n, 0) {
		return 0, invalid
	}
	return n, nil
}

func navRow(fund string, fields []string) (Observation, error) {
	var v Observation
	if len(fields) != 9 || fields[2] != fund {
		return v, invalid
	}
	d, err := time.Parse("01/02/2006", fields[0])
	if err != nil {
		return v, invalid
	}
	price, err := positive(fields[3])
	if err != nil {
		return v, err
	}
	shares, err := positive(fields[7])
	if err != nil {
		return v, err
	}
	assets, err := positive(fields[8])
	shares *= 1000
	if err != nil || math.Abs(shares*price/assets-1) > 0.02 {
		return v, invalid
	}
	return Observation{Date: d.Format(time.DateOnly), NAV: &price, Shares: &shares, Assets: &assets}, nil
}

func fromNAV(fund string, body []byte) (series, error) {
	csvRows, err := csv.NewReader(bytes.NewReader(body)).ReadAll()
	if err != nil || len(csvRows) < 3 || len(csvRows[0]) != 9 || csvRows[0][7] != "Shares Outstanding (000)" {
		return nil, invalid
	}
	rows := make([]Observation, 0, len(csvRows)-1)
	for _, fields := range csvRows[1:] {
		v, err := navRow(fund, fields)
		if err != nil {
			return nil, err
		}
		rows = append(rows, v)
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Date < rows[j].Date })
	for i := 1; i < len(rows); i++ {
		prev, v := rows[i-1], &rows[i]
		a, _ := time.Parse(time.DateOnly, prev.Date)
		b, _ := time.Parse(time.DateOnly, v.Date)
		ratio := *v.NAV / *prev.NAV
		// Long gaps or possible splits cannot reliably be interpreted as subscriptions.
		if b.Sub(a) > 4*24*time.Hour || ratio < 0.6 || ratio > 1.7 {
			continue
		}
		net := math.Round((*v.Shares-*prev.Shares)**v.NAV*100) / 100
		v.Net = &net
	}
	return series{fund: rows[1:]}, nil
}

type filing struct {
	Month       string
	Filed       string
	Net         *float64
	Sales       *float64
	Redemptions *float64
	Assets      *float64 `json:"net_assets"`
	Suspect     bool
}

func fromFilings(fund string, body []byte) (series, error) {
	doc, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	if !fundTitle(doc, fund) {
		return nil, invalid
	}
	for node := range doc.Descendants() {
		if node.Data != "canvas" {
			continue
		}
		for _, a := range node.Attr {
			if a.Key == "data-months" {
				return monthly(fund, a.Val)
			}
		}
	}
	return nil, invalid
}

func monthly(fund, raw string) (series, error) {
	var records []filing
	if json.Unmarshal([]byte(strings.TrimSpace(raw)), &records) != nil || len(records) == 0 {
		return nil, invalid
	}
	rows := make([]Observation, 0, len(records))
	for _, item := range records {
		if _, err := time.Parse("2006-01", item.Month); err != nil {
			return nil, invalid
		}
		if _, err := time.Parse(time.DateOnly, item.Filed); err != nil {
			return nil, invalid
		}
		v := Observation{Date: item.Month, Filed: item.Filed}
		if !item.Suspect {
			v.Net = item.Net
			v.Sales = item.Sales
			v.Redemptions = item.Redemptions
			v.Assets = item.Assets
		}
		rows = append(rows, v)
	}
	return series{fund: rows}, nil
}

func fundTitle(doc *html.Node, fund string) bool {
	for n := range doc.Descendants() {
		if n.Data == "title" {
			fields := strings.Fields(text(n))
			return len(fields) > 0 && fields[0] == fund
		}
	}
	return false
}
