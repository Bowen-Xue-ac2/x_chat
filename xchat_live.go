package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Bowen-Xue-ac2/x_work/desk"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/term"
	"github.com/kevmo314/wechat-cli/internal/native"
)

type xBeat struct{}
type xPulled struct{ p xPull }
type xDelivered struct{ r chatSendResult }
type xLive struct {
	screen                              *xScreen
	input                               textinput.Model
	ctx                                 context.Context
	wg                                  sync.WaitGroup
	fetch                               func(context.Context) xPull
	sender                              xTransport
	viewTUI                             bool
	watch, busy, sending, manual, again bool
	failures                            int
	next, last                          time.Time
	history                             []string
	pos                                 int
	scratch                             string
	matches                             []xHit
	selection                           int
	home                                string
}

func xLine(screen *xScreen, fetch func(context.Context) xPull, sender xTransport) *xLive {
	in := textinput.New()
	in.CharLimit = xTextLimit
	in.Placeholder = "输入联系人或聊天记录  ·  help"
	in.ShowSuggestions = true
	in.KeyMap.Paste.SetEnabled(false)
	in.SetSuggestions([]string{"home", "ls", "contacts ", "find ", "archive", "unarchive ", "quote ", "jump ", "open ", "cd ", "pwd", "read ", "older", "newer", "search ", "unread", "sync", "watch on", "watch off", "filehelper", "send ", "reply ", "cancel", "status", "tui", "help", "quit"})
	if w, _, e := term.GetSize(os.Stdout.Fd()); e == nil && w > 0 {
		screen.width = w
	}
	if screen.width == 0 {
		screen.width = 92
	}
	screen.offline = fetch == nil
	return &xLive{screen: screen, input: in, fetch: fetch, sender: sender, watch: fetch != nil, selection: -1, home: screen.welcome(fetch == nil)}
}
func xTick() tea.Cmd { return tea.Tick(time.Second, func(time.Time) tea.Msg { return xBeat{} }) }
func (m *xLive) Init() tea.Cmd {
	m.input.Focus()
	return tea.Batch(m.input.Cursor.BlinkCmd(), xTick(), m.refresh(false))
}
func (m *xLive) View() string {
	if m.viewTUI {
		return ""
	}
	prompt := m.screen.prompt()
	if m.sending {
		prompt = m.screen.gold("↑ ") + prompt
	}
	m.input.Prompt = prompt
	m.input.Width = max(5, m.screen.width-ansi.StringWidth(prompt)-5)
	view := m.input.View()
	s := m.screen
	if s.peer == "" && s.mode == "home" {
		header := m.home
		if len(m.matches) > 0 {
			lines := []string{s.heading(s.offline), "", s.title("搜索") + "  " + s.dim("↑ ↓ 选择    Enter 查看    Esc 清除")}
			for i, h := range m.matches {
				lines = append(lines, s.row(h, i+1, "find", m.input.Value(), m.selection == i))
			}
			header = strings.Join(lines, "\n")
		}
		view = header + "\n\n" + view
	} else if s.quoteID != "" {
		if q, ok := s.book.get(s.peer, s.quoteID); ok {
			view = s.dim("  │ "+s.book.sender(q)+" "+xShort(xText(q), max(10, s.width-36))+"   Esc 取消") + "\n" + view
		}
	}
	return view
}

