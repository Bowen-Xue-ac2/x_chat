package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/kevmo314/wechat-cli/internal/xslack"
	"github.com/kevmo314/wechat-cli/internal/xslack/console"
	"github.com/spf13/cobra"
)

func (a *App) display(ctx context.Context, q api.Query, opt options) error {
	c, err := a.service()
	if err != nil {
		return err
	}
	if q.Kind == "channels" && q.Types == "" {
		q.Types, err = channelTypes(ctx, c)
		if err != nil {
			return err
		}
	}
	page, err := c.Read(ctx, q, opt.fresh)
	if err != nil {
		return err
	}
	s := a.active
	if s.last != nil && (q.Channel != s.last.Channel || q.TS != s.last.TS) {
		s.previous = s.last
	}
	if q.Kind == "channels" {
		s.listing = &q
	}
	if !opt.json && q.Kind == "channels" && strings.Contains(q.Types, "im") && s.people == nil {
		if scopes, _ := c.Permissions(ctx); slices.Contains(scopes, "users:read") {
			if people, err := c.People(ctx, false); err == nil {
				s.people = people
			}
		}
	}
	s.page = page
	s.last = &q
	s.next = page.Next
	for _, ch := range page.Channels {
		if ch.Name == "" && ch.User != "" && ch.User == console.Safe(ch.User) && !strings.ContainsAny(ch.User, " \n\t") {
			s.channels["@"+ch.User] = ch.ID
		}
		if ch.Name != "" && ch.Name == console.Safe(ch.Name) && !strings.ContainsAny(ch.Name, " \t\n") {
			s.channels["#"+ch.Name] = ch.ID
		}
	}
	if opt.json {
		return json.NewEncoder(a.Out).Encode(page)
	}
	if a.loop {
		fmt.Fprintln(a.Out, a.Paint("114", s.path()))
	}
	for i, ch := range page.Channels {
		name := "#" + ch.Name
		if ch.Name == "" {
			name = "@" + strings.TrimPrefix(s.author(ch.User), "@")
		}
		marker := ""
		if ch.Private {
			marker = a.Paint("221", " private")
		}
		fmt.Fprintf(a.Out, "%s  %s%s  %s\n", a.index(i), a.Paint("81", console.Safe(name)), marker, a.Paint("147", console.Safe(ch.ID)))
	}
	for i, m := range page.Messages {
		who := m.User
		if who == "" {
			who = m.Bot
		}
		marker := ""
		if m.Replies > 0 {
			marker = a.Paint("221", fmt.Sprintf("  ↳ %d", m.Replies))
		}
		if m.ThreadTS != "" && m.ThreadTS != m.TS {
			marker = a.Paint("147", "  ↳ "+console.Safe(m.ThreadTS))
		}
		for _, r := range m.Reactions {
			marker += a.Paint("114", fmt.Sprintf("  :%s: %d", console.Safe(r.Name), r.Count))
		}
		fmt.Fprintf(a.Out, "%s  %s  %s%s\n    %s\n", a.index(i), a.Paint("81", console.Safe(s.author(who))), a.Paint("147", console.Safe(m.TS)), marker, strings.ReplaceAll(console.Safe(s.renderText(m.Text)), "\n", "\n    "))
	}
	if len(page.Channels)+len(page.Messages) == 0 {
		fmt.Fprintln(a.Out, "No results on this page.")
	}
	if a.loop && a.TTY {
		hint := "cd NUMBER to enter · ls private · ls dm · ls all · next"
		if q.Channel != "" {
			hint = "members · send TEXT · chat · thread N · react N eyes · task · .. · refresh"
			if a.chat {
				hint = "Enter sends · /members · /thread N · /react N eyes · /task · /cd .. · /refresh · /stop"
			}
		}
		fmt.Fprintln(a.Out, a.Paint("117", "  "+hint))
	}
	if page.Next != "" {
		if a.loop {
			if a.chat && q.Channel != "" {
				fmt.Fprintln(a.Err, "More results · /next")
			} else {
				fmt.Fprintln(a.Err, "More results · next")
			}
		} else {
			fmt.Fprintln(a.Err, "--cursor", console.Safe(page.Next))
		}
	} else if page.More {
		fmt.Fprintln(a.Err, "Slack reports more items without a cursor. Results may be incomplete.")
	}
	return nil
}

func (a *App) repl(ctx context.Context, root *cobra.Command, start string) error {
	a.loop = true
	defer func() { a.loop = false; a.chat = false }()
	prefix := func() string {
		title := "x_slack"
		if a.demo {
			title += " / demo"
		}
		if a.chat {
			title += " · SEND"
		}
		return title + " " + a.active.path()
	}
	if a.TTY {
		fmt.Fprintf(a.Out, "%s  %s  %s\n", a.Paint("81", "x_slack"), a.Paint("147", fmt.Sprintf("%d workspaces", len(a.sessions))), a.Paint("221", "Tab · ↑↓ · help · exit"))
		a.workspaceList()
		fmt.Fprintln(a.Out, "  ws  ·  ls  ·  cd #channel  ·  dm  ·  chat  ·  /stop")
	}
	if start != "" {
		if err := a.move(ctx, "cd", start, options{}); err != nil {
			return err
		}
	}
	streams := a.Streams
	streams.RawLine = func(line string) (bool, error) { return a.handleLine(ctx, line) }
	return streams.Loop(prefix, func(words []string, word string) []console.Hint {
		var h []console.Hint
		h = append(h, a.chatHints(words, word)...)
		if a.chat {
			return h
		}
		if len(words) == 0 {
			for _, c := range root.Commands() {
				if c.IsAvailableCommand() {
					h = append(h, console.Hint{Text: c.Name(), Description: c.Short})
				}
			}
			return append(h, console.Hint{Text: "exit", Description: "Close session"})
		}
		if len(words) != 1 {
			return h
		}
		switch words[0] {
		case "use", "switch", "login", "-w", "--workspace":
			for _, s := range a.sessions {
				h = append(h, console.Hint{Text: s.Alias, Description: s.Team})
			}
		case "cd", "history", "thread", "post", "reply":
			for name, id := range a.active.channels {
				h = append(h, console.Hint{Text: name, Description: console.Safe(id)})
			}
			sort.Slice(h, func(i, j int) bool { return h[i].Text < h[j].Text })
		}
		return h
	}, func(args []string) error { return a.Execute(ctx, args) })
}
