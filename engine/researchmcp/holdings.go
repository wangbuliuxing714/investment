package main

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"

	"desk/internal/stockflow"
)

type fundPositions struct {
	Symbol      string           `json:"symbol"`
	PriorDate   string           `json:"priorDate,omitempty" jsonschema:"同一基金上一次披露日期 YYYY-MM-DD，和 priorShares 同时提供"`
	PriorShares map[string]int64 `json:"priorShares,omitempty" jsonschema:"上次持股数量，如 NVDA 对应的股数，仅比较两次均出现的股票"`
}

var disclosure = regexp.MustCompile(`(?i)(?:Holdings Updated|Last updated:?) ([A-Z][a-z]{2} [0-9]+, [0-9]{4})`)

func (f *feeds) holdings(ctx context.Context, in fundPositions) (object, error) {
	sym, err := stockflow.Symbol(in.Symbol)
	if err != nil {
		return nil, err
	}
	if err := in.validate(); err != nil {
		return nil, err
	}
	endpoint := "https://stockanalysis.com/etf/" + strings.ToLower(sym) + "/holdings/"
	raw, src, err := f.read(ctx, endpoint, false)
	if err != nil {
		return nil, err
	}
	return in.parse(sym, src, parseTables(raw))
}
func (in fundPositions) validate() error {
	if len(in.PriorShares) > 100 || (in.PriorDate == "") != (len(in.PriorShares) == 0) {
		return errors.New("对比时须同时填上期披露日及至多100只股票的股数")
	}
	for k, v := range in.PriorShares {
		if len(k) > 20 || v < 0 || v > 1e14 {
			return errors.New("核对上期持股代码和股数")
		}
	}
	return nil
}
func (in fundPositions) parse(sym string, src sourceInfo, page tables) (object, error) {
	m := disclosure.FindStringSubmatch(page.text)
	if len(m) != 2 || isoDate(m[1]) == "" || !strings.Contains(page.title, sym) {
		return nil, errors.New("找不到匹配的持仓披露日")
	}
	date := isoDate(m[1])
	if in.PriorDate != "" {
		if _, e := time.Parse(time.DateOnly, in.PriorDate); e != nil || in.PriorDate >= date {
			return nil, errors.New("上期日期必须早于本期披露日 " + date)
		}
	}
	rows, shares := reportedShares(page.rows, in.PriorShares)
	if len(rows) == 0 {
		return nil, errors.New("没有可核实的股票持仓")
	}
	return object{"data": src, "fund": sym, "asOf": date, "priorDate": in.PriorDate, "holdings": rows,
		"shares": shares, "note": "只覆盖公开页面有股数的前列持仓。上期缺失不推断增减。股数变化也可能来自份额申赎或拆股。"}, nil
}
func reportedShares(table [][]string, previous map[string]int64) ([]object, map[string]int64) {
	rows := []object{}
	shares := map[string]int64{}
	valid := false
	for _, r := range table {
		if r == nil {
			valid = false
		}
		if len(r) < 5 {
			continue
		}
		if r[1] == "Symbol" {
			valid = strings.Contains(r[3], "Weight") && r[4] == "Shares"
			continue
		}
		if !valid || len(rows) >= 25 {
			continue
		}
		v, units := holdingRow(r, previous)
		if v == nil {
			continue
		}
		rows = append(rows, v)
		shares[r[1]] = units
	}
	return rows, shares
}
func holdingRow(r []string, previous map[string]int64) (object, int64) {
	if r[1] == "" || r[1] == "-" || !strings.HasSuffix(r[3], "%") {
		return nil, 0
	}
	units, e := amount(r[4])
	weight, werr := amount(r[3])
	if e != nil || werr != nil || units != float64(int64(units)) || units <= 0 {
		return nil, 0
	}
	v := object{"symbol": r[1], "name": r[2], "weightPct": weight, "shares": int64(units)}
	if before, ok := previous[r[1]]; ok {
		v["changeShares"] = int64(units) - before
	}
	return v, int64(units)
}
