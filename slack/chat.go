package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

type Reaction struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}
type User struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	RealName string `json:"real_name,omitempty"`
	Deleted  bool   `json:"deleted,omitempty"`
	Profile  struct {
		Display string `json:"display_name"`
	} `json:"profile"`
}

var userID = regexp.MustCompile(`^[UW][A-Z0-9]{2,31}$`)
var emojiName = regexp.MustCompile(`^[a-zA-Z0-9_+-]{1,100}(::skin-tone-[2-6])?$`)

func (c *Client) Permissions(ctx context.Context) ([]string, error) {
	if err := c.Verify(ctx); err != nil {
		return nil, err
	}
	if c.scopes == "" {
		return nil, nil
	}
	out := []string{}
	valid := regexp.MustCompile(`^[a-z0-9_.:-]+$`)
	for _, item := range strings.Split(c.scopes, ",") {
		scope := strings.TrimSpace(item)
		if valid.MatchString(scope) {
			out = append(out, scope)
		}
	}
	sort.Strings(out)
	return out, nil
}

func (c *Client) call(ctx context.Context, method string, args url.Values, body any) (response, error) {
	var res response
	if err := c.Verify(ctx); err != nil {
		return res, err
	}
	target := base + method
	verb := "GET"
	if body != nil {
		verb = "POST"
		clear(c.reads.items)
	} else if len(args) > 0 {
		target += "?" + args.Encode()
	}
	if err := c.request(ctx, verb, target, body, &res); err != nil {
		if body != nil {
			return res, fmt.Errorf("change unconfirmed. Check Slack before retrying: %w", err)
		}
		return res, err
	}
	return res, res.check()
}

func (c *Client) People(ctx context.Context, fresh bool) ([]User, error) {
	return c.directory.get("team", fresh, 5*time.Minute, func() ([]User, error) {
		items := []User{}
		q := url.Values{"limit": {"200"}}
		seen := map[string]bool{}
		for {
			r, err := c.call(ctx, "users.list", q, nil)
			if err != nil {
				return nil, err
			}
			if r.Users == nil {
				return nil, errors.New("missing Slack user list")
			}
			for _, u := range r.Users {
				if !u.Deleted && userID.MatchString(u.ID) {
					items = append(items, u)
				}
			}
			cursor := r.Metadata.Next
			if cursor == "" {
				return items, nil
			}
			if seen[cursor] || len(seen) >= 99 {
				return nil, errors.New("incomplete workspace directory. Use @USER_ID")
			}
			seen[cursor] = true
			q.Set("cursor", cursor)
		}
	})
}
func (c *Client) Members(ctx context.Context, channel string, fresh bool) ([]User, error) {
	if !channelID.MatchString(channel) {
		return nil, errors.New("select a conversation first")
	}
	return c.directory.get("members:"+channel, fresh, time.Minute, func() ([]User, error) {
		users, err := c.People(ctx, fresh)
		if err != nil {
			return nil, err
		}
		byID := make(map[string]User, len(users))
		for _, u := range users {
			byID[u.ID] = u
		}
		list := []User{}
		q := url.Values{"channel": {channel}, "limit": {"200"}}
		seen := map[string]bool{}
		for {
			var r struct {
				response
				IDs []string `json:"members"`
			}
			if err := c.request(ctx, "GET", base+"conversations.members?"+q.Encode(), nil, &r); err != nil {
				return nil, err
			}
			if err := r.check(); err != nil {
				return nil, err
			}
			if r.IDs == nil {
				return nil, errors.New("missing conversation members")
			}
			for _, id := range r.IDs {
				if u, ok := byID[id]; ok {
					list = append(list, u)
				}
			}
			next := r.Metadata.Next
			if next == "" {
				return list, nil
			}
			if seen[next] || len(seen) >= 99 {
				return nil, errors.New("incomplete member list")
			}
			seen[next] = true
			q.Set("cursor", next)
		}
	})
}
func (c *Client) Resolve(ctx context.Context, name string) (string, error) {
	key := strings.TrimPrefix(name, "@")
	if userID.MatchString(key) {
		return key, nil
	}
	if key == "" || strings.ContainsAny(key, "<>@") {
		return "", errors.New("expected @handle or @USER_ID")
	}
	switch strings.ToLower(key) {
	case "channel", "everyone", "here":
		return "", errors.New("broadcasts are disabled. Use an individual @handle")
	}
	users, err := c.People(ctx, false)
	if err != nil {
		return "", err
	}
	id := ""
	for _, u := range users {
		if strings.EqualFold(key, u.Name) || strings.EqualFold(key, u.Profile.Display) || strings.EqualFold(key, u.RealName) {
			if id != "" && id != u.ID {
				return "", errors.New("ambiguous name. Use @USER_ID from people")
			}
			id = u.ID
		}
	}
	if id == "" {
		return "", errors.New("unknown @name. Check people or use @USER_ID")
	}
	return id, nil
}

