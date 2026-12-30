// Package websearch searches public pages. It never follows links from the results.
package websearch

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"desk/internal/researchcache"
)

type Request struct {
	Query      string `json:"query"`
	NumResults int    `json:"numResults"`
}

type Hit struct {
	Title     string `json:"title"`
	URL       string `json:"url"`
	Published string `json:"publishedAt,omitempty"`
	Snippet   string `json:"snippet"`
}

type Result struct {
	Status    string    `json:"status"`
	Source    string    `json:"source"`
	FetchedAt time.Time `json:"fetchedAt"`
	Cached    bool      `json:"cached"`
	Results   []Hit     `json:"results"`
	Warning   string    `json:"warning,omitempty"`
}

const (
	cacheSize  = 32
	lifetime   = 2 * time.Minute
	maxResults = 8
	exa        = "Exa"
	tinyFish   = "TinyFish"
)

type Client struct {
	http       *http.Client
	mu         sync.Mutex
	cache      *researchcache.Cache[Request, Result]
	retryAt    map[string]time.Time
	nextSearch map[string]time.Time
}

func New() *Client {
	return &Client{
		http: &http.Client{
			Timeout:       12 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		cache:      researchcache.New[Request, Result](cacheSize, lifetime),
		retryAt:    make(map[string]time.Time),
		nextSearch: make(map[string]time.Time),
	}
}

// Reject common pasted secrets before sending the query to the external service.
var sensitive = regexp.MustCompile(`(?i)(bearer\s+\S+|(?:api.?key|secret|token|password|密码|密钥)` +
	`\s*[:=：]\s*\S+|[a-z0-9_-]{32,}|-----BEGIN .*PRIVATE KEY)`)

func (q *Request) normalize() error {
	q.Query = strings.TrimSpace(q.Query)
	if q.Query == "" || utf8.RuneCountInString(q.Query) > 300 || strings.ContainsAny(q.Query, "\r\n\x00") {
		return errors.New("请输入 1–300 个字的单行公开搜索词")
	}
	if sensitive.MatchString(q.Query) {
		return errors.New("搜索词疑似包含凭据，请改用公开关键词")
	}
	if q.NumResults == 0 {
		q.NumResults = 5
	}
	if q.NumResults < 1 || q.NumResults > maxResults {
		return errors.New("numResults 应为 1–8")
	}
	return nil
}

func (c *Client) Query(ctx context.Context, q Request) (Result, error) {
	if err := q.normalize(); err != nil {
		return Result{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	r, cached, err := c.cache.Get(ctx, q, c.fetch)
	r.Cached = cached
	return r, err
}

func (c *Client) fetch(ctx context.Context, q Request) (Result, error) {
	var last error
	for _, provider := range []string{exa, tinyFish} {
		if err := c.waitTurn(ctx, provider); err != nil {
			if ctx.Err() != nil {
				return Result{}, ctx.Err()
			}
			last = err
			continue
		}
		result, err := c.search(ctx, q, provider)
		if err == nil {
			return result, nil
		}
		if ctx.Err() != nil {
			return Result{}, ctx.Err()
		}
		last = err
	}
	return Result{}, last
}

// Space distinct outbound searches without blocking cached hits or other providers.
func (c *Client) waitTurn(ctx context.Context, provider string) error {
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		c.mu.Lock()
		now := time.Now()
		if now.Before(c.retryAt[provider]) {
			c.mu.Unlock()
			return errRate
		}
		delay := c.nextSearch[provider].Sub(now)
		if delay <= 0 {
			c.nextSearch[provider] = now.Add(time.Second)
			c.mu.Unlock()
			return nil
		}
		c.mu.Unlock()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
		}
	}
}
