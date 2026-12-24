package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/Bowen-Xue-ac2/x_work/desk"
	slackCLI "github.com/kevmo314/wechat-cli/internal/xslack/cli"
	slackConsole "github.com/kevmo314/wechat-cli/internal/xslack/console"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

func runWorkChat(ctx context.Context, argv []string) (int, bool) {
	homeSlot, homeKey := 0, ""
	if len(argv) > 0 && argv[0] == "--from-home" {
		if len(argv) != 3 && !(len(argv) == 4 && argv[3] == "--no-color") {
			return 2, true
		}
		n, e := strconv.Atoi(argv[1])
		if e != nil || n < 1 || n > lastWorkspace || len(argv[2]) != 32 || !term.IsTerminal(int(os.Stdin.Fd())) || !term.IsTerminal(int(os.Stdout.Fd())) {
			return 2, true
		}
		homeSlot, homeKey = n, argv[2]
		argv = argv[3:]
	}
	if len(argv) > 0 && argv[0] == "work-feed" {
		if len(argv) < 2 {
			return 2, true
		}
		slot, e := strconv.Atoi(argv[1])
		if e != nil || slot < 1 || slot > lastWorkspace {
			return 2, true
		}
		return desk.WorkFeed(ctx, argv[2:], func(cached bool) desk.ActivitySource { return chatActivity(slot, cached) }), true
	}
	if len(argv) > 0 && deviceSlot(argv[0]) != 0 {
		argv = append([]string{"-w", strconv.Itoa(deviceSlot(argv[0]))}, argv[1:]...)
	}
	if code, ok := deviceCommand(ctx, argv); ok {
		return code, true
	}
	if len(argv) > 0 && argv[0] == "slack" {
		argv = argv[1:]
		// Interactive use and workspace switches go to the unified model.
		// Scripted Slack commands retain their flags and never reach WeChat.
		standalone := false
		for i := 0; i < len(argv); i++ {
			switch argv[i] {
			case "-w", "--workspace":
				i++
			case "--demo", "--no-color", "--offline":
			default:
				standalone = true
			}
		}
		if standalone {
			cobra.MousetrapHelpText = ""
			streams := slackConsole.Standard()
			if e := slackCLI.New(streams).Execute(ctx, argv); e != nil {
				fmt.Fprintln(streams.Err, slackConsole.Safe(e.Error()))
				return 1, true
			}
			return 0, true
		}
		if len(argv) == 0 && !term.IsTerminal(int(os.Stdin.Fd())) {
			argv = []string{"home", "--summary"}
		}
	}
	tty := term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd()))
	if len(argv) == 0 && !tty {
		return 0, false
	}
	var args []string
	var alias string
	demo, summary := false, false
	for i := 0; i < len(argv); i++ {
		switch argv[i] {
		case "--demo":
			demo = true
		case "--summary":
			summary = true
		case "-w", "--workspace":
			if i+1 == len(argv) {
				return 2, true
			}
			i++
			alias = argv[i]
		case "wechat", "send", "sync", "local", "db", "check", "status", "--help", "-h", "help", "--version", "version":
			if alias == "" && !demo {
				return 0, false
			}
			args = append(args, argv[i])
		default:
			args = append(args, argv[i])
		}
	}
	if alias != "" && len(args) == 1 && args[0] == "login" {
		if demo {
			return 2, true
		}
		items, e := loadWorkSpaces()
		if e == nil {
			e = errors.New("unknown workspace")
			for i, w := range items {
				if strings.EqualFold(alias, w.Alias) || strconv.Itoa(i+1) == alias || alias == w.Team {
					e = workSlackLogin(ctx, w)
					break
				}
			}
		}
		if e != nil {
			fmt.Fprintln(os.Stderr, e)
			return 1, true
		}
		return 0, true
	}
	home := len(args) > 0 && args[0] == "home"
	if home {
		args = args[1:]
	}
	o, e := xParse(args)
	if e != nil || o.cmd != "" && o.cmd != "chat" && o.cmd != "tui" {
		if !demo && alias == "" && !home {
			return 0, false
		}
		fmt.Fprintln(os.Stderr, "x_chat [-w 1|2|3|4|5] [--demo] [--offline] · x_chat home --summary · x_chat pair")
		return 2, true
	}
	if !tty && !summary && !demo {
		if !home && alias == "" {
			return 0, false
		}
		fmt.Fprintln(os.Stderr, "Use an interactive terminal or home --summary")
		return 2, true
	}
	child, cancel := context.WithCancel(ctx)
	localSummary := summary && o.offline
	if summary {
		o.offline = true
	}
	m := newWorkChat(child, o, demo)
	defer func() {
		cancel()
		m.close()
		if m.toHub {
			if err := desk.ReturnHome(demo, !m.color); err != nil {
				fmt.Fprintln(os.Stderr, "X_WORK 主页不可用")
			}
		}
	}()
	if homeSlot > 0 {
		if !m.fromHome(homeSlot, homeKey) {
			fmt.Fprintln(os.Stderr, "原通知已过期或账号已切换")
			return 1, true
		}
	}
	if summary {
		ok := true
		for i := 1; i <= 2; i++ {
			s := m.spaces[i]
			if localSummary {
				count := 0
				if s != nil {
					count = len(s.channels)
				}
				fmt.Printf("Slack %d · local · %d conversations\n", i, count)
				continue
			}
			if !demo && s != nil {
				s = makeSlack(s.workSpace, false, false)
			}
			if s == nil || s.poll == nil {
				fmt.Printf("Slack %d · unavailable\n", i)
				ok = false
				continue
			}
			c, stop := context.WithTimeout(child, 40*time.Second)
			p := slackInbox(c, s.poll, true, nil, 0, demo)
			stop()
			if p.err != nil {
				fmt.Printf("Slack %d · %s\n", i, p.err)
				ok = false
				continue
			}
			fmt.Printf("Slack %d · verified · %d conversations · %d members · sampled %d · remote search %t · partial %t\n", i, len(p.channels), len(p.people), len(p.pages), p.search, p.partial)
		}
		if m.book != nil {
			fmt.Printf("WeChat · local · %d conversations\n", len(m.book.threads))
		} else {
			ok = false
			fmt.Println("WeChat · unavailable")
		}
		for n := telegramSlot; n <= lastWorkspace; n++ {
			s := m.mobile[n]
			if s.Self == "" {
				fmt.Printf("%s · not linked\n", deviceName(n))
				continue
			}
			if localSummary || demo {
				fmt.Printf("%s · local · %d conversations\n", deviceName(n), len(s.Rooms))
				continue
			}
			t, stop := context.WithTimeout(ctx, 30*time.Second)
			p := mobileInbox(t, s.device, "", false, nil)
			stop()
			if p.err != nil {
				fmt.Printf("%s · connection unavailable\n", deviceName(n))
				ok = false
				continue
			}
			fmt.Printf("%s · verified · %d conversations · %d messages · partial %t\n", deviceName(n), len(p.rooms), len(p.messages), p.partial)
		}
		if !ok {
			return 1, true
		}
		return 0, true
	}
	if alias != "" {
		for i := 1; i <= lastWorkspace; i++ {
			if alias == strconv.Itoa(i) || strings.EqualFold(alias, m.space(i)) || i >= telegramSlot && deviceSlot(alias) == i || i <= 2 && m.spaces[i] != nil && alias == m.spaces[i].Team {
				m.navigate(i, "ls", "")
				break
			}
		}
		if m.ws == 0 {
			fmt.Fprintln(os.Stderr, "unknown workspace")
			return 2, true
		}
	}
	if !tty {
		fmt.Println(strings.Join(m.renderRows(100), "\n"))
		return 0, true
	}
	_, e = tea.NewProgram(m, tea.WithContext(child), tea.WithColorProfile(desk.Profile(m.color))).Run()
	if e != nil && ctx.Err() == nil {
		fmt.Fprintln(os.Stderr, "x_chat · terminal unavailable")
		return 1, true
	}
	return 0, true
}
