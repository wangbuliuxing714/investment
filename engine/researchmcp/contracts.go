package main

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"
)

type contract struct {
	Symbol, BaseAsset, QuoteAsset, Status, UnderlyingType, ContractType string
}
type marketList struct {
	Source  sourceInfo
	Codes   []string
	ByStock map[string]string
}
type empty struct{}

func (f *feeds) universe(ctx context.Context) (marketList, error) {
	body, src, err := f.read(ctx, futures+"/fapi/v1/exchangeInfo", false)
	out := marketList{Source: src, ByStock: map[string]string{}}
	if err != nil {
		return out, err
	}
	var reply struct{ Symbols []contract }
	if json.Unmarshal(body, &reply) != nil {
		return out, errors.New("币安公开合约清单解析失败")
	}
	for _, c := range reply.Symbols {
		if !c.tradedEquity() {
			continue
		}
		if c.QuoteAsset != "USDT" || c.Symbol != c.BaseAsset+"USDT" || !futureCode.MatchString(c.Symbol) {
			continue
		}
		out.ByStock[c.BaseAsset] = c.Symbol
		out.Codes = append(out.Codes, c.BaseAsset)
	}
	if len(out.Codes) == 0 {
		return out, errors.New("没有读到币安美股合约，请核对交易状态与来源格式")
	}
	sort.Strings(out.Codes)
	return out, nil
}

func (f *feeds) contracts(ctx context.Context, in empty) (object, error) {
	m, err := f.universe(ctx)
	if err != nil {
		return nil, err
	}
	return object{"data": m.Source, "count": len(m.Codes), "equityAndETF": m.ByStock}, nil
}

func (f *feeds) contractSnapshot(ctx context.Context, in security) (object, error) {
	name := strings.ToUpper(strings.TrimSpace(in.Symbol))
	base := strings.TrimSuffix(name, "USDT")
	if !futureCode.MatchString(base + "USDT") {
		return nil, errors.New("请输入美股代码或股票 USDT 合约名")
	}
	m, err := f.universe(ctx)
	if err != nil {
		return nil, err
	}
	symbol, ok := m.ByStock[base]
	if !ok {
		return nil, errors.New("公开清单中未找到正在交易的该美股合约")
	}
	out := object{"exchange": m.Source, "symbol": symbol, "status": "TRADING", "statusSource": "Binance"}
	failures := map[string]string{}
	parts := map[string]string{
		"funding":              "/fapi/v1/premiumIndex?symbol=",
		"ticker24h":            "/fapi/v1/ticker/24hr?symbol=",
		"book":                 "/fapi/v1/ticker/bookTicker?symbol=",
		"globalAccountRatio5m": "/futures/data/globalLongShortAccountRatio?period=5m&limit=1&symbol=",
	}
	for key, path := range parts {
		item, e := f.tickerPart(ctx, path, symbol)
		if e != nil {
			failures[key] = e.Error()
			continue
		}
		out[key] = item
	}
	if len(failures) > 0 {
		out["missing"] = failures
	}
	if len(failures) == len(parts) {
		return nil, errors.New("币安合约报价暂缺，请勿依据历史值交易")
	}
	return out, nil
}

func (f *feeds) tickerPart(ctx context.Context, path, symbol string) (object, error) {
	body, src, err := f.read(ctx, futures+path+symbol, true)
	if err != nil {
		return nil, err
	}
	var v object
	if strings.HasPrefix(path, "/futures/data/") {
		var history []object
		if json.Unmarshal(body, &history) == nil && len(history) == 1 {
			v = history[0]
		}
	} else if json.Unmarshal(body, &v) != nil {
		return nil, errors.New("行情返回格式异常")
	}
	if v["symbol"] != symbol {
		return nil, errors.New("来源标的缺失或不匹配")
	}
	for _, stamp := range []string{"time", "timestamp", "closeTime"} {
		if ms, ok := v[stamp].(float64); ok && ms > 0 {
			return object{"data": src, "asOf": beijing(int64(ms)), "values": v}, nil
		}
	}
	return nil, errors.New("缺少合约数据时间")
}
func (c contract) tradedEquity() bool {
	return c.Status == "TRADING" && c.UnderlyingType == "EQUITY" && c.ContractType == "TRADIFI_PERPETUAL"
}
