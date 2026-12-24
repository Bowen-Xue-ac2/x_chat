package api

import (
	"encoding/json"
	"net/http"
	"testing"
)

func TestScopedReferences(t *testing.T) {
	c := Demo("T01", "blue")
	refs := map[string]string{"@alex": "U01", "@design": "S01", "#planning": "G01", "@twin": "?"}
	got, err := c.Compose(t.Context(), "@alex #planning @design <!channel> a@b.org & :smile:", refs)
	if err != nil || got != "<@U01> <#G01> <!subteam^S01> &lt;!channel&gt; a@b.org &amp; :smile:" {
		t.Fatal(got, err)
	}
	for _, s := range []string{"@here", "@everyone", "@channel", "@twin"} {
		if _, err := c.Compose(t.Context(), s, refs); err == nil {
			t.Fatal(s)
		}
	}
}
func TestUpdateOriginalOwner(t *testing.T) {
	writes := 0
	c := New("T01", "dummy", transport(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path == "/api/auth.test" {
			return reply(`{"ok":true,"team_id":"T01","user_id":"U03"}`), nil
		}
		var p map[string]any
		if req.URL.Path != "/api/chat.update" || req.Method != "POST" || json.NewDecoder(req.Body).Decode(&p) != nil || p["ts"] != "1750000000.000001" || p["channel"] != "C01" || p["text"] != "changed" {
			t.Fatal(req.URL.Path)
		}
		writes++
		return reply(`{"ok":true,"ts":"1750000000.000001","channel":"C01"}`), nil
	}))
	r := Message{User: "U01", TS: "1750000000.000001", Text: "one"}
	if err := c.UpdateText(t.Context(), "C01", r, "changed"); err == nil {
		t.Fatal("updated someone else's message")
	}
	r.User = "U03"
	if err := c.UpdateText(t.Context(), "C01", r, "changed"); err != nil || writes != 1 {
		t.Fatal(err, writes)
	}
}
