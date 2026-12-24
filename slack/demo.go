package api

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
)

// All demo traffic stays inside this process.
func Demo(team, name string) *Client {
	return New(team, "offline", &example{team: team, messages: map[string][]Message{"C02": {}, "D01": {}, "G01": {}, "D02": {}, "C01": {
		{TS: "1750000000.000001", User: "U01", Text: "Welcome to " + name, Replies: 1},
		{TS: "1750000000.000002", ThreadTS: "1750000000.000001", User: "U02", Text: "Here is the launch checklist."},
	}}})
}

type example struct {
	team     string
	messages map[string][]Message
	seq      int
}

func (e *example) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Body != nil {
		defer req.Body.Close()
	}
	r := response{OK: true}
	q := req.URL.Query()
	channel := q.Get("channel")
	messages := e.messages[channel]
	switch req.URL.Path {
	case "/api/auth.test":
		r.Team = e.team
		r.UserID = "U03"
	case "/api/conversations.list", "/api/users.conversations":
		r.Channels = []Channel{}
		for _, kind := range strings.Split(q.Get("types"), ",") {
			switch kind {
			case "public_channel":
				r.Channels = append(r.Channels, Channel{ID: "C01", Name: "general"}, Channel{ID: "C02", Name: "launch"})
			case "im":
				r.Channels = append(r.Channels, Channel{ID: "D01", User: "U01"})
			case "private_channel":
				r.Channels = append(r.Channels, Channel{ID: "G01", Name: "planning", Private: true})
			}
		}
	case "/api/conversations.members":
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true,"members":["U01","U02","U03"]}`))}, nil
	case "/api/usergroups.list":
		r.Groups = []Group{{ID: "S01", Handle: "team-demo", Name: "Demo team"}}
	case "/api/users.list":
		r.Users = []User{{ID: "U01", Name: "alex"}, {ID: "U02", Name: "sam"}, {ID: "U03", Name: "me"}}
	case "/api/emoji.list":
		r.Emoji = map[string]string{"shipit": "alias:rocket"}
	case "/api/conversations.open":
		var body struct{ Users string }
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
			return nil, err
		}
		r.Channel, _ = json.Marshal(Channel{ID: "D" + strings.TrimPrefix(body.Users, "U")})
	case "/api/chat.getPermalink":
		r.Permalink = "https://demo.slack.com/archives/" + channel + "/p" + strings.ReplaceAll(q.Get("message_ts"), ".", "")
	case "/api/reactions.add", "/api/reactions.remove":
		var p struct{ Channel, Timestamp, Name string }
		if err := json.NewDecoder(req.Body).Decode(&p); err != nil {
			return nil, err
		}
		r.OK = false
		for i, m := range e.messages[p.Channel] {
			if m.TS != p.Timestamp {
				continue
			}
			var list []Reaction
			for _, old := range m.Reactions {
				if old.Name != p.Name {
					list = append(list, old)
				}
			}
			if req.URL.Path == "/api/reactions.add" {
				list = append(list, Reaction{Name: p.Name, Count: 1})
			}
			e.messages[p.Channel][i].Reactions = list
			r.OK = true
		}
	case "/api/conversations.history", "/api/conversations.replies":
		r.Messages = []Message{}
		for _, m := range messages {
			if (q.Get("ts") == "" && m.ThreadTS == "") || (q.Get("ts") != "" && (m.TS == q.Get("ts") || m.ThreadTS == q.Get("ts"))) {
				r.Messages = append(r.Messages, m)
			}
		}
		if messages == nil {
			r.OK = false
			r.Error = "channel_not_found"
		}
	case "/api/chat.update":
		var edit struct{ Channel, TS, Text string }
		if err := json.NewDecoder(req.Body).Decode(&edit); err != nil {
			return nil, err
		}
		r.OK = false
		for i, m := range e.messages[edit.Channel] {
			if m.User == "U03" && m.TS == edit.TS {
				e.messages[edit.Channel][i].Text = edit.Text
				r.TS = m.TS
				r.OK = true
			}
		}
	case "/api/chat.postMessage":
		var post Post
		if err := json.NewDecoder(req.Body).Decode(&post); err != nil {
			return nil, err
		}
		r.Channel, _ = json.Marshal(post.Channel)
		messages = e.messages[post.Channel]
		if messages == nil {
			r.OK = false
			r.Error = "channel_not_found"
			break
		}
		e.seq++
		r.TS = strconv.Itoa(1750000000+e.seq) + ".000001"
		if post.TS != "" {
			for i, m := range messages {
				if m.TS == post.TS {
					messages[i].Replies++
				}
			}
		}
		sent := Message{TS: r.TS, ThreadTS: post.TS, User: "U03", Text: post.Text}
		if post.TS == "" {
			messages = append([]Message{sent}, messages...)
		} else {
			messages = append(messages, sent)
		}
		e.messages[post.Channel] = messages
	default:
		r.OK = false
	}
	data, err := json.Marshal(r)
	header := http.Header{}
	header.Set("X-OAuth-Scopes", "channels:read,channels:history,chat:write,users:read,usergroups:read,reactions:write,groups:read,groups:history,emoji:read,im:read,im:write,im:history")
	return &http.Response{StatusCode: 200, Header: header, Body: io.NopCloser(bytes.NewReader(data))}, err
}
