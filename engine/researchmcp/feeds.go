package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"desk/internal/researchcache"
)

const cg = "https://fapi.coinglass.com/stocks/api/v2/us-stocks/"
const futures = "https://fapi.binance.com"

type sourceInfo struct {
	Source  string    `json:"source"`
	Fetched time.Time `json:"fetchedAt"`
	Cached  bool      `json:"cached"`
}
type snapshot struct {
	data []byte
	at   time.Time
}
type feeds struct {
	client     *http.Client
	live, slow *researchcache.Cache[string, snapshot]
}

func newFeeds() *feeds {
	return &feeds{
		client: &http.Client{Timeout: 9 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}},
		live: researchcache.New[string, snapshot](32, 10*time.Second),
		slow: researchcache.New[string, snapshot](24, 5*time.Minute),
	}
}

func (f *feeds) fetch(ctx context.Context, endpoint string) (snapshot, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return snapshot{}, err
	}
	req.Header.Set("User-Agent", "InvestmentDesk/1.0 (stock research)")
	res, err := f.client.Do(req)
	if err != nil {
		return snapshot{}, fmt.Errorf("公开来源 %s 连接失败或超时", req.Host)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return snapshot{}, fmt.Errorf("%s HTTP %d", req.Host, res.StatusCode)
	}
	const capBytes = 5 << 20
	raw, err := io.ReadAll(io.LimitReader(res.Body, capBytes+1))
	if err != nil || len(raw) == 0 || len(raw) > capBytes {
		return snapshot{}, errors.New("来源为空或过大")
	}
	return snapshot{data: raw, at: time.Now().UTC()}, nil
}

func (f *feeds) read(ctx context.Context, endpoint string, live bool) ([]byte, sourceInfo, error) {
	c := f.slow
	if live {
		c = f.live
	}
	raw, hit, err := c.Get(ctx, endpoint, f.fetch)
	return raw.data, sourceInfo{Source: endpoint, Fetched: raw.at, Cached: hit}, err
}

type object = map[string]any

func cgData[T any](ctx context.Context, f *feeds, path string, live bool) (T, sourceInfo, error) {
	raw, src, err := f.read(ctx, cg+path, live)
	var result struct {
		Code *int
		Data T
	}
	if err != nil {
		return result.Data, src, err
	}
	if json.Unmarshal(raw, &result) != nil || result.Code == nil || *result.Code != 0 {
		return result.Data, src, errors.New("CoinGlass 数据缺失或返回格式变化")
	}
	return result.Data, src, nil
}

func beijing(ms int64) string {
	if ms <= 0 {
		return ""
	}
	return time.UnixMilli(ms).In(time.FixedZone("CST", 8*3600)).Format(time.RFC3339)
}
