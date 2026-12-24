package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const base = "https://slack.com/api/"
const requestLimit = 256000

func headers(*http.Request) {}

type Client struct {
	connection
	MCP       *MCPMentions
	session   mcpSession
	bot       bool
	team      string
	verified  bool
	scopes    string
	self      string
	directory cache[[]User]
	reads     cache[Page]
}

func New(team, token string, rt http.RoundTripper) *Client {
	return &Client{connection: connect(token, rt), team: team}
}

type response struct {
	BotID     string  `json:"bot_id,omitempty"`
	UserID    string  `json:"user_id,omitempty"`
	Groups    []Group `json:"usergroups,omitempty"`
	scopes    string
	Needed    string            `json:"needed,omitempty"`
	Users     []User            `json:"members,omitempty"`
	Channel   json.RawMessage   `json:"channel,omitempty"`
	Permalink string            `json:"permalink,omitempty"`
	Emoji     map[string]string `json:"emoji,omitempty"`
	OK        bool              `json:"ok"`
	Error     string            `json:"error"`
	Team      string            `json:"team_id"`
	Channels  []Channel         `json:"channels"`
	Messages  []Message         `json:"messages"`
	Metadata  struct {
		Next string `json:"next_cursor"`
	} `json:"response_metadata"`
	More bool   `json:"has_more"`
	TS   string `json:"ts"`
}

func (r response) check() error {
	if r.OK {
		return nil
	}
	switch r.Error {
	case "invalid_auth", "token_revoked", "token_expired", "not_authed", "account_inactive":
		return errors.New("Slack authentication failed; run login for this workspace")
	case "missing_scope":
		if regexp.MustCompile(`^[a-z._:, -]{1,120}$`).MatchString(r.Needed) {
			return fmt.Errorf("Slack requires %s. Reinstall with this scope and log in again", r.Needed)
		}
		return errors.New("Slack: missing_scope. Run permissions and setup")
	case "cant_update_message", "edit_window_closed", "already_reacted", "no_reaction", "invalid_name", "message_not_found", "user_not_found", "cant_dm_bot", "not_allowed_token_type", "channel_not_found", "not_in_channel", "thread_not_found", "invalid_cursor", "is_archived", "no_permission", "restricted_action", "ratelimited":
		return fmt.Errorf("Slack: %s", r.Error)
	default:
		return errors.New("Slack rejected the request")
	}
}

// Verified reports whether auth.test has confirmed this client's workspace.
func (c *Client) Verified() bool { return c.verified }

func (c *Client) Verify(ctx context.Context) error {
	if c.verified {
		return nil
	}
	var r response
	if err := c.request(ctx, "POST", base+"auth.test", nil, &r); err != nil {
		return err
	}
	if err := r.check(); err != nil {
		return err
	}
	if r.Team == "" || r.Team != c.team {
		return errors.New("token belongs to another workspace; check the selected team ID")
	}
	c.scopes = r.scopes
	c.self = r.UserID
	c.bot = r.BotID != ""
	c.verified = true
	return nil
}

type Channel struct {
	LastRead string   `json:"last_read,omitempty"`
	Latest   *Message `json:"latest,omitempty"`
	Unread   int      `json:"unread_count_display,omitempty"`
	Updated  int64    `json:"updated,omitempty"`
	Archived bool     `json:"is_archived,omitempty"`
	Member   bool     `json:"is_member,omitempty"`
	ID       string   `json:"id"`
	Name     string   `json:"name,omitempty"`
	User     string   `json:"user,omitempty"`
	Private  bool     `json:"is_private,omitempty"`
}
type Message struct {
	LatestReply string `json:"latest_reply,omitempty"`
	Username    string `json:"username,omitempty"`
	BotProfile  *struct {
		Name string `json:"name"`
	} `json:"bot_profile,omitempty"`
	Blocks []struct {
		Type string `json:"type"`
	} `json:"blocks,omitempty"`
	Reactions []Reaction `json:"reactions,omitempty"`
	TS        string     `json:"ts"`
	ThreadTS  string     `json:"thread_ts,omitempty"`
	User      string     `json:"user,omitempty"`
	Bot       string     `json:"bot_id,omitempty"`
	Text      string     `json:"text"`
	Replies   int        `json:"reply_count,omitempty"`
}
type Page struct {
	Channels []Channel `json:"channels,omitempty"`
	Messages []Message `json:"messages,omitempty"`
	Next     string    `json:"next_cursor,omitempty"`
	More     bool      `json:"has_more"`
}
type Query struct {
	Kind, Channel, TS, Types, Cursor string
	Limit                            int
}

var channelID = regexp.MustCompile(`^[CGD][A-Z0-9]{2,31}$`)
var timestamp = regexp.MustCompile(`^[0-9]{1,16}\.[0-9]{6}$`)
var permalink = regexp.MustCompile(`^/archives/([CGD][A-Z0-9]{2,31})/p([0-9]{7,22})/?$`)

