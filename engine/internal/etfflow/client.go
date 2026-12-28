package etfflow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"
)

type Cache interface {
	ETFSnapshot(string) (string, error)
	SaveETFSnapshot(string, string) error
}

type Client struct {
	cache Cache
	http  *http.Client
	locks sync.Map
}

func New(cache Cache) *Client {
	return &Client{cache: cache, http: &http.Client{
		Timeout: 20 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if req.URL.Scheme != "https" || req.URL.Host != via[0].URL.Host || len(via) > 3 {
				return http.ErrUseLastResponse
			}
			return nil
		},
	}}
}

type snapshot struct {
	At   time.Time
	Data series
}

func (c *Client) load(ctx context.Context, s source, r *Result) (series, error) {
	key := s.symbol
	if s.rolling {
		key = s.fund
	}
	lock, _ := c.locks.LoadOrStore(key, &sync.Mutex{})
	mu := lock.(*sync.Mutex)
	mu.Lock()
	defer mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	raw, err := c.cache.ETFSnapshot(key)
	if err != nil {
		return nil, err
	}
	var old snapshot
	valid := json.Unmarshal([]byte(raw), &old) == nil && len(old.Data[s.fund]) > 0
	if valid && time.Since(old.At) < time.Hour {
		r.Cached, r.Fetched = true, old.At
		return old.Data, nil
	}
	data, err := c.fetch(ctx, s)
	if err == nil && valid {
		if s.rolling {
			data[s.fund] = mergeDays(old.Data[s.fund], data[s.fund])
		}
		err = checkCoverage(old.Data[s.fund], data[s.fund])
	}
	if err != nil {
		if !valid || ctx.Err() != nil {
			return nil, err
		}
		r.Cached, r.Fetched = true, old.At
		r.Warning = "刷新失败，使用旧数据：" + err.Error()
		return old.Data, nil
	}
	r.Fetched = time.Now().UTC()
	encoded, err := json.Marshal(snapshot{r.Fetched, data})
	if err != nil {
		return nil, err
	}
	if err = c.cache.SaveETFSnapshot(key, string(encoded)); err != nil {
		r.Warning = "本次数据未能写入本地缓存"
	}
	return data, nil
}

func checkCoverage(old, current []Observation) error {
	if current[0].Date > old[0].Date || current[len(current)-1].Date < old[len(old)-1].Date {
		return errors.New("来源历史范围缩小")
	}
	return nil
}

func (c *Client) fetch(ctx context.Context, s source) (series, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "InvestmentDesk/1.0 (ETF research)")
	req.Header.Set("Accept", "text/html, text/csv;q=0.9")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("ETF 数据源 HTTP %d", resp.StatusCode)
	}
	const maxSize = 8 << 20
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxSize+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxSize {
		return nil, errors.New("ETF 响应超过 8 MiB")
	}
	data, err := s.parse(body)
	if err != nil {
		return nil, err
	}
	if len(data[s.fund]) == 0 {
		return nil, invalid
	}
	if (s.symbol == "BTC" && len(data["IBIT"]) == 0) || (s.symbol == "ETH" && len(data["ETHA"]) == 0) {
		return nil, invalid
	}
	for _, rows := range data {
		for i := 1; i < len(rows); i++ {
			if rows[i-1].Date >= rows[i].Date {
				return nil, errors.New("ETF 日期重复或乱序")
			}
		}
	}
	return data, nil
}
