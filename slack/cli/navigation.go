package cli

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/kevmo314/wechat-cli/internal/xslack"
	"github.com/kevmo314/wechat-cli/internal/xslack/console"
)

func (a *App) index(i int) string { return a.Paint("221", fmt.Sprintf("%2d", i+1)) }
func (s *session) path() string {
	path := "/" + s.Alias
	if s.last == nil || s.last.Channel == "" {
		return path + "/"
	}
	name := s.last.Channel
	for label, id := range s.channels {
		if id == name {
			if strings.HasPrefix(label, "@") {
				label = "@" + strings.TrimPrefix(s.author(label[1:]), "@")
			}
			name = label
			break
		}
	}
	path += "/" + name
	if s.last.TS != "" {
		path += "/thread/" + s.last.TS
	}
	return path
}
func (s *session) author(id string) string {
	for _, u := range s.people {
		if u.ID == id && u.Name != "" && console.Safe(u.Name) == u.Name && !strings.ContainsAny(u.Name, "\t\n ") {
			return "@" + u.Name
		}
	}
	return id
}

var userRef = regexp.MustCompile(`<@([UW][A-Z0-9]+)>`)

func (s *session) renderText(text string) string {
	text = userRef.ReplaceAllStringFunc(text, func(token string) string {
		id := token[2 : len(token)-1]
		if name := s.author(id); name != id {
			return name
		}
		return "@" + id
	})
	return strings.NewReplacer("&amp;", "&", "&gt;", ">", "&lt;", "<").Replace(text)
}

func (s *session) message(raw string) (api.Message, error) {
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 || n > len(s.page.Messages) || s.last == nil || s.last.Channel == "" {
		return api.Message{}, errors.New("choose a displayed message number")
	}
	return s.page.Messages[n-1], nil
}
func (s *session) root(raw string) (string, error) {
	m, err := s.message(raw)
	if err != nil {
		return "", err
	}
	ts := m.ThreadTS
	if ts == "" {
		ts = m.TS
	}
	if ts == "" {
		return "", errors.New("message has no timestamp")
	}
	return ts, nil
}
func channelTypes(ctx context.Context, c *api.Client) (string, error) {
	scopes, err := c.Permissions(ctx)
	if err != nil {
		return "", err
	}
	if slices.Contains(scopes, "groups:read") {
		if slices.Contains(scopes, "channels:read") {
			return "public_channel,private_channel", nil
		}
		return "private_channel", nil
	}
	return "public_channel", nil
}

var conversationID = regexp.MustCompile(`^[CGD][A-Z0-9]{2,31}$`)

func (a *App) findChannel(ctx context.Context, raw string, fresh bool) (string, error) {
	if conversationID.MatchString(raw) {
		return raw, nil
	}
	name := strings.ToLower(strings.TrimPrefix(raw, "#"))
	if name == "" || strings.ContainsAny(name, " \t\n") {
		return "", errors.New("expected a channel name or ID")
	}
	if id := a.active.channels["#"+name]; id != "" && !fresh {
		return id, nil
	}
	c, err := a.service()
	if err != nil {
		return "", err
	}
	types, err := channelTypes(ctx, c)
	if err != nil {
		return "", err
	}
	q := api.Query{Kind: "channels", Types: types, Limit: 100}
	seen := map[string]bool{}
	for {
		p, err := c.Read(ctx, q, fresh)
		if err != nil {
			return "", err
		}
		for _, ch := range p.Channels {
			if strings.EqualFold(ch.Name, name) && conversationID.MatchString(ch.ID) {
				a.active.channels["#"+name] = ch.ID
				return ch.ID, nil
			}
		}
		if p.Next == "" {
			return "", errors.New("channel not visible in this workspace. Check ws, permissions and membership")
		}
		if seen[p.Next] {
			return "", errors.New("repeated channel cursor")
		}
		seen[p.Next] = true
		q.Cursor = p.Next
	}
}

