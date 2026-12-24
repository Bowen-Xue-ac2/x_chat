package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/kevmo314/wechat-cli/internal/xslack"
)

const loginGuide = `Sign in once for each workspace
  1  Open https://api.slack.com/apps and choose your Slack app for the workspace.
     If needed, create an app from scratch or ask your workspace admin.
  2  In OAuth & Permissions, add User Token Scopes for public channels
     channels:read and channels:history. Add chat:write for messages and tasks,
     users:read for @names, usergroups:read for groups, reactions:write for
     reactions, emoji:read for custom
     emoji, im:write and im:history for DMs. Grant only the features you need.
  3  Install or reinstall the app to the correct workspace. Copy its User OAuth Token.
  4  Run x_slack login 1 (then x_slack login 2 for the other workspace).
     Paste the workspace's token only at the hidden prompt. Never use a password.
  5  Run x_slack -w 2 permissions, then x_slack -w 2.
     Select a conversation with Ctrl+K. Press i to write or ? for help.`

func (a *App) localStatus(s *session) string {
	if a.demo {
		return a.Paint("147", "offline demo")
	}
	if s.client != nil && s.client.Verified() {
		return a.Paint("114", "verified")
	}
	if _, err := a.Credentials.Token(s.Team, s.variable()); err != nil {
		return a.Paint("221", "login needed")
	}
	return a.Paint("117", "token available")
}

func (a *App) workspaceList() {
	for i, s := range a.sessions {
		mark := " "
		if s == a.active {
			mark = a.Paint("114", "›")
		}
		fmt.Fprintf(a.Out, "%s %s  %s  %s  %s\n", mark, a.Paint("221", fmt.Sprintf("%d", i+1)), a.Paint("81", s.Alias), a.Paint("147", s.Team), a.localStatus(s))
	}
	if !a.demo {
		prefix := "x_slack "
		if a.loop {
			prefix = ""
		}
		fmt.Fprintf(a.Out, "  %slogin 1   ·   %ssetup for token instructions\n", prefix, prefix)
	}
	if a.loop {
		fmt.Fprintln(a.Out, "  use NUMBER   ·   ws to list workspaces")
	} else {
		fmt.Fprintln(a.Out, "  x_slack -w NUMBER   ·   switch inside the prompt with use NUMBER")
	}
}

func (a *App) login(ctx context.Context, args []string) error {
	if a.demo {
		return errors.New("login is disabled in demo mode")
	}
	if !a.TTY {
		return errors.New("run x_slack login in an interactive terminal")
	}
	s := a.active
	target := ""
	if len(args) == 1 {
		target = args[0]
	} else if !a.explicit {
		a.workspaceList()
		fmt.Fprint(a.Err, "Workspace number or alias (Enter cancels) > ")
		line, err := bufio.NewReader(a.In).ReadString('\n')
		target = strings.TrimSpace(line)
		if err != nil || target == "" {
			return errors.New("login cancelled")
		}
	}
	if target != "" {
		var err error
		s, err = a.lookup(target)
		if err != nil {
			return err
		}
	}
	fmt.Fprintln(a.Err, "Sign in to", a.Paint("81", s.Alias), s.Team)
	fmt.Fprintln(a.Err, "https://api.slack.com/apps  ·  OAuth & Permissions  ·  User OAuth Token")
	fmt.Fprintln(a.Err, "Paste the token here, never in the command line. Need help? Run x_slack setup.")
	var verified *api.Client
	err := a.Credentials.Login(a.Streams, s.Team, s.variable(), func(secret string) error {
		if !strings.HasPrefix(secret, "xoxp-") && !strings.HasPrefix(secret, "xoxb-") && !strings.HasPrefix(secret, "xoxe.") && !strings.HasPrefix(secret, "xoxe-") {
			return errors.New("expected a Slack user or bot OAuth token; see x_slack setup")
		}
		verified = api.New(s.Team, secret, a.Transport)
		verified.MCP = s.MCP
		return verified.Verify(ctx)
	})
	if err != nil {
		return err
	}
	*s = session{Workspace: s.Workspace, client: verified, channels: map[string]string{}}
	a.active = s
	a.explicit = true
	if a.loop {
		fmt.Fprintln(a.Out, "Now in", s.Alias, "· try channels")
	} else {
		fmt.Fprintln(a.Out, "Start with x_slack -w", s.Alias)
	}
	return nil
}