// Start before returning the Tea command so cancellation between Update and
// dispatch cannot strand a WaitGroup counter. The channel never blocks a job.
func (m *xLive) task(work func() tea.Msg) tea.Cmd {
	done := make(chan tea.Msg, 1)
	m.wg.Add(1)
	go func() { defer m.wg.Done(); done <- work() }()
	return func() tea.Msg { return <-done }
}
func (m *xLive) refresh(manual bool) tea.Cmd {
	if m.fetch == nil {
		if manual {
			return tea.Println("  离线浏览中")
		}
		return nil
	}
	if m.busy {
		if manual {
			m.manual = true
			return tea.Println("  同步进行中，完成后显示结果")
		}
		return nil
	}
	if m.sending {
		m.again = true
		return nil
	}
	m.manual = manual
	m.busy = true
	fetch, ctx := m.fetch, m.ctx
	return m.task(func() tea.Msg { return xPulled{fetch(ctx)} })
}
func (m *xLive) received(p xPull) tea.Cmd {
	s := m.screen
	m.busy = false
	var lines []string
	count := 0
	for _, part := range p.pages {
		active := s.peer
		if s.search != "" || s.historyOffset > 0 {
			active = ""
		}
		events := s.book.ingest(part, true, active)
		for _, v := range events {
			if !s.book.archived(v.Peer) || s.peer == v.Peer {
				count++
			}
		}
		if s.mode == "home" && s.peer == "" {
			m.updateHome()
			continue
		}
		if line := s.incoming(events); line != "" {
			lines = append(lines, line)
		}
	}
	if err := s.book.flush(); err != nil {
		lines = append(lines, s.gold("  未读位置暂未保存"))
	}
	if p.err != nil {
		m.failures++
		if !p.retry {
			m.watch = false
		}
		if m.failures == 1 || m.manual || !p.retry {
			note := "，稍后重试"
			if !p.retry {
				note = "，已暂停。用 sync 重试"
			}
			lines = append(lines, s.gold("  "+xFailure(p.err)+note))
		}
		m.next = time.Now().Add(time.Duration(min(60, 3<<min(m.failures, 4))) * time.Second)
	} else {
		m.last = time.Now()
		m.next = m.last.Add(3 * time.Second)
		if m.manual || m.failures > 0 {
			lines = append(lines, s.dim(fmt.Sprintf("  同步完成 · %d 条可见更新 · %s", count, m.last.Format("15:04:05"))))
		}
		m.failures = 0
	}
	continuePull := p.more && p.err == nil && (m.manual || m.watch)
	m.manual = false
	var print tea.Cmd
	if len(lines) > 0 {
		print = tea.Println(strings.Join(lines, "\n"))
	}
	if continuePull {
		return tea.Batch(print, m.refresh(true))
	}
	return print
}
func (m *xLive) send(d xDraft) tea.Cmd {
	ctx, client, owner, peer := m.ctx, m.sender, m.screen.book.owner, m.screen.peer
	m.sending = true
	return m.task(func() tea.Msg {
		return xDelivered{xDispatch(ctx, client, owner, peer, d)}
	})
}
func (m *xLive) delivered(r chatSendResult) tea.Cmd {
	m.sending = false
	text := "  " + m.screen.gold(xSendNotice(r))
	if r.Accepted {
		events := m.screen.book.ingest(chatSyncResult{Messages: []native.Message{r.Message}}, true, m.screen.peer)
		if out := m.screen.incoming(events); out != "" {
			text = out + "\n" + text
		}
	}
	m.next = time.Now()
	if m.again {
		m.again = false
		return tea.Batch(tea.Println(text), m.refresh(true))
	}
	return tea.Println(text)
}
func (m *xLive) run(line string) tea.Cmd {
	s := m.screen
	if nav := desk.Navigate(line); nav != desk.Stay {
		if m.sending {
			return tea.Println(s.gold("  正在等待发送结果"))
		}
		if nav == desk.Home || s.mode == "home" && s.peer == "" {
			s.toHub = true
			return tea.Quit
		}
		line = "back"
	}
	cmd, arg := xWords(line)
	if cmd == "" {
		return nil
	}
	// Never retain sent bodies, recipient names, or confirmation commands in history.
	if arg == "" && cmd != "send" && cmd != "reply" && cmd != "quit" && cmd != "exit" && xHistorySafe(cmd) {
		if len(m.history) == 0 || m.history[len(m.history)-1] != cmd {
			m.history = append(m.history, cmd)
		}
		if len(m.history) > 60 {
			m.history = m.history[1:]
		}
	}
	m.pos = len(m.history)
	m.scratch = ""
	switch cmd {
	case "quit", "q", "exit", "tui":
		if m.sending {
			return tea.Println(s.gold("  正在等待发送结果，请稍后退出"))
		}
		if cmd == "tui" && s.book.owner == "" {
			return tea.Println("  本地库请用 open 查看记录")
		}
		m.viewTUI = cmd == "tui"
		return tea.Quit
	case "send", "reply", "quote":
		if m.sender == nil {
			return tea.Println(s.gold("  该数据源未连接在线发送服务"))
		}
		if m.sending {
			return tea.Println(s.gold("  等待上一条发送结果，未执行新操作"))
		}
		if cmd == "quote" && !strings.Contains(arg, " ") {
			return tea.Println(s.quote(arg))
		}
		text, d := s.compose(cmd, arg)
		if d == nil {
			return tea.Println(text)
		}
		return tea.Batch(tea.Println(text), m.send(*d))
	case "sync", "r", "receive", "refresh":
		return m.refresh(true)
	case "watch":
		if m.fetch == nil {
			return tea.Println("  离线浏览中")
		}
		switch arg {
		case "on", "":
			m.watch = true
			return tea.Batch(tea.Println(s.green("  已开启自动收取")), m.refresh(true))
		case "off":
			m.watch = false
			return tea.Println(s.dim("  暂停自动收取，当前批次会保存完成"))
		default:
			return tea.Println("  watch on / watch off")
		}
	case "status":
		state := "手动同步"
		if m.watch {
			state = "自动收取"
		}
		if m.fetch == nil {
			state = "离线"
		}
		if m.busy {
			state = "正在同步"
		}
		if !m.last.IsZero() {
			state += " · " + m.last.Format("15:04:05")
		}
		return tea.Println(s.title(s.device+" · "+state) + "\n  " + s.dim(s.book.summary()))
	}
	if text, ok := s.output(line); ok {
		if err := s.book.flush(); err != nil {
			text += "\n  未读位置暂未保存"
		}
		if s.peer == "" && s.mode == "home" {
			m.home = s.welcome(s.offline)
			if cmd == "home" || cmd == "back" || cmd == "cd" || cmd == ".." || cmd == "/" || cmd == "open" && arg == "" {
				return nil
			}
		}
		return tea.Println(text)
	}
	return tea.Println(s.gold("  未识别命令，用 help 查看。发送请先输入 send 正文。"))
}
func xHistorySafe(cmd string) bool {
	switch cmd {
	case "ls", "chats", "contacts", "unread", "pwd", "read", "older", "newer", "next", "prev", "back", "sync", "status", "help":
		return true
	}
	return false
}
func (m *xLive) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch v := msg.(type) {
	case tea.WindowSizeMsg:
		m.screen.width = max(18, v.Width)
		m.updateHome()
		return m, nil
	case xBeat:
		if m.watch && !m.busy && !m.sending && time.Now().After(m.next) {
			return m, tea.Batch(xTick(), m.refresh(false))
		}
		return m, xTick()
	case xPulled:
		return m, m.received(v.p)
	case xDelivered:
		return m, m.delivered(v.r)
	case tea.KeyMsg:
		if !v.Paste {
			switch v.String() {
			case "enter":
				line := strings.TrimSpace(m.input.Value())
				m.input.Reset()
				matches, selection := m.matches, m.selection
				m.matches = nil
				m.selection = -1
				if selection >= 0 && selection < len(matches) {
					text := m.screen.pick(matches[selection])
					if m.screen.book.flush() != nil {
						text += "\n  未读位置暂未保存"
					}
					return m, tea.Println(text)
				}
				return m, m.run(line)
			case "ctrl+c", "ctrl+q":
				return m, m.run("quit")
			case "esc":
				m.input.Reset()
				m.matches = nil
				m.selection = -1
				m.screen.quoteID = ""
				m.updateHome()
				m.pos = len(m.history)
				return m, nil
			case "ctrl+k":
				m.input.Reset()
				m.matches = nil
				m.selection = -1
				m.home = m.screen.welcome(m.screen.offline)
				return m, nil
			case "up", "down":
				if len(m.matches) > 0 {
					if v.String() == "down" {
						m.selection = (m.selection + 1) % len(m.matches)
					} else {
						if m.selection < 0 {
							m.selection = 0
						}
						m.selection = (m.selection + len(m.matches) - 1) % len(m.matches)
					}
					return m, nil
				}
				if m.pos == len(m.history) {
					m.scratch = m.input.Value()
				}
				if v.String() == "up" {
					m.pos = max(0, m.pos-1)
				} else {
					m.pos = min(m.pos+1, len(m.history))
				}
				if m.pos < len(m.history) {
					m.input.SetValue(m.history[m.pos])
				} else {
					m.input.SetValue(m.scratch)
				}
				m.input.CursorEnd()
				return m, nil
			}
		}
	}
	var c tea.Cmd
	prev := m.input.Value()
	m.input, c = m.input.Update(msg)
	if m.input.Value() != prev {
		m.suggest()
	}
	return m, c
}
func (m *xLive) launch(ctx context.Context) (bool, error) {
	ui, stop := context.WithCancel(ctx)
	m.ctx = ui
	_, err := tea.NewProgram(m, tea.WithContext(ui)).Run()
	stop()
	m.wg.Wait()
	if saveErr := m.screen.book.flush(); saveErr != nil && err == nil {
		err = saveErr
	}
	if errors.Is(err, tea.ErrProgramKilled) && ctx.Err() != nil {
		err = nil
	}
	return m.viewTUI, err
}
func (m *xLive) updateHome() {
	if m.screen.mode != "home" || m.screen.peer != "" {
		return
	}
	// Hold the current targets while entering an index or selecting a match.
	if m.input.Value() != "" {
		return
	}
	m.home = m.screen.welcome(m.screen.offline)
}
func (m *xLive) suggest() {
	m.matches = nil
	m.selection = -1
	if m.screen.mode != "home" || m.screen.peer != "" {
		return
	}
	q := strings.TrimSpace(m.input.Value())
	if q == "" {
		m.updateHome()
		return
	}
	verb, _ := xWords(q)
	if _, err := strconv.Atoi(q); err == nil {
		return
	}
	switch verb {
	case "ls", "find", "open", "cd", "home", "archive", "unarchive", "contacts", "people", "sync", "watch", "unread", "send", "reply", "read", "status", "search", "help", "quit", "exit", "tui":
		return
	}
	hits := m.screen.book.hits("find", q)
	m.matches = hits[:min(len(hits), 6)]
}
