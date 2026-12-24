package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func exampleMCP() *MCPMentions {
	return &MCPMentions{Channel: "C01", Sender: "U01", Users: []string{"U02", "U03"}}
}

func TestMCPMentionsOnly(t *testing.T) {
	m := exampleMCP()
	c := New("T01", "dummy", nil)
	text, err := c.Compose(t.Context(), "hi @dot and @red", map[string]string{"@dot": "U02", "@red": "U03"})
	if err != nil || !m.Matches(Post{Channel: "C01", Text: text, Rich: true}) {
		t.Fatal(text, err)
	}
	for _, p := range []Post{
		{Channel: "C02", Text: text}, {Channel: "D01", Text: text},
		{Channel: "C01", Text: "U02 @dot &lt;@U02&gt; <@U021> <@U04>"},
		{Channel: "C01", Text: "\x60<@U03>\x60"}, {Channel: "C01", Text: text, Task: &Task{}},
	} {
		if m.Matches(p) {
			t.Fatalf("unexpected route %v", p)
		}
	}
	for _, u := range []string{"U02", "U03"} {
		if !m.Matches(Post{Channel: "C01", Text: "<@" + u + "> hi"}) {
			t.Fatal(u)
		}
	}
}

func TestMCPThreadAndChannel(t *testing.T) {
	calls := 0
	c := New("T01", "dummy", transport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.Method != "POST" || r.Header.Get("Authorization") != "Bearer dummy" {
			t.Fatal("headers")
		}
		if calls == 1 && r.URL.String() == base+"auth.test" {
			return reply(`{"ok":true,"team_id":"T01","user_id":"U01"}`), nil
		}
		if r.URL.String() == base+"chat.postMessage" && calls == 6 {
			return reply(`{"ok":true,"ts":"4.000000"}`), nil
		}
		if r.URL.String() != mcpEndpoint || !strings.Contains(r.Header.Get("Accept"), "application/json") {
			t.Fatal("unexpected destination")
		}
		var req struct {
			Method string
			ID     int
			Params struct {
				Name      string
				Arguments map[string]any
			}
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatal(err)
		}
		if calls > 2 && (r.Header.Get("Mcp-Session-Id") != "session" || r.Header.Get("MCP-Protocol-Version") != mcpProtocol) {
			t.Fatal("session missing")
		}
		switch calls {
		case 2:
			if req.Method != "initialize" || req.ID != 1 {
				t.Fatal(req)
			}
			resp := reply(`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2025-06-18"}}`)
			resp.Header.Set("Mcp-Session-Id", "session")
			return resp, nil
		case 3:
			if req.Method != "notifications/initialized" || req.ID != 0 {
				t.Fatal(req)
			}
			resp := reply("")
			resp.StatusCode = 202
			return resp, nil
		case 4, 5:
			args := req.Params.Arguments
			if req.Method != "tools/call" || req.Params.Name != "slack_send_message" || args["channel_id"] != "C01" || args["message"] != "<@U02> <@U03> hi" {
				t.Fatal(req)
			}
			if calls == 4 && (args["thread_ts"] != "1.000000" || args["reply_broadcast"] != false) {
				t.Fatal("lost thread")
			}
			if calls == 5 && (args["thread_ts"] != nil || args["reply_broadcast"] != nil) {
				t.Fatal("leaked thread")
			}
			body := fmt.Sprintf(`{"message_context":{"channel_id":"C01","message_ts":"%d.000000"}}`, req.ID)
			return reply(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":{"content":[{"type":"text","text":%q}]}}`, req.ID, body)), nil
		}
		t.Fatal("duplicate send")
		return nil, nil
	}))
	c.MCP = exampleMCP()
	p := Post{Channel: "C01", TS: "1.000000", Text: "<@U02> <@U03> hi"}
	for i := 2; i <= 4; i++ {
		ts, err := c.Send(t.Context(), p)
		if err != nil || ts != fmt.Sprintf("%d.000000", i) {
			t.Fatal(ts, err)
		}
		p.TS = ""
		if i == 3 {
			p.Text = "normal message"
		}
	}
	if calls != 6 {
		t.Fatal(calls)
	}
}

func TestMCPNoFallback(t *testing.T) {
	for _, mode := range []string{"other user", "bot", "wrong team", "timeout", "bad receipt", "tool error", "bad id", "redirect", "init error"} {
		t.Run(mode, func(t *testing.T) {
			writes := 0
			c := New("T01", "dummy", transport(func(r *http.Request) (*http.Response, error) {
				if r.URL.String() == base+"auth.test" {
					switch mode {
					case "bot":
						return reply(`{"ok":true,"team_id":"T01","user_id":"U01","bot_id":"B01"}`), nil
					case "other user":
						return reply(`{"ok":true,"team_id":"T01","user_id":"U08"}`), nil
					case "wrong team":
						return reply(`{"ok":true,"team_id":"T02","user_id":"U01"}`), nil
					}
					return reply(`{"ok":true,"team_id":"T01","user_id":"U01"}`), nil
				}
				if r.URL.String() != mcpEndpoint {
					t.Fatal("fallback or redirect")
				}
				var q struct{ Method string }
				if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
					t.Fatal(err)
				}
				switch q.Method {
				case "initialize":
					if mode == "init error" {
						return reply(`{"jsonrpc":"2.0","id":1,"error":{"message":"sensitive"}}`), nil
					}
					return reply(`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2025-06-18"}}`), nil
				case "notifications/initialized":
					return reply(""), nil
				case "tools/call":
					writes++
				default:
					t.Fatal(q.Method)
				}
				switch mode {
				case "timeout":
					return nil, context.DeadlineExceeded
				case "redirect":
					res := reply("")
					res.StatusCode = 307
					res.Header.Set("Location", "https://invalid.example")
					return res, nil
				case "bad id":
					return reply(`{"jsonrpc":"2.0","id":3,"result":{}}`), nil
				case "bad receipt":
					return reply(`{"jsonrpc":"2.0","id":2,"result":{"content":[{"type":"text","text":"{\"message_context\":{\"channel_id\":\"C02\",\"message_ts\":\"2.000000\"}}"}]}}`), nil
				default:
					return reply(`{"jsonrpc":"2.0","id":2,"result":{"isError":true,"content":[{"type":"text","text":"sensitive"}]}}`), nil
				}
			}))
			c.MCP = exampleMCP()
			_, err := c.Send(t.Context(), Post{Channel: "C01", Text: "<@U02> hi"})
			want := 1
			if mode == "other user" || mode == "bot" || mode == "wrong team" || mode == "init error" {
				want = 0
			}
			if err == nil || strings.Contains(err.Error(), "sensitive") || writes != want {
				t.Fatal(err, writes)
			}
		})
	}
}
