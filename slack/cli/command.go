package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/kevmo314/wechat-cli/internal/xslack"
	"github.com/kevmo314/wechat-cli/internal/xslack/console"
	"github.com/spf13/cobra"
)

type App struct {
	console.Streams
	Credentials          console.Credentials
	Transport            http.RoundTripper
	Workspaces           func() ([]Workspace, error)
	sessions             []*session
	active               *session
	explicit, loop, demo bool
	chat                 bool
}
type options struct {
	json, fresh, demo bool
	alias             string
}

func New(s console.Streams) *App {
	return &App{Streams: s, Credentials: console.Keychain(), Workspaces: loadWorkspaces}
}
func (a *App) Execute(ctx context.Context, args []string) error {
	root := a.command()
	root.SetArgs(args)
	root.SetIn(a.In)
	root.SetOut(a.Out)
	root.SetErr(a.Err)
	return root.ExecuteContext(ctx)
}

func (a *App) command() *cobra.Command {
	var opt options
	root := &cobra.Command{Use: "x_chat slack", Short: "Conversations and threads across Slack workspaces", Version: api.Version, SilenceErrors: true, SilenceUsage: true, Args: cobra.NoArgs}
	root.CompletionOptions.DisableDefaultCmd = true
	var plain bool
	root.PersistentFlags().BoolVar(&plain, "no-color", false, "disable the interactive theme for this session")
	root.PersistentFlags().BoolVar(&opt.demo, "demo", a.demo, "use two in-memory example workspaces")
	root.PersistentFlags().StringVarP(&opt.alias, "workspace", "w", "", "select a workspace by number, alias or team ID")
	root.PersistentFlags().BoolVar(&opt.json, "json", false, "structured output for reads and posts")
	root.PersistentFlags().BoolVar(&opt.fresh, "fresh", false, "bypass the session read cache")
	root.PersistentPreRunE = func(cmd *cobra.Command, _ []string) error {
		if plain {
			a.Color = false
		}
		if cmd.Name() == "help" {
			return nil
		}
		return a.configure(opt.demo, opt.alias)
	}
	var start string
	var line bool
	root.Flags().BoolVar(&line, "line", false, "use the line-oriented command prompt")
	root.Flags().StringVarP(&start, "channel", "c", "", "open a conversation by name or ID at startup")
	root.RunE = func(cmd *cobra.Command, _ []string) error {
		if a.loop {
			return cmd.Help()
		}
		if a.TTY && !line && !opt.json {
			return a.repl(cmd.Context(), root, start)
		}
		return a.repl(cmd.Context(), root, start)
	}
	add := func(use, desc string, args cobra.PositionalArgs, run func(*cobra.Command, []string) error) *cobra.Command {
		cmd := &cobra.Command{Use: use, Short: desc, Args: args, RunE: run}
		root.AddCommand(cmd)
		return cmd
	}
	add("workspaces", "Show workspace numbers and local login status", cobra.NoArgs, func(cmd *cobra.Command, _ []string) error {
		if !opt.json {
			a.workspaceList()
			return nil
		}
		var items []Workspace
		for _, s := range a.sessions {
			items = append(items, s.Workspace)
		}
		return json.NewEncoder(a.Out).Encode(items)
	}).Aliases = []string{"ws"}
	add("use WORKSPACE", "Switch by number or alias, e.g. use 2", cobra.ExactArgs(1), func(cmd *cobra.Command, args []string) error {
		if !a.loop {
			return errors.New("run x_slack -w NAME or use NAME inside x_slack")
		}
		if err := a.choose(args[0]); err != nil {
			return err
		}
		fmt.Fprintln(a.Out, "Workspace", a.active.Alias, "·", a.localStatus(a.active))
		return nil
	}).Aliases = []string{"switch"}
	add("status", "Check local credentials without connecting", cobra.NoArgs, func(cmd *cobra.Command, _ []string) error {
		if a.demo {
			fmt.Fprintln(a.Out, "Demo · offline")
			return nil
		}
		if _, err := a.service(); err != nil {
			return err
		}
		fmt.Fprintln(a.Out, a.active.Alias, "· credential found · not checked online")
		return nil
	})
	add("setup", "Show how to get and store Slack tokens", cobra.NoArgs, func(cmd *cobra.Command, _ []string) error {
		a.workspaceList()
		fmt.Fprintln(a.Out, loginGuide)
		return nil
	})
	add("login [WORKSPACE]", "Sign in by number or alias, e.g. login 1", cobra.MaximumNArgs(1), func(cmd *cobra.Command, args []string) error {
		if opt.alias != "" && len(args) > 0 {
			return errors.New("choose one workspace using login NAME or -w NAME")
		}
		return a.login(cmd.Context(), args)
	}).Long = loginGuide
	for _, spec := range []struct {
		use, desc string
		args      cobra.PositionalArgs
		limit     int
	}{
		{"channels", "List available conversations", cobra.NoArgs, 100},
		{"history [CHANNEL]", "Read recent messages", cobra.MaximumNArgs(1), 15},
		{"thread NUMBER | CHANNEL PARENT_TS | LINK", "Read a thread, including its parent", cobra.RangeArgs(1, 2), 15},
	} {
		var q api.Query
		cmd := add(spec.use, spec.desc, spec.args, func(cmd *cobra.Command, args []string) error {
			q.Kind = cmd.Name()
			if q.Kind == "history" && len(args) == 0 {
				if a.active.last == nil || a.active.last.Channel == "" {
					return errors.New("choose a channel with ls and cd NUMBER")
				}
				q.Channel = a.active.last.Channel
			} else if q.Kind == "thread" && len(args) == 1 && !strings.HasPrefix(args[0], "https://") {
				parent, err := a.active.root(args[0])
				if err != nil {
					return err
				}
				q.Channel = a.active.last.Channel
				q.TS = parent
			} else if len(args) > 0 {
				ch, err := a.active.channel(args[0])
				if err != nil {
					return err
				}
				if q.Kind == "history" {
					q.Channel = ch
				} else {
					q.Channel, q.TS, err = api.ThreadRef(append([]string{ch}, args[1:]...))
					if err != nil {
						return err
					}
				}
			}
			return a.display(cmd.Context(), q, opt)
		})
		cmd.Flags().IntVarP(&q.Limit, "limit", "n", spec.limit, "results per request (1–200, Slack may cap this)")
		cmd.Flags().StringVar(&q.Cursor, "cursor", "", "next_cursor from the previous response")
		if cmd.Name() == "channels" {
			cmd.Flags().StringVar(&q.Types, "types", "", "comma-separated public_channel,private_channel,im,mpim")
		}
	}
	for _, name := range []string{"next", "refresh"} {
		desc := "Fetch the next page for this workspace"
		if name == "refresh" {
			desc = "Reload the last read in this workspace"
		}
		add(name, desc, cobra.NoArgs, func(cmd *cobra.Command, _ []string) error {
			s := a.active
			if s.last == nil {
				return errors.New("open channels, history or a thread first")
			}
			q := *s.last
			if name == "next" {
				if s.next == "" {
					return errors.New("no next page")
				}
				q.Cursor = s.next
			} else {
				opt.fresh = true
			}
			return a.display(cmd.Context(), q, opt)
		})
	}
	for _, spec := range []struct {
		use, desc string
		n         int
	}{
		{"post CHANNEL TEXT...", "Preview a message in a conversation", 2},
		{"reply NUMBER TEXT... | CHANNEL PARENT_TS TEXT...", "Send to a numbered thread, or preview with a channel and timestamp", 3},
	} {
		var apply bool
		cmd := add(spec.use, spec.desc, cobra.MinimumNArgs(2), func(cmd *cobra.Command, args []string) error {
			if spec.n == 3 {
				if _, err := strconv.Atoi(args[0]); err == nil {
					return a.send(cmd.Context(), strings.Join(args[1:], " "), args[0], opt.json)
				}
				if len(args) < 3 {
					return errors.New("use reply NUMBER TEXT or reply CHANNEL PARENT_TS TEXT")
				}
			}
			channel, err := a.active.channel(args[0])
			if err != nil {
				return err
			}
			post := api.Post{Channel: channel, Text: strings.Join(args[spec.n-1:], " ")}
			if spec.n == 3 {
				post.TS = args[1]
			}
			if err := post.Validate(); err != nil {
				return err
			}
			return a.submit(cmd.Context(), post, apply, opt.json)
		})
		cmd.Flags().BoolVar(&apply, "apply", false, "send to the explicitly selected workspace")
	}
	a.addChat(root, &opt)
	return root
}

