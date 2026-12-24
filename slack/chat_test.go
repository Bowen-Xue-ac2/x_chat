package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestMentionCardAndThreadPayload(t *testing.T) {
	lookups, writes := 0, 0
	c := New("T01", "dummy", transport(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/api/auth.test":
			res := reply(`{"ok":true,"team_id":"T01"}`)
			res.Header.Set("X-OAuth-Scopes", "chat:write, users:read")
			return res, nil
		case "/api/users.list":
			lookups++
			if req.URL.Query().Get("cursor") == "" {
				return reply(`{"ok":true,"members":[{"id":"U03","name":"old","deleted":true},{"id":"U02","name":"first","real_name":"Twin"}],"response_metadata":{"next_cursor":"next+/="}}`), nil
			}
			if req.URL.Query().Get("cursor") != "next+/=" {
				t.Fatal("cursor")
			}
			return reply(`{"ok":true,"members":[{"id":"U01","name":"alex","profile":{"display_name":"Twin"}}]}`), nil
		case "/api/chat.postMessage":
			writes++
			var p struct {
				Channel, Text string
				Parent        string `json:"thread_ts"`
				Markdown      bool   `json:"mrkdwn"`
				Broadcast     bool   `json:"reply_broadcast"`
				Blocks        []struct {
					Type   string
					Fields []struct{ Text string }
				}
			}
			if err := json.NewDecoder(req.Body).Decode(&p); err != nil {
				t.Fatal(err)
			}
			if req.Method != "POST" || !p.Markdown || p.Channel != "C01" || p.Broadcast || p.Parent != "1700000000.000001" || !strings.Contains(p.Text, "<@U01>") || len(p.Blocks) != 3 || p.Blocks[0].Type != "header" || !strings.Contains(p.Blocks[1].Fields[0].Text, "<@U01>") || !strings.Contains(p.Blocks[1].Fields[1].Text, "2027-01-12") {
				t.Fatal("invalid task payload", p)
			}
			return reply(`{"ok":true,"channel":"C01","ts":"1700000000.000002","message":{"type":"message","text":"Review"}}`), nil
		default:
			t.Fatal(req.URL.Path)
			return nil, nil
		}
	}))
	ctx := t.Context()
	scopes, err := c.Permissions(ctx)
	if err != nil || strings.Join(scopes, ",") != "chat:write,users:read" {
		t.Fatal(scopes, err)
	}
	got, err := c.Format(ctx, "mail a@b.org @alex, @U04 :eyes: <!here> A&B")
	if err != nil || got != "mail a@b.org <@U01>, <@U04> :eyes: &lt;!here&gt; A&amp;B" {
		t.Fatal(got, err)
	}
	for _, name := range []string{"@old", "@twin", "@channel", "@everyone", "@here", "@missing"} {
		if _, err := c.Format(ctx, name); err == nil {
			t.Fatal(name)
		}
	}
	if _, err := c.TaskPost(ctx, Post{Channel: "C01"}, "@alex", "2027-02-29", "draft"); err == nil {
		t.Fatal("invalid date")
	}
	p, err := c.TaskPost(ctx, Post{Channel: "C01", TS: "1700000000.000001"}, "@alex", "2027-01-12", "Review")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Send(ctx, p); err != nil || writes != 1 || lookups != 2 {
		t.Fatal(err, writes, lookups)
	}
}

func TestScopedDMAndReaction(t *testing.T) {
	for _, allow := range []bool{false, true} {
		opens, lists, reactions := 0, 0, 0
		c := New("T01", "dummy", transport(func(req *http.Request) (*http.Response, error) {
			switch req.URL.Path {
			case "/api/auth.test":
				res := reply(`{"ok":true,"team_id":"T01"}`)
				scopes := "im:read,im:history"
				if allow {
					scopes += ",im:write"
				}
				res.Header.Set("X-OAuth-Scopes", scopes)
				return res, nil
			case "/api/conversations.list":
				lists++
				if req.URL.Query().Get("types") != "im" {
					t.Fatal("wrong type")
				}
				return reply(`{"ok":true,"channels":[{"id":"D01","user":"U01"}]}`), nil
			case "/api/conversations.open":
				opens++
				var p map[string]string
				if err := json.NewDecoder(req.Body).Decode(&p); err != nil || p["users"] != "U01" {
					t.Fatal(p)
				}
				return reply(`{"ok":true,"channel":{"id":"D01"}}`), nil
			case "/api/reactions.add", "/api/reactions.remove":
				reactions++
				var p map[string]string
				if err := json.NewDecoder(req.Body).Decode(&p); err != nil || p["channel"] != "D01" || p["name"] != "eyes" || p["timestamp"] != "1700000000.000012" || req.Method != "POST" {
					t.Fatal(p)
				}
				return reply(`{"ok":true}`), nil
			default:
				t.Fatal(req.URL.Path)
				return nil, nil
			}
		}))
		ctx := t.Context()
		if id, err := c.DM(ctx, "@U01"); err != nil || id != "D01" || opens+lists != 1 || allow != (opens == 1) {
			t.Fatal(id, err, opens, lists)
		}
		if !allow {
			if _, err := c.DM(ctx, "@U02"); err == nil || opens != 0 {
				t.Fatal("opened ungranted DM")
			}
		}
		for _, remove := range []bool{false, true} {
			if err := c.React(ctx, "D01", "1700000000.000012", ":eyes:", remove); err != nil {
				t.Fatal(err)
			}
		}
		if err := c.React(ctx, "D01", "1700000000.000012", "bad name", false); err == nil || reactions != 2 {
			t.Fatal("reaction validation")
		}
	}
}
