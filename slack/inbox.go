package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"strings"
)

// Joined excludes channels to which the user has not subscribed.
func (c *Client) Joined(ctx context.Context) ([]Channel, error) {
	scopes, err := c.Permissions(ctx)
	if err != nil {
		return nil, err
	}
	types := []string{}
	for _, t := range []struct{ scope, typ string }{{"channels:read", "public_channel"}, {"groups:read", "private_channel"}, {"im:read", "im"}, {"mpim:read", "mpim"}} {
		if len(scopes) == 0 || slices.Contains(scopes, t.scope) {
			types = append(types, t.typ)
		}
	}
	if len(types) == 0 {
		return nil, errors.New("Slack: no conversation read scope")
	}
	q := url.Values{"types": {strings.Join(types, ",")}, "limit": {"200"}, "exclude_archived": {"true"}}
	seen := map[string]bool{}
	var out []Channel
	for {
		res, e := c.call(ctx, "users.conversations", q, nil)
		if e != nil {
			return nil, e
		}
		if res.Channels == nil {
			return nil, errors.New("Slack: invalid conversation list")
		}
		for _, ch := range res.Channels {
			if channelID.MatchString(ch.ID) && !ch.Archived {
				out = append(out, ch)
			}
		}
		next := res.Metadata.Next
		if next == "" {
			return out, nil
		}
		if seen[next] || len(seen) >= 100 {
			return nil, errors.New("incomplete conversation list")
		}
		seen[next] = true
		q.Set("cursor", next)
	}
}

func (c *Client) Info(ctx context.Context, id string) (Channel, error) {
	if !channelID.MatchString(id) {
		return Channel{}, errors.New("invalid conversation ID")
	}
	res, e := c.call(ctx, "conversations.info", url.Values{"channel": {id}}, nil)
	if e != nil {
		return Channel{}, e
	}
	var ch Channel
	if json.Unmarshal(res.Channel, &ch) != nil || ch.ID != id {
		return Channel{}, errors.New("invalid Slack conversation")
	}
	return ch, nil
}

type Match struct {
	Message
	Channel Channel `json:"channel"`
}

// Search is only called for explicit remote searches. Local queries stay local.
func (c *Client) Search(ctx context.Context, query string) ([]Match, error) {
	scopes, e := c.Permissions(ctx)
	if e != nil {
		return nil, e
	}
	if len(scopes) > 0 && !slices.Contains(scopes, "search:read") {
		return nil, errors.New("Slack search:read unavailable")
	}
	var reply struct {
		OK       bool   `json:"ok"`
		Error    string `json:"error"`
		Messages struct {
			Matches []Match `json:"matches"`
		} `json:"messages"`
	}
	q := url.Values{"query": {query}, "count": {"100"}, "sort": {"timestamp"}, "sort_dir": {"desc"}}
	if err := c.request(ctx, "GET", base+"search.messages?"+q.Encode(), nil, &reply); err != nil {
		return nil, err
	}
	if !reply.OK {
		return nil, (response{Error: reply.Error}).check()
	}
	hits := []Match{}
	for _, hit := range reply.Messages.Matches {
		if channelID.MatchString(hit.Channel.ID) && timestamp.MatchString(hit.TS) {
			hits = append(hits, hit)
		}
	}
	return hits, nil
}