func (a *App) submit(ctx context.Context, post api.Post, apply, jsonOut bool) error {
	alias := a.active.Alias
	if !apply {
		if jsonOut {
			return json.NewEncoder(a.Out).Encode(map[string]any{"workspace": alias, "preview": post})
		}
		fmt.Fprintln(a.Out, a.Paint("221", "Preview"), alias, post.Channel, post.TS)
		if a.active.MCP.Matches(post) {
			fmt.Fprintln(a.Out, "Slack MCP · Slack adds a Sent using attribution")
		}
		fmt.Fprintln(a.Out, console.Safe(post.Text))
		fmt.Fprintln(a.Out, "Preview only · select the workspace and add --apply to send.")
		return nil
	}
	if !a.explicit {
		return errors.New("choose the destination with -w NAME or use NAME before sending")
	}
	c, err := a.service()
	if err != nil {
		return err
	}
	ts, err := c.Send(ctx, post)
	if err != nil {
		return err
	}
	if jsonOut {
		return json.NewEncoder(a.Out).Encode(map[string]string{"workspace": alias, "ts": ts})
	}
	s := a.active
	if post.Rich && s.last != nil && s.last.Channel == post.Channel && s.last.TS == post.TS {
		s.page.Messages = append(s.page.Messages, api.Message{TS: ts, ThreadTS: post.TS, Text: post.Text})
		fmt.Fprintln(a.Out, a.index(len(s.page.Messages)-1), a.Paint("114", "Sent"), s.path(), ts)
	} else {
		fmt.Fprintln(a.Out, a.Paint("114", "Sent"), alias, post.Channel, post.TS, ts)
	}
	return nil
}