func (a *App) move(ctx context.Context, op, target string, opt options) error {
	s := a.active
	q := api.Query{Kind: "channels", Limit: 100}
	switch {
	case op == "ls" && target != "":
		switch target {
		case "public":
			q.Types = "public_channel"
		case "private":
			q.Types = "private_channel"
		case "dm", "dms":
			q.Types = "im"
		case "group":
			q.Types = "mpim"
		case "all":
			q.Types = "public_channel,private_channel,im,mpim"
		default:
			return errors.New("use ls public, private, dm, group or all")
		}
	case op == "ls" || target == ".":
		if s.last != nil {
			q = *s.last
		}
	case target == "-":
		if s.previous == nil {
			return errors.New("no previous location")
		}
		q = *s.previous
	case target == "/" || target == ".." || target == "":
		if target == ".." && s.last != nil && s.last.TS != "" {
			q = api.Query{Kind: "history", Channel: s.last.Channel, Limit: 15}
		} else if target == ".." && s.listing != nil {
			q = *s.listing
		}
	default:
		if n, err := strconv.Atoi(target); err == nil {
			if s.last != nil && s.last.Channel != "" {
				root, err := s.root(target)
				if err != nil {
					return err
				}
				return a.display(ctx, api.Query{Kind: "thread", Channel: s.last.Channel, TS: root, Limit: 15}, opt)
			}
			if n <= 0 || n > len(s.page.Channels) {
				return errors.New("choose a number from ls")
			}
			target = s.page.Channels[n-1].ID
		}
		ch, err := a.findChannel(ctx, target, opt.fresh)
		if err != nil {
			return err
		}
		q = api.Query{Kind: "history", Channel: ch, Limit: 15}
	}
	return a.display(ctx, q, opt)
}

func (a *App) destination() (api.Post, error) {
	if !a.explicit {
		return api.Post{}, errors.New("choose a workspace with use NUMBER or -w NUMBER first")
	}
	q := a.active.last
	if q == nil || q.Channel == "" {
		return api.Post{}, errors.New("use ls and cd NUMBER to select a conversation")
	}
	return api.Post{Channel: q.Channel, TS: q.TS, Rich: true}, nil
}

func (a *App) handleLine(ctx context.Context, line string) (bool, error) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return true, nil
	}
	if a.chat {
		if trimmed == "/stop" || trimmed == "/exit" || trimmed == "stop" {
			a.chat = false
			fmt.Fprintln(a.Out, "Command mode ·", a.active.path())
			return true, nil
		}
		if strings.HasPrefix(trimmed, "/") {
			before := a.active
			a.chat = false
			args, err := console.Split(trimmed[1:])
			if err != nil {
				return true, err
			}
			if len(args) == 0 {
				return true, errors.New("use /stop to leave chat")
			}
			// Only stay in chat for commands with a visible conversation target.
			a.chat = slices.Contains([]string{"react", "unreact", "task", "mission", "people", "members", "emoji", "link", "reply", "respond", "send", "pwd", "ls", "thread", "next", "refresh", "cd"}, args[0])
			for _, arg := range args {
				if strings.HasPrefix(arg, "-w") || strings.HasPrefix(arg, "--workspace") {
					a.chat = false
				}
			}
			if err := a.Execute(ctx, args); err != nil {
				a.chat = false
				return true, err
			}
			if _, err := a.destination(); err != nil || before != a.active {
				a.chat = false
			}
			return true, nil
		}
		if err := a.send(ctx, line, "", false); err != nil {
			a.chat = false
			return true, err
		}
		return true, nil
	}
	switch trimmed {
	case "..", "/", "-":
		return true, a.Execute(ctx, []string{"cd", trimmed})
	}
	if _, err := strconv.Atoi(trimmed); err == nil {
		return true, a.Execute(ctx, []string{"cd", trimmed})
	}
	return false, nil
}
