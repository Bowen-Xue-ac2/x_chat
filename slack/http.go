package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"
)

const responseLimit = 8 << 20

// One client per identity. Only the service methods below construct URLs.
type connection struct {
	http  *http.Client
	token string
}

func connect(token string, rt http.RoundTripper) connection {
	return connection{token: token, http: &http.Client{
		Timeout: 15 * time.Second, Transport: rt,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func (c connection) request(ctx context.Context, method, url string, payload, dst any) error {
	return c.exchange(ctx, method, url, payload, dst, nil)
}

func (c connection) exchange(ctx context.Context, method, url string, payload, dst any, session *mcpSession) error {
	var body io.Reader
	if payload != nil {
		data, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		if len(data) > requestLimit {
			return errors.New("request too large; use a smaller edit or message")
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, body)
	if err != nil {
		return errors.New("invalid request")
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "x_slack/"+Version)
	if payload != nil {
		req.Header.Set("Content-Type", "application/json; charset=utf-8")
	}
	if session != nil {
		req.Header.Set("Accept", "application/json, text/event-stream")
		if session.version != "" {
			req.Header.Set("MCP-Protocol-Version", session.version)
		}
		if session.id != "" {
			req.Header.Set("Mcp-Session-Id", session.id)
		}
	}
	headers(req)
	resp, err := c.http.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return errors.New("request timed out")
		}
		if errors.Is(err, context.Canceled) {
			return context.Canceled
		}
		return errors.New("connection failed; check network or proxy")
	}
	defer resp.Body.Close()
	if resp.StatusCode == 429 {
		if sec, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && sec > 0 {
			return fmt.Errorf("rate limited; retry after %ds", sec)
		}
		return errors.New("rate limited; try again later")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		// Never echo server-provided data or raw URLs in an error.
		return fmt.Errorf("HTTP %d %s", resp.StatusCode, http.StatusText(resp.StatusCode))
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, responseLimit+1))
	if err != nil {
		return errors.New("could not read API response")
	}
	if len(b) > responseLimit {
		return errors.New("response exceeds 8 MiB")
	}
	if session != nil && session.version == "" {
		session.id = resp.Header.Get("Mcp-Session-Id")
	}
	if dst == nil && len(bytes.TrimSpace(b)) == 0 {
		return nil
	}
	if err := json.Unmarshal(b, dst); err != nil {
		return errors.New("invalid API response")
	}
	if r, ok := dst.(*response); ok && url == base+"auth.test" {
		r.scopes = resp.Header.Get("X-OAuth-Scopes")
	}
	return nil
}

// The command loop is serial. Only successful reads enter this bounded memory cache.
type cache[T any] struct {
	items map[string]entry[T]
	now   func() time.Time
}
type entry[T any] struct {
	value T
	until time.Time
}

func (c *cache[T]) get(key string, fresh bool, ttl time.Duration, fetch func() (T, error)) (T, error) {
	if c.now == nil {
		c.now = time.Now
	}
	if e, ok := c.items[key]; ok && !fresh && c.now().Before(e.until) {
		return e.value, nil
	}
	delete(c.items, key)
	value, err := fetch()
	if err != nil {
		return value, err
	}
	if c.items == nil {
		c.items = make(map[string]entry[T])
	}
	if len(c.items) >= 32 {
		var first string
		var until time.Time
		for k, v := range c.items {
			if until.IsZero() || v.until.Before(until) {
				first, until = k, v.until
			}
		}
		delete(c.items, first)
	}
	c.items[key] = entry[T]{value, c.now().Add(ttl)}
	return value, nil
}
