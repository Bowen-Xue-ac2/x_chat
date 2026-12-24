package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"

	"github.com/Bowen-Xue-ac2/x_work/desk"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/term"
	"github.com/muesli/termenv"
)

const xVersion = "β"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	code := xRun(ctx, os.Args[1:])
	stop()
	os.Exit(code)
}

type xFlags struct {
	device                        string
	window, plain, offline, renew bool
	cmd                           string
	tail                          []string
}

func xParse(args []string) (o xFlags, err error) {
	o.plain = os.Getenv("NO_COLOR") != "" || os.Getenv("TERM") == "dumb" || !term.IsTerminal(os.Stdout.Fd())
	for _, arg := range args {
		switch arg {
		case "--desktop", "--tablet":
			if o.device != "" {
				return o, errors.New("请只选一种设备")
			}
			o.device = strings.TrimPrefix(arg, "--")
		case "--window":
			o.window = true
		case "--renew":
			o.renew = true
		case "--no-color":
			o.plain = true
		case "--offline":
			o.offline = true
		default:
			if o.cmd == "" {
				o.cmd = arg
			} else {
				o.tail = append(o.tail, arg)
			}
		}
	}
	if (o.window || o.renew) && o.cmd != "login" {
		return o, errors.New("--window 和 --renew 只用于登录")
	}
	if o.offline && o.cmd != "" && o.cmd != "tui" && o.cmd != "chat" {
		return o, errors.New("--offline 只用于本地浏览")
	}
	if o.cmd == "send" {
		if _, _, ok := xSendOptions(o.tail); !ok {
			return o, errors.New("请使用 x_chat send --to ID [--dry-run]")
		}
	}
	if len(o.tail) > 0 && !(o.cmd == "sync" && len(o.tail) == 1 && o.tail[0] == "--summary") && o.cmd != "db" && o.cmd != "local" && o.cmd != "send" && o.cmd != "check" {
		return o, errors.New("参数无法识别，请查看 x_chat --help")
	}
	return o, nil
}
func xDeviceStore(o xFlags) (Store, error) {
	s, err := xStore()
	if err != nil {
		return s, err
	}
	tablet := filepath.Join(filepath.Dir(s.Dir), "tablet")
	if o.device == "tablet" {
		s.Dir = tablet
		return s, nil
	}
	if o.device == "desktop" {
		return s, nil
	}
	exists := func(d string) (bool, error) {
		_, e := os.Stat(filepath.Join(d, "native", "state.json"))
		if os.IsNotExist(e) {
			return false, nil
		}
		return e == nil, e
	}
	d, err := exists(s.Dir)
	if err != nil {
		return s, err
	}
	t, err := exists(tablet)
	if err != nil {
		return s, err
	}
	if t && d {
		return s, xProfileMismatch
	}
	if t {
		s.Dir = tablet
	}
	return s, nil
}
func xRun(ctx context.Context, args []string) int {
	if len(args) > 0 && args[0] == "session" {
		return xSessionCommand(ctx, args[1:])
	}
	if code, handled := runWorkChat(ctx, args); handled {
		return code
	}
	if len(args) > 0 && args[0] == "wechat" {
		args = args[1:]
	}
	o, err := xParse(args)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	switch o.cmd {
	case "--version", "version":
		fmt.Println("x_chat " + xVersion)
		return 0
	case "-h", "--help", "help":
		fmt.Println(xUsage(o.plain))
		return 0
	case "db", "local":
		if o.plain {
			lipgloss.SetColorProfile(termenv.Ascii)
		}
		return xLocal(ctx, o)
	case "login", "status", "sync", "tui", "chat", "send", "check", "":
	default:
		fmt.Fprintln(os.Stderr, "未知命令，请查看 x_chat --help")
		return 2
	}
	s, err := xDeviceStore(o)
	if err != nil {
		return xReport(err)
	}
	if o.cmd == "login" {
		if o.renew {
			ctx = context.WithValue(ctx, xRenewKey{}, true)
		}
		return xLogin(ctx, s, o.window)
	}
	if o.plain {
		lipgloss.SetColorProfile(termenv.Ascii)
	}
	if o.cmd == "" && (!term.IsTerminal(os.Stdin.Fd()) || !term.IsTerminal(os.Stdout.Fd())) {
		o.cmd = "status"
	}
	if (o.cmd == "tui" || o.cmd == "chat") && (!term.IsTerminal(os.Stdin.Fd()) || !term.IsTerminal(os.Stdout.Fd())) {
		fmt.Fprintln(os.Stderr, "聊天需本机交互终端")
		return 2
	}
	interactive := o.cmd == "" || o.cmd == "tui" || o.cmd == "chat"
	if o.cmd == "sync" {
		if n, e := xOpenStore(s); e == nil && wxRunning(n) {
			return wxRequest(ctx, n)
		}
	}
	a, err := xAccountFor(s, o.cmd == "sync")
	if err != nil {
		return xReport(err)
	}
	goHome := false
	defer func() {
		a.close()
		if goHome {
			_ = desk.ReturnHome(false, o.plain || os.Getenv("NO_COLOR") != "")
		}
	}()
	if interactive && !o.offline {
		// The compatibility TUI has a single drafts file. It no longer owns
		// the server cursor and never blocks other clients from syncing.
		g := wxGuard(a.store, "legacy-drafts")
		if ok, e := g.TryLock(); e != nil || !ok {
			g.Close()
			fmt.Fprintln(os.Stderr, "微信独立视图已打开 · 可使用 x_chat -w 3")
			return 1
		}
		defer g.Close()
	}
	if o.cmd == "check" {
		return xCheck(a, o.tail)
	}
	if o.cmd == "send" {
		return xSendFromPipe(ctx, a, o.tail)
	}
	if o.cmd == "sync" || interactive {
		book := xNewBook(a.owner, a.snapshot)
		if err = book.restore(a.store, !o.offline); err != nil {
			return xReport(err)
		}
		if o.cmd == "sync" {
			return xSyncOnce(ctx, a)
		}
		screen := &xScreen{book: book, color: !o.plain, device: a.device, offline: o.offline}
		if o.cmd != "" {
			code := xFullscreen(ctx, a, screen, "")
			goHome = screen.toHub
			return code
		}
		var sender xTransport
		var fetch func(context.Context) xPull
		if !o.offline {
			sender = a.service
			fetch = wxSharedPull(a)
		}
		full, err := xLine(screen, fetch, sender).launch(ctx)
		goHome = screen.toHub
		if err != nil {
			return xReport(err)
		}
		if full {
			code := xFullscreen(ctx, a, screen, screen.peer)
			goHome = screen.toHub
			return code
		}
		return 0
	}
	fmt.Println(xStatusLine(a.device, a.snapshot))
	return 0
}
