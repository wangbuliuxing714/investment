package main

import (
	"context"
	"errors"
	"regexp"
	"strings"

	"desk/internal/stockflow"
)

type optionTotals struct {
	CallVolume, PutVolume, CallOI, PutOI int64
	Strikes, Incomplete                  int
}

var expiryDate = regexp.MustCompile(`([A-Z][a-z]{2} [0-9]+, [0-9]{4}) [0-9]+ DTE`)

func (f *feeds) options(ctx context.Context, in security) (object, error) {
	sym, err := stockflow.Symbol(in.Symbol)
	if err != nil {
		return nil, err
	}
	const base = "https://optioncharts.io/"
	raw, src, err := f.read(ctx, base+"option-chain/"+sym, false)
	if err != nil {
		return nil, err
	}
	page := parseTables(raw)
	expiry := expiryDate.FindStringSubmatch(page.text)
	if len(expiry) < 2 || isoDate(expiry[1]) == "" || !strings.Contains(page.title, "("+sym+")") {
		return nil, errors.New("未匹配到默认期权链的标的和到期日")
	}
	date := isoDate(expiry[1])
	v := optionCounts(page.rows)
	if v.Strikes == 0 {
		return nil, errors.New("无法核实期权成交量")
	}
	out := object{"data": src, "symbol": sym, "expiry": date, "counts": v,
		"note": "仅汇总来源默认到期日的可见完整行，报价延迟。预期波幅来自同到期日页面，不预测涨跌。"}
	if v.CallVolume > 0 {
		out["volumePutCall"] = round(float64(v.PutVolume)/float64(v.CallVolume), 4)
	}
	if v.CallOI > 0 {
		out["oiPutCall"] = round(float64(v.PutOI)/float64(v.CallOI), 4)
	}
	return f.withMove(ctx, out, sym, date), nil
}
func (f *feeds) withMove(ctx context.Context, out object, sym, date string) object {
	raw, meta, e := f.read(ctx, "https://optioncharts.io/expected-move/"+sym, false)
	if e == nil {
		move := parseTables(raw)
		if strings.Contains(move.title, sym) {
			if val := readMove(move.rows, date); val != nil {
				out["impliedMove"] = val
				out["moveSource"] = meta
				return out
			}
		}
	}
	out["warning"] = "没有可匹配的同日预期波幅"
	return out
}

func readMove(rows [][]string, date string) object {
	for _, r := range rows {
		if len(r) != 6 {
			continue
		}
		m := expiryDate.FindStringSubmatch(r[0])
		if len(m) != 2 || isoDate(m[1]) != date {
			continue
		}
		usd, a := amount(r[1])
		pct, b := amount(r[2])
		low, c := amount(r[3])
		high, d := amount(r[4])
		if a == nil && b == nil && c == nil && d == nil && high > low {
			return object{"usd": usd, "pct": pct, "low": low, "high": high, "iv": r[5]}
		}
	}
	return nil
}

func optionCounts(rows [][]string) optionTotals {
	var v optionTotals
	enabled := false
	for _, r := range rows {
		if r == nil {
			enabled = false
		}
		if len(r) != 13 {
			continue
		}
		if r[6] == "Strike" {
			enabled = optionHeader(r)
			continue
		}
		if !enabled {
			continue
		}
		if _, err := amount(r[6]); err != nil {
			continue
		}
		values, ok := optionRow(r)
		if !ok {
			v.Incomplete++
			continue
		}
		v.Strikes++
		v.CallOI += values[0]
		v.CallVolume += values[1]
		v.PutVolume += values[2]
		v.PutOI += values[3]
	}
	return v
}
func optionHeader(row []string) bool {
	return row[3] == "Volume" && row[9] == "Volume" && row[2] == "Open Interest" && row[10] == "Open Interest"
}
func optionRow(row []string) ([4]int64, bool) {
	var values [4]int64
	for i, j := range []int{2, 3, 9, 10} {
		n, e := amount(row[j])
		if e != nil || n > 1e10 || float64(int64(n)) != n {
			return values, false
		}
		values[i] = int64(n)
	}
	return values, true
}
