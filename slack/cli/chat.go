package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/kevmo314/wechat-cli/internal/xslack"
	"github.com/kevmo314/wechat-cli/internal/xslack/console"
	"github.com/spf13/cobra"
)

func (a *App) send(ctx context.Context, text, replyTo string, jsonOut bool) error {
	p, err := a.destination()
	if err != nil {
		return err
	}
	if replyTo != "" {
		p.TS, err = a.active.root(replyTo)
		if err != nil {
			return err
		}
	}
	c, err := a.service()
	if err != nil {
		return err
	}
	p.Text, err = c.Format(ctx, text)
	if err != nil {
		return err
	}
	return a.submit(ctx, p, true, jsonOut)
}

var standardEmoji = []string{"wave", "eyes", "white_check_mark", "+1", "-1", "rocket", "tada", "heart", "fire", "pray", "thinking_face", "joy", "clap", "raised_hands", "hourglass_flowing_sand"}

func (a *App) chatHints(words []string, word string) []console.Hint {
	var h []console.Hint
	add := func(key, desc string) {
		h = append(h, console.Hint{Text: console.Safe(key), Description: console.Safe(desc)})
	}
	if a.chat && len(words) == 0 {
		for _, name := range []string{"stop", "thread", "react", "task", "refresh", "next", "people", "members", "emoji", "pwd"} {
			add("/"+name, "Chat command")
		}
	}
	if len(words) == 1 {
		switch strings.TrimPrefix(words[0], "/") {
		case "cd":
			add("..", "Up")
			add("/", "Channels")
			add("-", "Previous")
			for i, ch := range a.active.page.Channels {
				add(strconv.Itoa(i+1), "#"+ch.Name)
			}
			fallthrough
		case "thread", "react", "unreact", "link", "respond", "reply":
			for i, m := range a.active.page.Messages {
				add(strconv.Itoa(i+1), m.TS)
			}
		}
	}
	if a.chat || (len(words) > 0 && slices.Contains([]string{"send", "say", "dm", "task", "mission", "react", "unreact", "reply", "respond"}, words[0])) {
		if strings.HasPrefix(word, "@") {
			for _, u := range a.active.people {
				if u.Name != "" && strings.HasPrefix(strings.ToLower("@"+u.Name), strings.ToLower(word)) {
					add("@"+u.Name, u.ID)
				}
			}
		}
		if !strings.HasPrefix(word, ":") {
			return h
		}
		for _, list := range [][]string{standardEmoji, a.active.custom} {
			for _, name := range list {
				add(":"+name+":", "Emoji")
			}
		}
	}
	return h
}

