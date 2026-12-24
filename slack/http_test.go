package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }
func reply(body string) *http.Response {
	return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}
}

func TestBoundaries(t *testing.T) {
	for _, status := range []int{429, 307, 502, 200} {
		calls := 0
		c := connect("dummy", transport(func(req *http.Request) (*http.Response, error) {
			calls++
			r := reply("untrusted-response")
			r.StatusCode = status
			r.Header.Set("Location", "https://invalid.example/next")
			r.Header.Set("Retry-After", "23")
			return r, nil
		}))
		err := c.request(context.Background(), "GET", "https://invalid.example/test", nil, &struct{}{})
		if err == nil || calls != 1 || strings.Contains(err.Error(), "untrusted-response") || strings.Contains(err.Error(), "dummy") {
			t.Fatalf("status %d: %v (%d requests)", status, err, calls)
		}
		if status == 429 && !strings.Contains(err.Error(), "23s") {
			t.Fatal(err)
		}
	}
}

func TestMemoryCache(t *testing.T) {
	now := time.Unix(1, 0)
	c := cache[int]{now: func() time.Time { return now }}
	calls := 0
	read := func() (int, error) { calls++; return calls, nil }
	for _, fresh := range []bool{false, false, true} {
		_, _ = c.get("x", fresh, time.Second, read)
	}
	if calls != 2 {
		t.Fatal(calls)
	}
	now = now.Add(time.Second)
	_, _ = c.get("x", false, time.Second, read)
	if calls != 3 {
		t.Fatal("expired result returned")
	}
	_, _ = c.get("x", true, time.Second, func() (int, error) { return 0, errors.New("offline") })
	_, _ = c.get("x", false, time.Second, read)
	if calls != 4 {
		t.Fatal("error cached")
	}
	for i := 0; i < 50; i++ {
		_, _ = c.get(string(rune('a'+i)), false, time.Second, read)
	}
	if len(c.items) > 32 {
		t.Fatal("cache grew past bound")
	}
}
