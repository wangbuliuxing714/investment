package websearch

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const exaURL = "https://mcp.exa.ai/mcp"
const tinyFishURL = "https://agent.tinyfish.ai/mcp"
const maxPayload = 512 << 10

var errRate = errors.New("搜索服务暂时限制请求频率，请稍后重试")
var errResponse = errors.New("搜索响应无法核实，请稍后重试")

func (c *Client) search(ctx context.Context, q Request, provider string) (Result, error) {
	resp, err := c.call(ctx, q, provider)
	if err != nil {
		return Result{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusTooManyRequests {
		c.cooldown(provider, resp.Header.Get("Retry-After"))
		return Result{}, errRate
	}
	if resp.StatusCode != http.StatusOK {
		return Result{}, fmt.Errorf("搜索服务暂不可用，HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxPayload+1))
	if err != nil || len(raw) > maxPayload {
		return Result{}, errResponse
	}
	content, err := decode(raw)
	if errors.Is(err, errRate) {
		c.cooldown(provider, "")
	}
	if err != nil {
		return Result{}, err
	}
	if provider == tinyFish {
		return parseTinyFish(content, q.NumResults)
	}
	return parseResults(content, q.NumResults)
}

func (c *Client) call(ctx context.Context, q Request, provider string) (*http.Response, error) {
	// Only public search fields leave the engine. No transcript, account or model credentials.
	endpoint, method := exaURL, "web_search_exa"
	args := map[string]any{"query": q.Query}
	if provider == tinyFish {
		endpoint, method = tinyFishURL, "search"
	} else {
		args["numResults"] = q.NumResults
		args["objective"] = "Find relevant public facts and dates. Prefer primary sources and official releases."
	}
	payload, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{"name": method, "arguments": args},
	})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "InvestmentDesk/1.0 (public search)")
	if provider == tinyFish {
		req.Header.Set("X-TinyFish-Access-Mode", "keyless")
	}
	resp, err := c.http.Do(req)
	if err == nil {
		return resp, nil
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return nil, errors.New("无法连接搜索服务，请检查网络或稍后重试")
}

func (c *Client) cooldown(provider, header string) {
	now := time.Now()
	until := now.Add(time.Minute)
	if seconds, err := strconv.Atoi(header); err == nil && seconds > 0 && seconds <= 86400 {
		until = now.Add(time.Duration(seconds) * time.Second)
	} else if d, err := http.ParseTime(header); err == nil && d.After(now) {
		until = d
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if until.After(c.retryAt[provider]) {
		c.retryAt[provider] = until
	}
}

type reply struct {
	ID     int
	Result *struct {
		IsError bool
		Content []struct{ Type, Text string }
	}
	Error *struct {
		Code    int
		Message string
	}
}

func decode(raw []byte) (string, error) {
	raw = bytes.TrimSpace(raw)
	var msg reply
	if json.Valid(raw) {
		if json.Unmarshal(raw, &msg) != nil || msg.ID != 1 {
			return "", errResponse
		}
	} else if !readEvents(raw, &msg) {
		return "", errResponse
	}
	if msg.Error != nil {
		return "", remoteError(msg.Error.Code, msg.Error.Message)
	}
	if msg.Result == nil {
		return "", errResponse
	}
	var blocks []string
	for _, part := range msg.Result.Content {
		if part.Type == "text" {
			blocks = append(blocks, part.Text)
		}
	}
	content := strings.Join(blocks, "\n\n---\n\n")
	if msg.Result.IsError {
		return "", remoteError(0, content)
	}
	if content == "" {
		return "", errResponse
	}
	return content, nil
}

// A stream can contain heartbeats and notifications before the response with our id.
func readEvents(raw []byte, msg *reply) bool {
	events := strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n\n")
	for _, event := range events {
		var lines []string
		for _, line := range strings.Split(event, "\n") {
			if s, ok := strings.CutPrefix(line, "data:"); ok {
				lines = append(lines, strings.TrimSpace(s))
			}
		}
		var candidate reply
		if json.Unmarshal([]byte(strings.Join(lines, "\n")), &candidate) == nil && candidate.ID == 1 {
			*msg = candidate
			return true
		}
	}
	return false
}

func remoteError(code int, detail string) error {
	detail = strings.ToLower(detail)
	if code == 429 || strings.Contains(detail, "rate limit") || strings.Contains(detail, "quota") {
		return errRate
	}
	return errors.New("未完成搜索，请稍后重试")
}