func (a *App) addChat(root *cobra.Command, opt *options) {
	add := func(use, desc string, args cobra.PositionalArgs, run func(context.Context, []string) error) *cobra.Command {
		cmd := &cobra.Command{Use: use, Short: desc, Args: args, RunE: func(cmd *cobra.Command, argv []string) error { return run(cmd.Context(), argv) }}
		root.AddCommand(cmd)
		return cmd
	}
	add("pwd", "Show workspace, channel and thread", cobra.NoArgs, func(ctx context.Context, args []string) error {
		fmt.Fprintln(a.Out, a.active.path())
		return nil
	})
	add("ls [public|private|dm|group|all]", "List conversations or messages at this location", cobra.MaximumNArgs(1), func(ctx context.Context, args []string) error {
		return a.move(ctx, "ls", strings.Join(args, ""), *opt)
	})
	add("cd [NUMBER|#channel|ID|..|/|-]", "Enter a channel, thread or parent", cobra.MaximumNArgs(1), func(ctx context.Context, args []string) error {
		return a.move(ctx, "cd", strings.Join(args, ""), *opt)
	}).Aliases = []string{"open"}
	add("chat", "Enter sends to the current channel or thread. /stop exits", cobra.NoArgs, func(ctx context.Context, args []string) error {
		if !a.loop {
			return errors.New("start x_slack, then use NUMBER, ls, cd NUMBER and chat")
		}
		if _, err := a.destination(); err != nil {
			return err
		}
		a.chat = true
		fmt.Fprintln(a.Out, a.Paint("221", "SEND · Enter sends to"), a.active.path(), "· /thread 1 · /react 1 eyes · /refresh · /stop")
		return nil
	})
	add("send TEXT...", "Send now to this channel or thread", cobra.MinimumNArgs(1), func(ctx context.Context, args []string) error {
		return a.send(ctx, strings.Join(args, " "), "", opt.json)
	}).Aliases = []string{"say"}
	add("respond NUMBER TEXT...", "Send now to the selected message's thread", cobra.MinimumNArgs(2), func(ctx context.Context, args []string) error {
		return a.send(ctx, strings.Join(args[1:], " "), args[0], opt.json)
	})
	for _, scope := range []string{"people", "members"} {
		label := "Look up workspace @names and enable completion"
		if scope == "members" {
			label = "Look up @names in the current conversation"
		}
		lookup := add(scope+" [FILTER]", label, cobra.MaximumNArgs(1), func(ctx context.Context, args []string) error {
			c, err := a.service()
			if err != nil {
				return err
			}
			var people []api.User
			if scope == "members" {
				if a.active.last == nil {
					return errors.New("enter a conversation first")
				}
				people, err = c.Members(ctx, a.active.last.Channel, opt.fresh)
			} else {
				people, err = c.People(ctx, opt.fresh)
			}
			if err != nil {
				return err
			}
			a.active.people = people
			filter := strings.ToLower(strings.TrimPrefix(strings.Join(args, ""), "@"))
			matches := []api.User{}
			for _, p := range people {
				label := "@" + p.Name + "  " + p.Profile.Display + "  " + p.RealName + "  " + p.ID
				if strings.Contains(strings.ToLower(label), filter) {
					matches = append(matches, p)
					if !opt.json {
						fmt.Fprintln(a.Out, console.Safe(label))
					}
				}
			}
			if opt.json {
				return json.NewEncoder(a.Out).Encode(matches)
			}
			return nil
		})
		if scope == "people" {
			lookup.Aliases = []string{"users"}
		}
	}
	add("dm [@USER|NUMBER]", "List direct messages or open one by user or list number", cobra.MaximumNArgs(1), func(ctx context.Context, args []string) error {
		if len(args) == 0 {
			return a.move(ctx, "ls", "dm", *opt)
		}
		if _, err := strconv.Atoi(args[0]); err == nil {
			if a.active.last == nil || a.active.last.Kind != "channels" || a.active.last.Types != "im" {
				return errors.New("run dm first to list direct messages")
			}
			return a.move(ctx, "cd", args[0], *opt)
		}
		if !a.explicit {
			return errors.New("select a workspace with use NUMBER or -w first")
		}
		c, err := a.service()
		if err != nil {
			return err
		}
		user, err := c.Resolve(ctx, args[0])
		if err != nil {
			return err
		}
		id, err := c.DM(ctx, user)
		if err != nil {
			return err
		}
		a.active.channels["@"+user] = id
		if user != strings.TrimPrefix(args[0], "@") {
			if names, err := c.People(ctx, false); err == nil {
				a.active.people = names
			}
		}
		return a.move(ctx, "cd", id, *opt)
	})
	for _, op := range []string{"react", "unreact"} {
		add(op+" NUMBER EMOJI", "Add or remove a reaction on a displayed message", cobra.ExactArgs(2), func(ctx context.Context, args []string) error {
			dest, err := a.destination()
			if err != nil {
				return err
			}
			m, err := a.active.message(args[0])
			if err != nil {
				return err
			}
			c, err := a.service()
			if err != nil {
				return err
			}
			name := strings.Trim(args[1], ":")
			if alias := map[string]string{"✅": "white_check_mark", "👀": "eyes", "👍": "+1", "🎉": "tada", "❤️": "heart", "🚀": "rocket"}[name]; alias != "" {
				name = alias
			}
			if err := c.React(ctx, dest.Channel, m.TS, name, op == "unreact"); err != nil {
				return err
			}
			if opt.json {
				return json.NewEncoder(a.Out).Encode(map[string]string{"action": op, "name": name, "ts": m.TS})
			}
			fmt.Fprintln(a.Out, a.Paint("114", op), ":"+name+":", m.TS)
			return nil
		})
	}
	custom := false
	emoji := add("emoji [FILTER]", "List common emoji or load --custom workspace emoji", cobra.MaximumNArgs(1), func(ctx context.Context, args []string) error {
		names := standardEmoji
		if custom {
			c, err := a.service()
			if err != nil {
				return err
			}
			names, err = c.Emoji(ctx)
			if err != nil {
				return err
			}
			a.active.custom = names
		}
		filter := strings.Trim(strings.Join(args, ""), ":")
		matches := []string{}
		for _, name := range names {
			if strings.Contains(name, filter) {
				matches = append(matches, ":"+name+":")
			}
		}
		if opt.json {
			return json.NewEncoder(a.Out).Encode(matches)
		}
		fmt.Fprintln(a.Out, strings.Join(matches, "  "))
		return nil
	})
	emoji.Flags().BoolVar(&custom, "custom", false, "fetch custom workspace emoji")
	add("task @OWNER YYYY-MM-DD TITLE...", "Post a task card in the active channel or thread", cobra.MinimumNArgs(3), func(ctx context.Context, args []string) error {
		p, err := a.destination()
		if err != nil {
			return err
		}
		c, err := a.service()
		if err != nil {
			return err
		}
		card, err := c.TaskPost(ctx, p, args[0], args[1], strings.Join(args[2:], " "))
		if err != nil {
			return err
		}
		return a.submit(ctx, card, true, opt.json)
	}).Aliases = []string{"mission"}
	add("link NUMBER", "Copyable Slack permalink for a displayed message", cobra.ExactArgs(1), func(ctx context.Context, args []string) error {
		m, err := a.active.message(args[0])
		if err != nil {
			return err
		}
		c, err := a.service()
		if err != nil {
			return err
		}
		link, err := c.Link(ctx, a.active.last.Channel, m.TS)
		if err != nil {
			return err
		}
		if opt.json {
			return json.NewEncoder(a.Out).Encode(link)
		}
		fmt.Fprintln(a.Out, console.Safe(link))
		return nil
	})
	add("permissions", "Verify the workspace and check Slack OAuth scopes", cobra.NoArgs, func(ctx context.Context, args []string) error {
		c, err := a.service()
		if err != nil {
			return err
		}
		scopes, err := c.Permissions(ctx)
		if err != nil {
			return err
		}
		if opt.json {
			return json.NewEncoder(a.Out).Encode(scopes)
		}
		if scopes == nil {
			fmt.Fprintln(a.Out, "Workspace verified. Slack did not report scopes.")
			return nil
		}
		fmt.Fprintln(a.Out, a.active.Alias, "· verified · granted scopes do not guarantee channel access")
		for _, item := range [][2]string{{"channels:read", "list public channels"}, {"channels:history", "public messages"}, {"chat:write", "send, reply and task cards"}, {"users:read", "@names and people"}, {"usergroups:read", "@group suggestions"}, {"reactions:write", "add and remove reactions"}, {"emoji:read", "custom emoji"}, {"im:read", "list existing DMs"}, {"im:write", "open new DMs"}, {"im:history", "DM history"}, {"groups:read", "private channel list"}, {"groups:history", "private messages"}} {
			mark := a.Paint("221", "missing")
			if slices.Contains(scopes, item[0]) {
				mark = a.Paint("114", "granted")
			}
			fmt.Fprintf(a.Out, "%s  %-18s %s\n", mark, item[0], item[1])
		}
		fmt.Fprintln(a.Out, "To add scopes, see setup, reinstall the app and login again.")
		return nil
	})
}
