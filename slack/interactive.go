package api

import (
	"context"
	"errors"
	"regexp"
	"strings"
)

type Group struct {
	ID     string `json:"id"`
	Handle string `json:"handle"`
	Name   string `json:"name"`
}

func (c *Client) Self() string { return c.self }
func (c *Client) Groups(ctx context.Context) ([]Group, error) {
	r, err := c.call(ctx, "usergroups.list", nil, nil)
	return r.Groups, err
}

var groupID = regexp.MustCompile(`^S[A-Z0-9]{2,31}$`)
var reference = regexp.MustCompile(`(^|[\s(,，。！：\p{Han}])([@#])([\pL\pM\pN_-]+(?:\.[\pL\pM\pN_-]+)*)`)

// Compose expands known handles only. Raw Slack control markup stays escaped.
func (c *Client) Compose(ctx context.Context, text string, refs map[string]string) (string, error) {
	var out strings.Builder
	pos := 0
	for _, m := range reference.FindAllStringSubmatchIndex(text, -1) {
		key := strings.ToLower(text[m[4]:m[7]])
		id := refs[key]
		var token string
		if key[0] == '#' {
			if !channelID.MatchString(id) {
				continue
			}
			token = "<#" + id + ">"
		} else {
			switch key {
			case "@here", "@everyone", "@channel":
				return "", errors.New("broadcasts are disabled")
			}
			if id == "" {
				var err error
				id, err = c.Resolve(ctx, text[m[6]:m[7]])
				if err != nil {
					return "", err
				}
			}
			switch {
			case userID.MatchString(id):
				token = "<@" + id + ">"
			case groupID.MatchString(id):
				token = "<!subteam^" + id + ">"
			default:
				return "", errors.New("ambiguous mention. Choose a person by ID")
			}
		}
		out.WriteString(escape.Replace(text[pos:m[4]]))
		out.WriteString(token)
		pos = m[7]
	}
	out.WriteString(escape.Replace(text[pos:]))
	return out.String(), nil
}

func (m Message) Editable(self string) bool {
	if self == "" || self != m.User || m.Bot != "" || m.Text == "" {
		return false
	}
	for _, block := range m.Blocks {
		if block.Type != "rich_text" {
			return false
		}
	}
	return true
}
func (c *Client) UpdateText(ctx context.Context, channel string, original Message, text string) error {
	if err := (Post{Channel: channel, TS: original.TS, Text: text}).Validate(); err != nil {
		return err
	}
	if err := c.Verify(ctx); err != nil {
		return err
	}
	if !original.Editable(c.self) || !timestamp.MatchString(original.TS) {
		return errors.New("only your own text messages can be edited")
	}
	r, err := c.call(ctx, "chat.update", nil, map[string]any{"channel": channel, "ts": original.TS, "text": text, "link_names": false, "unfurl_links": false, "unfurl_media": false})
	if err != nil {
		return err
	}
	if r.TS != original.TS {
		return errors.New("edit unconfirmed. Refresh before retrying")
	}
	return nil
}
