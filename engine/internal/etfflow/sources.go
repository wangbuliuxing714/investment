package etfflow

import "fmt"

type equity struct {
	symbol, fund, provider string
	aliases                []string
}

var equities = []equity{
	{"ANT", "ANTU", "nav", []string{"ANTHROPIC", "CLAUDE"}},
	{"SKHY", "SKHU", "nav", []string{"海力士", "SK海力士", "SK 海力士", "SK HYNIX", "SKHYNIX", "HYNIX", "000660", "000660.KS"}},
	{"MU", "MULL", "sec", []string{"美光", "美光科技", "MICRON"}},
	{"SNDK", "SNDU", "sec", []string{"闪迪", "SANDISK"}},
	{"TSLA", "TSLL", "daily", []string{"特斯拉", "TESLA"}},
	{"NVDA", "NVDL", "sec", []string{"英伟达", "NVIDIA"}},
	{"NVDA", "NVDU", "daily", []string{"英伟达", "NVIDIA"}},
}

func equitySource(key, fund string) (source, error) {
	for _, e := range equities {
		if fund != "" && fund != e.fund {
			continue
		}
		if e.matches(key) {
			return e.source(), nil
		}
	}
	return source{}, fmt.Errorf("不支持此组合，可查 BTC、ETH、ANT、SKHY、MU、SNDK、TSLA、NVDA")
}

func (e equity) matches(key string) bool {
	if key == e.symbol || key == e.fund {
		return true
	}
	for _, alias := range e.aliases {
		if key == alias {
			return true
		}
	}
	return false
}

func (e equity) source() source {
	s := source{symbol: e.symbol, fund: e.fund}
	switch e.provider {
	case "nav":
		s.url = "https://accounts.profunds.com/etfdata/ByFund/" + e.fund + "-historical_nav.csv"
		s.method = "ProShares 杠杆 ETF，份额日增量乘当日净值估算。非股票资金流。"
		s.parse = func(body []byte) (series, error) { return fromNAV(e.fund, body) }
	case "sec":
		s.monthly = true
		s.url = "https://www.frenzycap.com/quote/" + e.fund + "/flows"
		s.method = "Frenzy Capital 汇总 SEC 披露的月度申赎，filed 为披露日。非当日或股票资金流。"
		s.parse = func(body []byte) (series, error) { return fromFilings(e.fund, body) }
	case "daily":
		s.rolling = true
		s.url = "https://www.privatewealthdaily.com/etf/" + e.fund + "?r=1m"
		s.method = "Private Wealth Daily 近一月 ETF 净流量，图表金额已取整，非股票资金流。"
		s.parse = func(body []byte) (series, error) { return dailyChart(e.fund, body) }
	}
	return s
}
