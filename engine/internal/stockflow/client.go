package stockflow

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"desk/internal/researchcache"
)

const (
	ttl     = 5 * time.Minute
	maxKeys = 64
	maxBody = 2 << 20
)

type Client struct {
	http  *http.Client
	cache *researchcache.Cache[string, Result]
}

func New() *Client {
	return &Client{
		http: &http.Client{
			Timeout:       8 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		cache: researchcache.New[string, Result](maxKeys, ttl),
	}
}

func (c *Client) Query(ctx context.Context, q Request) (Result, error) {
	if err := q.normalize(); err != nil {
		return Result{}, err
	}
	result, cached, err := c.cache.Get(ctx, q.Symbol, c.fetch)
	if err != nil {
		return Result{}, err
	}
	result.Cached = cached
	return result.window(q.Limit), nil
}

func sourceURL(symbol string) string {
	return "https://www.coinglass.com/stocks/" + symbol + "/flows"
}

func (c *Client) fetch(ctx context.Context, symbol string) (Result, error) {
	body, err := c.readPage(ctx, symbol)
	if err != nil {
		return Result{}, err
	}
	d, err := parseDocument(body)
	if err != nil {
		return Result{}, err
	}
	// Some editions render the summary only and load daily rows separately.
	if len(d.Props.PageProps.Page.Flow) == 0 {
		if err := d.validate(symbol); err != nil {
			return Result{}, err
		}
		d.Props.PageProps.Page.Flow, err = c.orderClasses(ctx, symbol)
		if err != nil {
			return Result{}, err
		}
	}
	return d.result(symbol, time.Now())
}

func (c *Client) readPage(ctx context.Context, symbol string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, sourceURL(symbol), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "InvestmentDesk/1.0 (stock research)")
	req.Header.Set("Accept", "text/html")
	body, status, err := c.read(req)
	if status == 502 || status == 503 || status == 504 {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(350 * time.Millisecond):
		}
		body, _, err = c.read(req)
	}
	return body, err
}

func (c *Client) read(req *http.Request) ([]byte, int, error) {
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, resp.StatusCode, fmt.Errorf("CoinGlass 美股资金流暂不可用，HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return nil, 0, err
	}
	if len(body) > maxBody {
		return nil, 0, errors.New("资金流页面超过大小限制")
	}
	return body, resp.StatusCode, nil
}