// ThreadRef only extracts values. An externally supplied URL never receives credentials.
func ThreadRef(args []string) (string, string, error) {
	var channel, ts string
	if len(args) == 2 {
		channel, ts = args[0], args[1]
	}
	if len(args) == 1 {
		u, err := url.Parse(args[0])
		if err == nil && u.Scheme == "https" && strings.HasSuffix(strings.ToLower(u.Hostname()), ".slack.com") {
			if m := permalink.FindStringSubmatch(u.Path); m != nil {
				channel = m[1]
				offset := len(m[2]) - 6
				ts = m[2][:offset] + "." + m[2][offset:]
				if root := u.Query().Get("thread_ts"); root != "" {
					ts = root
				}
			}
		}
	}
	if !channelID.MatchString(channel) || !timestamp.MatchString(ts) {
		return "", "", errors.New("expected CHANNEL PARENT_TS or a Slack message link")
	}
	return channel, ts, nil
}

func (q Query) endpoint() (string, error) {
	if q.Limit < 1 || q.Limit > 200 {
		return "", errors.New("limit must be 1–200")
	}
	values := url.Values{"limit": {strconv.Itoa(q.Limit)}}
	if q.Cursor != "" {
		values.Set("cursor", q.Cursor)
	}
	method := q.Kind
	switch q.Kind {
	case "channels":
		method = "list"
		for _, t := range strings.Split(q.Types, ",") {
			switch t {
			case "public_channel", "private_channel", "im", "mpim":
			default:
				return "", errors.New("invalid conversation type")
			}
		}
		values.Set("types", q.Types)
		values.Set("exclude_archived", "true")
	case "history", "thread":
		if !channelID.MatchString(q.Channel) {
			return "", errors.New("expected a Slack conversation ID")
		}
		values.Set("channel", q.Channel)
		if q.Kind == "thread" {
			if !timestamp.MatchString(q.TS) {
				return "", errors.New("expected a parent timestamp")
			}
			method = "replies"
			values.Set("ts", q.TS)
		}
	default:
		return "", errors.New("unsupported view")
	}
	return base + "conversations." + method + "?" + values.Encode(), nil
}

func (c *Client) Read(ctx context.Context, q Query, fresh bool) (Page, error) {
	target, err := q.endpoint()
	if err != nil {
		return Page{}, err
	}
	if err := c.Verify(ctx); err != nil {
		return Page{}, err
	}
	ttl := 5 * time.Second
	if q.Kind == "channels" {
		ttl = time.Minute
	}
	return c.reads.get(target, fresh, ttl, func() (Page, error) {
		var r response
		if err := c.request(ctx, "GET", target, nil, &r); err != nil {
			return Page{}, err
		}
		if err := r.check(); err != nil {
			return Page{}, err
		}
		if q.Kind == "channels" && r.Channels == nil || q.Kind != "channels" && r.Messages == nil {
			return Page{}, errors.New("invalid Slack response")
		}
		next := r.Metadata.Next
		if next != "" && next == q.Cursor {
			return Page{}, errors.New("Slack returned a repeated cursor")
		}
		if q.Kind == "thread" && q.Cursor != "" && len(r.Messages) > 0 && r.Messages[0].TS == q.TS {
			r.Messages = r.Messages[1:]
		}
		return Page{Channels: r.Channels, Messages: r.Messages, Next: next, More: r.More || next != ""}, nil
	})
}

type Post struct {
	Rich    bool   `json:"-"`
	Task    *Task  `json:"-"`
	Channel string `json:"channel"`
	TS      string `json:"thread_ts,omitempty"`
	Text    string `json:"text"`
}

func (p Post) Validate() error {
	if !channelID.MatchString(p.Channel) {
		return errors.New("expected a Slack conversation ID")
	}
	if p.TS != "" && !timestamp.MatchString(p.TS) {
		return errors.New("expected a parent timestamp")
	}
	if strings.TrimSpace(p.Text) == "" || utf8.RuneCountInString(p.Text) > 4000 {
		return errors.New("message must contain 1–4000 characters")
	}
	return nil
}

func (c *Client) Send(ctx context.Context, p Post) (string, error) {
	if err := p.Validate(); err != nil {
		return "", err
	}
	if err := c.Verify(ctx); err != nil {
		return "", err
	}
	if c.MCP.Matches(p) {
		return c.sendMCP(ctx, p)
	}
	data := map[string]any{"channel": p.Channel, "text": p.Text, "unfurl_links": false, "unfurl_media": false, "mrkdwn": p.Rich}
	if p.Task != nil {
		data["blocks"] = p.Task.blocks()
	}
	if p.TS != "" {
		data["thread_ts"] = p.TS
		data["reply_broadcast"] = false
	}
	var r response
	// The server might already have accepted a timed-out write. Never retry it.
	clear(c.reads.items)
	if err := c.request(ctx, "POST", base+"chat.postMessage", data, &r); err != nil {
		return "", fmt.Errorf("send unconfirmed; check Slack before retrying: %w", err)
	}
	if err := r.check(); err != nil {
		return "", err
	}
	if !timestamp.MatchString(r.TS) {
		return "", errors.New("send unconfirmed; check Slack before retrying")
	}
	return r.TS, nil
}
