package websearch

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

const hits = `Title: 一季报
URL: https://example.org/report
Published: 2026-04-28T01:00:00Z
Highlights:
公司公告。

---

Title: 另一条
URL: https://example.org/call
Published: N/A
Text: 投资者电话会`

func response(raw string) string {
	msg, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": 1, "result": map[string]any{
			"content": []any{map[string]string{"type": "text", "text": raw}},
		},
	})
	return string(msg)
}

func TestSearch(t *testing.T) {
	c := New()
	calls := 0
	c.http.Transport = transport(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.Method != "POST" || req.URL.String() != exaURL || req.Header.Get("Authorization") != "" {
			t.Error("unexpected target or authentication")
		}
		var m struct {
			Params struct {
				Name      string
				Arguments map[string]any
			}
		}
		if err := json.NewDecoder(req.Body).Decode(&m); err != nil {
			t.Fatal(err)
		}
		a := m.Params.Arguments
		if m.Params.Name != "web_search_exa" || a["query"] != "季报" || a["numResults"] != float64(5) || len(a) != 3 {
			t.Fatal("unexpected outbound fields", m)
		}
		s := ": ping\r\n\r\ndata: {\"method\":\"log\"}\r\n\r\nevent: message\r\ndata: " + response(hits)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(s))}, nil
	})
	q := Request{Query: " 季报 "}
	r, err := c.Query(context.Background(), q)
	if err != nil || len(r.Results) != 2 || r.Cached || r.Status != "ok" {
		t.Fatal(r, err)
	}
	if r.Results[0].Published == "" || r.Results[1].Published != "" || r.Results[1].Snippet != "投资者电话会" {
		t.Fatal("bad date or snippet", r)
	}
	q.Query = "季报"
	if got, err := c.Query(context.Background(), q); err != nil || !got.Cached || calls != 1 {
		t.Fatal(got, err)
	}
}

func TestUntrustedSources(t *testing.T) {
	for _, link := range []string{"javascript:alert(1)", "https://localhost", "http://127.0.0.1", "https://a@b.com"} {
		if publicLink(link) {
			t.Fatal(link)
		}
	}
	s := "Title: 无效\nURL: file:///local\n\n---\n\n" + hits + "\n\n---\n\n" + hits
	r, err := parseResults(s, 5)
	if err != nil || len(r.Results) != 2 || r.Status != "partial" {
		t.Fatal(r, err)
	}
	r, err = parseResults(hits, 1)
	if err != nil || len(r.Results) != 1 {
		t.Fatal(r, err)
	}
	r, err = parseResults("No results found for query", 3)
	if err != nil || len(r.Results) != 0 {
		t.Fatal(r, err)
	}
	if _, err = parseResults("unparseable", 5); err == nil {
		t.Fatal("must not turn parse failure into empty results")
	}
	got := excerpt(strings.Repeat("测试", 1200), 700)
	if !utf8.ValidString(got) || utf8.RuneCountInString(got) != 700 {
		t.Fatal("snippet length")
	}
}

func TestBadRequestsStayLocal(t *testing.T) {
	c := New()
	c.http.Transport = transport(func(req *http.Request) (*http.Response, error) {
		t.Fatal("invalid search left the process")
		return nil, nil
	})
	cases := []Request{{" ", 2}, {"a\nb", 1}, {"key", 9}, {"key", -1}, {strings.Repeat("词", 301), 1},
		{"secret=example", 1}, {"Bearer example", 2}}
	for _, q := range cases {
		if _, err := c.Query(context.Background(), q); err == nil {
			t.Fatal(q)
		}
	}
}

func TestRateLimit(t *testing.T) {
	c := New()
	calls := map[string]int{}
	c.http.Transport = transport(func(req *http.Request) (*http.Response, error) {
		calls[req.URL.String()]++
		return &http.Response{StatusCode: 429, Header: http.Header{"Retry-After": {"90"}}, Body: http.NoBody}, nil
	})
	for _, term := range []string{"first", "second"} {
		if _, err := c.Query(context.Background(), Request{Query: term}); !errors.Is(err, errRate) {
			t.Fatal(err)
		}
	}
	if calls[exaURL] != 1 || calls[tinyFishURL] != 1 || time.Until(c.retryAt[exa]) < 88*time.Second {
		t.Fatal(calls, c.retryAt)
	}
	for _, raw := range []string{
		`{"id":1,"result":{"isError":true,"content":[{"type":"text","text":"rate limited"}]}}`,
		`{"id":1,"error":{"code":429}}`,
	} {
		if _, err := decode([]byte(raw)); !errors.Is(err, errRate) {
			t.Fatal(err)
		}
	}
	if s, err := decode([]byte(response(hits))); err != nil || s != hits {
		t.Fatal(err)
	}
	c.retryAt[exa] = time.Now().Add(-time.Second)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if !errors.Is(c.waitTurn(ctx, exa), context.Canceled) {
		t.Fatal("cancelled search was sent")
	}
	c.nextSearch[exa] = time.Now().Add(-time.Second)
	if err := c.waitTurn(context.Background(), exa); err != nil {
		t.Fatal("cooldown did not recover", err)
	}
}

func TestTinyFishOnExaLimit(t *testing.T) {
	c := New()
	c.http.Transport = transport(func(req *http.Request) (*http.Response, error) {
		if req.URL.String() == exaURL {
			return &http.Response{StatusCode: 429, Body: http.NoBody}, nil
		}
		if req.URL.String() != tinyFishURL || req.Header.Get("X-TinyFish-Access-Mode") != "keyless" {
			t.Fatal("wrong fallback", req.URL)
		}
		payload := response(`{"results":[{"title":"来源","url":"https://example.org","snippet":"公开信息"}]}`)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(payload))}, nil
	})
	r, err := c.Query(context.Background(), Request{Query: "test"})
	if err != nil || r.Source != tinyFish || len(r.Results) != 1 || r.Results[0].Snippet != "公开信息" {
		t.Fatal(r, err)
	}
}
