package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestRequiredWorkspace(t *testing.T) {
	calls := 0
	c := New("T01", "dummy", transport(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.URL.Path != "/api/auth.test" || req.Method != "POST" {
			t.Fatal("cross-workspace call")
		}
		return reply(`{"ok":true,"team_id":"T02"}`), nil
	}))
	if _, err := c.Read(t.Context(), Query{Kind: "channels", Limit: 10, Types: "public_channel"}, false); err == nil {
		t.Fatal("wrong token accepted")
	}
	if _, err := c.Send(t.Context(), Post{Channel: "C01", Text: "test"}); err == nil {
		t.Fatal("wrong token sent")
	}
	if calls != 2 {
		t.Fatal(calls)
	}
}

func TestReadCacheCursorAndFresh(t *testing.T) {
	auth, calls := 0, 0
	c := New("T01", "dummy", transport(func(req *http.Request) (*http.Response, error) {
		if req.Header.Get("Authorization") != "Bearer dummy" || req.URL.Host != "slack.com" {
			t.Fatal("wrong destination or token")
		}
		if req.URL.Path == "/api/auth.test" {
			auth++
			return reply(`{"ok":true,"team_id":"T01"}`), nil
		}
		calls++
		q := req.URL.Query()
		if req.Method != "GET" || req.URL.Path != "/api/conversations.list" || q.Get("types") != "public_channel" || q.Get("exclude_archived") != "true" || q.Get("limit") != "5" {
			t.Fatal(req.URL.Path)
		}
		if q.Get("cursor") == "" {
			return reply(`{"ok":true,"channels":[],"response_metadata":{"next_cursor":"next+/="}}`), nil
		}
		if q.Get("cursor") != "next+/=" {
			t.Fatal("broken cursor encoding")
		}
		return reply(`{"ok":true,"channels":[{"id":"C01","name":"general"}]}`), nil
	}))
	q := Query{Kind: "channels", Types: "public_channel", Limit: 5}
	for _, fresh := range []bool{false, false, true} {
		p, err := c.Read(t.Context(), q, fresh)
		if err != nil || !p.More || p.Next != "next+/=" {
			t.Fatalf("empty page lost cursor: %v %v", p, err)
		}
	}
	q.Cursor = "next+/="
	p, err := c.Read(t.Context(), q, false)
	if err != nil || len(p.Channels) != 1 || calls != 3 || auth != 1 {
		t.Fatalf("%v %v, calls=%d auth=%d", p, err, calls, auth)
	}
}

func TestThreadAndReply(t *testing.T) {
	const ts = "1700000000.000001"
	ch, root, err := ThreadRef([]string{"https://team.slack.com/archives/C01/p1700000000000002?thread_ts=" + ts})
	if err != nil || ch != "C01" || root != ts {
		t.Fatal(ch, root, err)
	}
	_, plain, err := ThreadRef([]string{"https://team.slack.com/archives/C01/p1700000000000001"})
	if err != nil || plain != ts {
		t.Fatal(plain, err)
	}
	if _, _, err := ThreadRef([]string{"https://untrusted.example/archives/C01/p1700000000000001"}); err == nil {
		t.Fatal("non-Slack permalink")
	}
	reads, writes := 0, 0
	c := New("T01", "dummy", transport(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/api/auth.test":
			return reply(`{"ok":true,"team_id":"T01"}`), nil
		case "/api/conversations.replies":
			reads++
			if req.URL.Query().Get("ts") != ts || req.URL.Query().Get("channel") != ch {
				t.Fatal("wrong root")
			}
			return reply(`{"ok":true,"messages":[{"ts":"1700000000.000001","text":"root"},{"ts":"1700000000.000002","thread_ts":"1700000000.000001","text":"reply"}]}`), nil
		case "/api/chat.postMessage":
			writes++
			var p map[string]any
			if err := json.NewDecoder(req.Body).Decode(&p); err != nil || p["channel"] != ch || p["thread_ts"] != ts || p["text"] != "hello" || p["reply_broadcast"] != false || p["unfurl_links"] != false || req.Method != "POST" {
				t.Fatal("bad reply")
			}
			return reply(`{"ok":true,"ts":"1700000000.000003"}`), nil
		default:
			t.Fatal(req.URL.Path)
			return nil, nil
		}
	}))
	q := Query{Kind: "thread", Channel: ch, TS: ts, Limit: 15}
	p, err := c.Read(t.Context(), q, false)
	if err != nil || len(p.Messages) != 2 || p.Messages[0].TS != ts {
		t.Fatal(p, err)
	}
	if _, err := c.Send(t.Context(), Post{Channel: ch, TS: ts, Text: "hello"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Read(t.Context(), q, false); err != nil || reads != 2 || writes != 1 {
		t.Fatal("write replay or stale cache")
	}
}

func TestSlackLogicalErrorNeverCached(t *testing.T) {
	calls := 0
	c := New("T01", "dummy", transport(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path == "/api/auth.test" {
			return reply(`{"ok":true,"team_id":"T01"}`), nil
		}
		calls++
		return reply(`{"ok":false,"error":"missing_scope"}`), nil
	}))
	for range 2 {
		if _, err := c.Read(t.Context(), Query{Kind: "history", Channel: "C01", Limit: 15}, false); err == nil || !strings.Contains(err.Error(), "missing_scope") {
			t.Fatal(err)
		}
	}
	if calls != 2 {
		t.Fatal(calls)
	}
}

func BenchmarkRead(b *testing.B) {
	for _, fresh := range []bool{true, false} {
		b.Run(fmt.Sprintf("fresh=%t", fresh), func(b *testing.B) {
			c := Demo("T01", "blue")
			q := Query{Kind: "history", Channel: "C01", Limit: 15}
			for b.Loop() {
				if _, err := c.Read(b.Context(), q, fresh); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