var mention = regexp.MustCompile(`(^|[\s(,，。！：\p{Han}])@([\pL\pM\pN_-]+(?:\.[\pL\pM\pN_-]+)*)`)
var escape = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")

func (c *Client) Format(ctx context.Context, text string) (string, error) {
	var result strings.Builder
	pos := 0
	for _, m := range mention.FindAllStringSubmatchIndex(text, -1) {
		id, err := c.Resolve(ctx, text[m[4]:m[5]])
		if err != nil {
			return "", err
		}
		result.WriteString(escape.Replace(text[pos : m[4]-1]))
		result.WriteString("<@" + id + ">")
		pos = m[5]
	}
	result.WriteString(escape.Replace(text[pos:]))
	return result.String(), nil
}

func (c *Client) DM(ctx context.Context, handle string) (string, error) {
	user, err := c.Resolve(ctx, handle)
	if err != nil {
		return "", err
	}
	scopes, err := c.Permissions(ctx)
	if err != nil {
		return "", err
	}
	if slices.Contains(scopes, "im:read") && !slices.Contains(scopes, "im:write") {
		q := Query{Kind: "channels", Types: "im", Limit: 100}
		seen := map[string]bool{}
		for {
			page, err := c.Read(ctx, q, false)
			if err != nil {
				return "", err
			}
			for _, ch := range page.Channels {
				if ch.User == user && channelID.MatchString(ch.ID) && strings.HasPrefix(ch.ID, "D") {
					return ch.ID, nil
				}
			}
			if page.Next == "" {
				return "", errors.New("no existing DM found. New DMs require im:write")
			}
			if seen[page.Next] || len(seen) >= 99 {
				return "", errors.New("incomplete direct conversation list")
			}
			seen[page.Next] = true
			q.Cursor = page.Next
		}
	}
	r, err := c.call(ctx, "conversations.open", nil, map[string]string{"users": user})
	if err != nil {
		return "", err
	}
	var ch Channel
	if json.Unmarshal(r.Channel, &ch) != nil || !channelID.MatchString(ch.ID) || !strings.HasPrefix(ch.ID, "D") {
		return "", errors.New("invalid direct conversation")
	}
	return ch.ID, nil
}
func (c *Client) Emoji(ctx context.Context) ([]string, error) {
	r, err := c.call(ctx, "emoji.list", nil, nil)
	if err != nil {
		return nil, err
	}
	names := []string{}
	for name := range r.Emoji {
		if emojiName.MatchString(name) {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names, nil
}
func (c *Client) React(ctx context.Context, channel, ts, name string, remove bool) error {
	if !channelID.MatchString(channel) || !timestamp.MatchString(ts) {
		return errors.New("invalid reaction target")
	}
	name = strings.Trim(name, ":")
	if !emojiName.MatchString(name) {
		return errors.New("use an emoji name such as eyes or :+1:")
	}
	method := "reactions.add"
	if remove {
		method = "reactions.remove"
	}
	_, err := c.call(ctx, method, nil, map[string]string{"channel": channel, "timestamp": ts, "name": name})
	return err
}
func (c *Client) Link(ctx context.Context, channel, ts string) (string, error) {
	if !channelID.MatchString(channel) || !timestamp.MatchString(ts) {
		return "", errors.New("invalid link target")
	}
	r, err := c.call(ctx, "chat.getPermalink", url.Values{"channel": {channel}, "message_ts": {ts}}, nil)
	if err != nil {
		return "", err
	}
	if _, _, err := ThreadRef([]string{r.Permalink}); err != nil {
		return "", err
	}
	return r.Permalink, nil
}

// Task cards are messages. A reply stays attached to the root thread.
type Task struct{ Owner, Due, Title string }

func (c *Client) TaskPost(ctx context.Context, p Post, owner, due, title string) (Post, error) {
	if _, err := time.Parse(time.DateOnly, due); err != nil {
		return Post{}, errors.New("use task @name YYYY-MM-DD title")
	}
	title = strings.TrimSpace(title)
	if title == "" || utf8.RuneCountInString(title) > 140 {
		return Post{}, errors.New("task title must contain 1–140 characters")
	}
	id, err := c.Resolve(ctx, owner)
	if err != nil {
		return Post{}, err
	}
	p.Task = &Task{Owner: id, Due: due, Title: title}
	p.Rich = true
	p.Text = "☐ " + escape.Replace(title) + " · <@" + id + "> · due " + due
	return p, p.Validate()
}
func (t *Task) blocks() []any {
	field := func(label, value string) map[string]any {
		return map[string]any{"type": "mrkdwn", "text": "*" + label + "*\n" + value, "verbatim": true}
	}
	return []any{
		map[string]any{"type": "header", "text": map[string]any{"type": "plain_text", "text": "☐ " + t.Title, "emoji": true}},
		map[string]any{"type": "section", "fields": []any{field("Owner", "<@"+t.Owner+">"), field("Due", t.Due)}},
		map[string]any{"type": "context", "elements": []any{map[string]any{"type": "plain_text", "text": "Open · Reply with updates · React ✅ when done"}}},
	}
}
