package websearch

import (
	"encoding/json"
	"net"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"
)

var separator = regexp.MustCompile(`\n\s*---\s*\n`)

func parseTinyFish(content string, limit int) (Result, error) {
	var payload struct{ Results []Hit }
	if json.Unmarshal([]byte(content), &payload) != nil || payload.Results == nil {
		return Result{}, errResponse
	}
	return collect(tinyFish, payload.Results, limit)
}

func parseResults(content string, limit int) (Result, error) {
	text := strings.TrimSpace(strings.ReplaceAll(content, "\r\n", "\n"))
	if strings.HasPrefix(strings.ToLower(text), "no results found") {
		return collect(exa, nil, limit)
	}
	var hits []Hit
	for _, entry := range separator.Split(text, -1) {
		hits = append(hits, parseHit(strings.TrimSpace(entry)))
	}
	return collect(exa, hits, limit)
}

func collect(provider string, hits []Hit, limit int) (Result, error) {
	r := Result{Source: provider, FetchedAt: time.Now().UTC(), Status: "ok", Results: []Hit{}}
	seen := map[string]bool{}
	for _, h := range hits {
		h.Title = excerpt(h.Title, 220)
		if h.Title == "" || h.Title == "N/A" || !publicLink(h.URL) {
			r.Status = "partial"
			r.Warning = "部分来源缺少有效标题或链接，已跳过"
			continue
		}
		if seen[h.URL] {
			continue
		}
		seen[h.URL] = true
		h.Published = published(h.Published)
		h.Snippet = excerpt(h.Snippet, 700)
		r.Results = append(r.Results, h)
		if len(r.Results) >= limit {
			break
		}
	}
	if len(r.Results) == 0 && len(hits) > 0 {
		return Result{}, errResponse
	}
	return r, nil
}

func parseHit(raw string) Hit {
	var h Hit
	header, body, found := strings.Cut(raw, "\nHighlights:")
	if !found {
		header, body, _ = strings.Cut(raw, "\nText:")
	}
	for _, line := range strings.Split(header, "\n") {
		key, v, _ := strings.Cut(line, ":")
		v = strings.TrimSpace(v)
		switch key {
		case "Title":
			h.Title = v
		case "URL":
			h.URL = v
		case "Published", "Published Date":
			h.Published = v
		}
	}
	h.Snippet = body
	return h
}

func published(s string) string {
	for _, layout := range []string{time.RFC3339, time.DateOnly} {
		if _, err := time.Parse(layout, s); err == nil {
			return s
		}
	}
	return ""
}

func publicLink(s string) bool {
	if len(s) > 2048 || strings.ContainsAny(s, " \\") {
		return false
	}
	u, err := url.Parse(s)
	if err != nil || u.User != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return false
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if !strings.Contains(host, ".") || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".localhost") {
		return false
	}
	return net.ParseIP(host) == nil
}

func excerpt(s string, limit int) string {
	s = strings.Join(strings.Fields(s), " ")
	s = strings.Map(func(ch rune) rune {
		if unicode.IsControl(ch) || unicode.Is(unicode.Cf, ch) {
			return -1
		}
		return ch
	}, s)
	chars := []rune(s)
	if len(chars) <= limit {
		return s
	}
	return string(chars[:limit-1]) + "…"
}
