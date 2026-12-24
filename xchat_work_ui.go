package main

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/Bowen-Xue-ac2/x_work/desk"
	"github.com/Bowen-Xue-ac2/x_work/todo"
	"github.com/charmbracelet/x/ansi"
)

const workGuide = `X_WORK β   /   x_chat
  1 · 2  Slack   3 微信   4 Telegram   5 WhatsApp
  pair [1-5]    登录与配对 · pair 3 微信
  session       微信后台 status / start / stop / restart
  ls            列出所选工作区的会话
  home          全局未读与最近收发
  search 词     五个工作区的本地索引
  search --remote 词   同时向两个 Slack 发送搜索词
  open N        进入结果或会话，也可 cd #channel
  dm @user      打开私信，dm 列出私信
  输入正文       发送到当前会话，send 正文 可发送保留字
  reply N       下一条发到该线程或引用消息，Esc 取消
  reply N 正文   直接回复一次
  thread N      阅读 Slack 线程或 Telegram / WhatsApp 已加载的引用
  react N :eyes:   unreact N :eyes:   edit N 正文
  task @NAME YYYY-MM-DD 标题   发送 Slack 任务卡
  link N        people · emoji · permissions · more
  contacts [词]  查询当前通讯录 · open N 打开私聊
  archive [N]   unarchive N · vim N
  todo N [标题]  将消息标为 Todoist 待办
  todo          add 标题 · done T01 · undo · sync
  back          cd .. · PgUp/PgDn · Ctrl+Home/End
  cd 或 cd ..   返回上一级 · cd home 回 X_WORK
  Tab 补全       @ 选择成员 · ↑↓ 选择 · Ctrl+Q 退出`

func (m *workChat) dispatch(line string) tea.Cmd {
	line = strings.TrimSpace(line)
	if line == "" {
		return nil
	}
	m.notice = ""
	if nav := desk.Navigate(line); nav != desk.Stay {
		m.reply = workKey{}
		if nav == desk.Home || m.ws == 0 && m.view == "home" {
			m.toHub = true
			return tea.Quit
		}
		m.back()
		return nil
	}
	cmd, tail := xWords(line)
	slash := strings.HasPrefix(cmd, "/")
	cmd = strings.TrimPrefix(cmd, "/")
	switch cmd {
	case "q", "quit", "exit", "quit!":
		return tea.Quit
	case "1", "2", "3", "4", "5":
		if tail == "" {
			return m.selectWS(cmd)
		}
	case "use", "ws", "workspace", "switch":
		return m.selectWS(tail)
	case "home", "workspaces", "~":
		m.navigate(0, "home", "")
		return nil
	case "help", "?":
		m.show(workGuide)
		return nil
	case "pair", "session":
		if m.offline || m.demo {
			return m.fail("仅在线模式可管理登录")
		}
		if cmd == "session" {
			n, e := xDeviceStore(xFlags{})
			if e != nil {
				return m.fail(xFailure(e))
			}
			store, e := xOpenStore(n)
			if e != nil {
				return m.fail(xFailure(e))
			}
			return m.action(func(ctx context.Context) (func(), error) {
				if e := wxControl(ctx, store, tail); e != nil {
					return nil, e
				}
				line := wxStatus(store).line()
				return func() { m.notice = line; m.next[3] = time.Time{} }, nil
			})
		}
		m.reply = workKey{}
		m.loading = true
		return tea.Exec(desk.External(func() error {
			if tail == "" {
				return pairDevices(m.ctx)
			}
			return pairOne(m.ctx, tail)
		}), func(e error) tea.Msg {
			if e == desk.ErrReturnHome {
				return pairHome{}
			}
			return workDone{func() { m.afterPair(); m.notice = "配对入口已关闭 · sync 刷新" }, e}
		})
	case "back", "..":
		m.back()
		return nil
	case "pwd":
		return m.fail(m.path())
	case "cancel", "--apply":
		m.reply = workKey{}
		return m.fail("已取消 · 未发送")
	case "search", "find", "s":
		return m.find(tail)
	case "unread", "inbox":
		m.navigate(0, "unread", "")
		return nil
	case "sync", "refresh":
		m.rebuild()
		m.notice = "刷新 · " + m.space(m.ws)
		if m.ws == 0 {
			return m.refreshAll(true)
		}
		return m.refresh(m.ws, true)
	case "todo", "t":
		return m.tasks(tail)
	case "open", "cd", "o":
		if tail == ".." {
			m.back()
			return nil
		}
		if tail == "~" || tail == "/" {
			m.navigate(0, "home", "")
			return nil
		}
		return m.open(tail)
	}
	if m.ws == 0 {
		return m.fail("先选 1 / 2 / 3 / 4 / 5 · search 关键词 · open N")
	}
	switch cmd {
	case "ls", "list", "chats":
		m.navigate(m.ws, "ls", tail)
		return nil
	case "channels":
		m.navigate(m.ws, "channels", tail)
		return nil
	case "contacts":
		if m.ws >= telegramSlot {
			return m.browseMobileContacts(tail)
		}
		if m.ws >= 3 {
			m.navigate(m.ws, "contacts", tail)
			return nil
		}
		return m.slackTools("people", tail)
	case "archive", "unarchive":
		if m.ws >= telegramSlot && tail == "" && cmd == "archive" {
			m.navigate(m.ws, "archive", "")
			return m.refresh(m.ws, true)
		}
		if m.ws != 3 || m.book == nil {
			return m.fail("仅微信支持本地归档")
		}
		if tail == "" {
			m.navigate(3, "archive", "")
			return nil
		}
		row, ok := m.pick(tail)
		if !ok || row.ws != 3 || m.offline || m.paused[3] {
			return m.fail("请选择微信会话")
		}
		if e := m.book.setArchived(row.peer, cmd == "archive"); e != nil {
			return m.fail("归档状态保存失败")
		}
		m.rebuild()
		return m.fail("本地归档已更新")
	case "dm":
		return m.direct(tail)
	case "task", "mission":
		return m.dispatchPost(tail, true)
	case "send", "say":
		return m.send(tail)
	case "quote", "reply", "r":
		return m.replyTo(tail)
	case "thread", "read", "cat":
		if m.view != "topic" {
			return m.open(tail)
		}
		row, ok := m.pick(tail)
		if !ok {
			return m.fail("请选择消息编号")
		}
		if cmd == "thread" && m.ws <= 2 {
			return m.openPeer(row.workKey, row.root)
		}
		if cmd == "thread" && m.ws >= telegramSlot {
			m.thread = row.root
			if m.thread == "" {
				m.thread = row.id
			}
			m.scroll = 0
			m.reply = workKey{}
			m.rebuild()
			return nil
		}
		m.show(row.from + " · " + row.id + "\n\n" + row.body)
		return nil
	case "more", "older":
		return m.more()
	case "link", "edit", "react", "unreact", "emoji", "permissions", "people", "who":
		return m.slackTools(cmd, tail)
	case "file", "vim":
		return m.file(tail)
	case "login", "logout", "setup", "post", "pin", "delete", "rm", "upload", "download", "history", "members", "mark", "send!", "--dry-run", "apply", "clear":
		return m.fail("命令未执行 · help · 用 send 发送命令字")
	}
	if slash || strings.HasPrefix(line, "--") {
		return m.fail("未知命令 · help")
	}
	if m.view != "topic" && xNumber(line, len(m.rows)) >= 0 {
		return m.open(line)
	}
	return m.send(line)
}
func (m *workChat) path() string {
	if m.ws == 0 {
		return "x_chat ~"
	}
	p := "x_chat / " + m.space(m.ws)
	if m.peer != "" {
		p += " / " + m.channel(workKey{ws: m.ws, peer: m.peer})
	}
	return p
}
func (m *workChat) suggest(explicit bool) {
	m.choices = nil
	m.selectAt = 0
	text := m.field.Value()
	if m.field.Position() != len([]rune(text)) {
		return
	}
	last := strings.LastIndexAny(text, " \t") + 1
	word := strings.ToLower(text[last:])
	if (strings.HasPrefix(word, "@") || strings.HasPrefix(word, "#") || strings.HasPrefix(word, ":")) && m.ws > 0 && m.ws < 3 && m.spaces[m.ws] != nil {
		for a := range m.spaces[m.ws].refs {
			if strings.HasPrefix(a, word) {
				m.choices = append(m.choices, a)
			}
		}
		if strings.HasPrefix(word, ":") {
			for _, em := range []string{":+1:", ":eyes:", ":tada:", ":heart:", ":white_check_mark:", ":wave:"} {
				if strings.HasPrefix(em, word) {
					m.choices = append(m.choices, em)
				}
			}
		}
	} else if strings.HasPrefix(word, "@") && m.ws >= telegramSlot {
		for _, room := range m.mobile[m.ws].Rooms {
			if room.Handle != "" && strings.HasPrefix(strings.ToLower(room.Handle), word) {
				m.choices = append(m.choices, room.Handle)
			}
		}
	} else if explicit {
		terms := []string{"home", "ls", "open", "cd", "search", "reply", "thread", "dm", "send", "contacts", "people", "emoji", "permissions", "react", "unreact", "edit", "link", "sync", "archive", "unarchive", "more", "vim", "todo", "unread", "help", "quit"}
		if last > 0 && strings.HasPrefix(text, "cd ") {
			terms = []string{"..", "home", "~"}
		} else if last == 0 {
			terms = append(terms, "pair", "session")
		} else if last > 0 && strings.HasPrefix(text, "todo ") {
			terms = []string{"add", "done", "undo", "sync", "ls"}
		}
		for _, a := range terms {
			if strings.HasPrefix(a, word) {
				m.choices = append(m.choices, a)
			}
		}
	}
	sort.Strings(m.choices)
}
func (m *workChat) complete() {
	if len(m.choices) == 0 {
		m.suggest(true)
	}
	if len(m.choices) == 0 {
		return
	}
	v := m.field.Value()
	n := strings.LastIndexAny(v, " \t") + 1
	m.field.SetValue(v[:n] + m.choices[m.selectAt] + " ")
	m.field.CursorEnd()
	m.choices = nil
	m.selectAt = 0
}
func (m *workChat) refreshAll(force bool) tea.Cmd {
	var jobs []tea.Cmd
	for i := 1; i <= lastWorkspace; i++ {
		jobs = append(jobs, m.refresh(i, force))
	}
	return tea.Batch(jobs...)
}
func (m *workChat) Init() tea.Cmd {
	initial := m.initial
	m.initial = nil
	return tea.Batch(m.field.Focus(), m.rail.Init(), pulse(), m.refreshAll(true), initial)
}

type pairHome struct{}

func (m *workChat) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if cmd, ok := m.rail.Handle(msg); ok {
		return m, cmd
	}
	switch v := msg.(type) {
	case pairHome:
		m.toHub = true
		return m, tea.Quit
	case tea.WindowSizeMsg:
		m.width = max(1, v.Width)
		m.height = max(1, v.Height)
		m.size()
		return m, nil
	case chatPulse:
		return m, tea.Batch(pulse(), m.refreshAll(false))
	case mobileStopped:
		if v.err != nil && m.ctx.Err() == nil {
			m.status[5] = "WhatsApp 后台同步暂停 · sync 刷新"
			m.mobile[5].stopping = nil
		}
		return m, nil
	case chatSync:
		m.updates(v)
		return m, nil
	case workDone:
		m.loading = false
		if v.err != nil {
			m.notice = todo.Clean(v.err.Error())
		} else if v.apply != nil {
			v.apply()
		}
		return m, nil
	case tea.MouseWheelMsg:
		delta := 3
		if v.Button != tea.MouseWheelUp {
			delta = -3
		}
		if m.view != "topic" {
			delta = -delta
		}
		m.scroll = max(0, m.scroll+delta)
		return m, nil
	case tea.KeyPressMsg:
		k := v.String()
		if m.loading {
			return m, nil
		}
		switch k {
		case "ctrl+q":
			return m, tea.Quit
		case "ctrl+c", "esc":
			if len(m.choices) > 0 {
				m.choices = nil
				return m, nil
			}
			if m.field.Value() != "" || m.reply.id != "" {
				m.field.Reset()
				m.frozen = nil
				m.reply = workKey{}
				m.notice = ""
				m.rebuild()
				return m, nil
			}
			if k == "ctrl+c" {
				return m, tea.Quit
			}
			m.back()
			return m, nil
		case "pgup", "pgdown", "ctrl+home", "ctrl+end":
			step := max(1, m.height-8)
			if k == "ctrl+home" || k == "ctrl+end" {
				step = 1 << 28
			}
			if (k == "pgdown" || k == "ctrl+end") == (m.view == "topic") {
				step = -step
			}
			m.scroll = max(0, m.scroll+step)
			return m, nil
		case "tab", "shift+tab":
			m.complete()
			return m, nil
		case "up", "down":
			diff := 1
			if k == "up" {
				diff = -1
			}
			if len(m.choices) > 0 {
				m.selectAt = (m.selectAt + diff + len(m.choices)) % len(m.choices)
				return m, nil
			}
			m.historyAt = min(len(m.history), max(0, m.historyAt+diff))
			if m.historyAt < len(m.history) {
				m.field.SetValue(m.history[m.historyAt])
				m.field.CursorEnd()
			} else {
				m.field.Reset()
			}
			return m, nil
		case "enter":
			if len(m.choices) > 0 {
				m.complete()
				return m, nil
			}
			line := strings.TrimSpace(m.field.Value())
			if xHistorySafe(line) && m.view != "topic" {
				m.history = append(m.history, line)
				if len(m.history) > 50 {
					m.history = m.history[1:]
				}
			}
			m.historyAt = len(m.history)
			m.field.Reset()
			m.choices = nil
			run := m.dispatch(line)
			m.frozen = nil
			return m, run
		}
	}
	if m.loading {
		return m, nil
	}
	m.size()
	var cmd tea.Cmd
	m.field, cmd = m.field.Update(msg)
	if m.field.Value() == "" {
		m.frozen = nil
	} else if m.frozen == nil {
		copy := m.rail.State
		m.frozen = &copy
	}
	m.suggest(false)
	return m, cmd
}
func (m *workChat) size() {
	w, _ := desk.Columns(m.width)
	prompt := "› "
	if m.view == "topic" {
		prompt = "发到会话 › "
		if m.reply.id != "" {
			prompt = "↪ 回复 › "
		}
	}
	if m.loading {
		prompt = "… "
	}
	m.field.Prompt = desk.Paint(m.color, "1;38;5;81", prompt)
	m.field.SetWidth(max(3, w-ansi.StringWidth(prompt)-2))
}
func (m *workChat) renderRows(w int) []string {
	if m.view == "page" {
		return strings.Split(ansi.Hardwrap(m.page, max(w-2, 10), true), "\n")
	}
	var lines []string
	for i, r := range m.rows {
		tint := mobileTones[r.ws]
		number := desk.Paint(m.color, "38;5;245", fmt.Sprintf("%02d", i+1))
		if r.id == m.focus && m.focus != "" {
			number = desk.Paint(m.color, "1;38;5;220", "›"+fmt.Sprint(i+1))
		}
		who := r.from
		arrow := "↓"
		if r.outgoing {
			arrow = "↑"
		}
		when := ""
		if r.when > 0 {
			when = time.Unix(r.when, 0).Format("01-02 15:04")
		}
		if m.view == "topic" {
			head := number + " " + desk.Paint(m.color, "38;5;245", when) + " " + desk.Paint(m.color, "1;38;5;"+tint, arrow+" "+who)
			if r.ws != 3 && r.root != "" && r.id != r.root {
				head += " ↳"
			}
			lines = append(lines, head)
			for _, part := range strings.Split(ansi.Hardwrap(xShort(r.body, 1600), max(10, w-5), true), "\n") {
				lines = append(lines, "   "+part)
			}
			continue
		}
		badge := ""
		if r.unread > 0 {
			badge = desk.Paint(m.color, "1;38;5;221", fmt.Sprintf(" ●%d", r.unread))
		}
		head := number + " " + desk.Paint(m.color, "1;38;5;"+tint, fmt.Sprintf("[%d %s]", r.ws, m.space(r.ws))) + " " + desk.Paint(m.color, "1;38;5;255", xShort(r.name, max(12, w/4))) + badge
		if r.peer != r.name {
			head += desk.Paint(m.color, "38;5;247", "  "+xClean(r.peer))
		}
		lines = append(lines, head)
		if r.body != "" {
			lines = append(lines, "   "+desk.Paint(m.color, "38;5;246", strings.TrimSpace(when+" "+arrow+" "+who))+"  "+xShort(r.body, w))
		}
	}
	if len(lines) == 0 {
		lines = []string{"  暂无内容 · search 关键词    sync 刷新"}
	}
	return lines
}
func (m *workChat) View() tea.View {
	if m.height < 9 || m.width < 30 {
		return desk.Frame("Enlarge terminal · Ctrl+Q", nil, 0, m.width, m.height)
	}
	m.size()
	w, right := desk.Columns(m.width)
	chips := []string{}
	for n := 1; n <= lastWorkspace; n++ {
		label := fmt.Sprintf("%d %s", n, m.space(n))
		if w < 84 {
			label = fmt.Sprint(n, " ", []string{"", "S1", "S2", "微信", "TG", "WA"}[n])
		}
		if m.status[n] != "" {
			label += " !"
		} else if m.polling[n] {
			label += " ·"
		}
		style := "1;38;5;" + mobileTones[n]
		if n == m.ws {
			style += ";7"
		}
		chips = append(chips, desk.Paint(m.color, style, " "+label+" "))
	}
	head := desk.Paint(m.color, "1;38;5;219", "x_chat β ") + strings.Join(chips, " ")
	if ansi.StringWidth(head) > w {
		head = "1 S1  2 S2  3 WX  4 TG  5 WA"
	}
	info := m.view
	if m.view == "home" {
		info = "未读优先 / 最近收发 · search 全局搜索"
	}
	if m.view == "search" {
		info = "跨区搜索 · " + xClean(m.query)
	}
	if m.ws != 0 {
		info = m.path() + "  " + m.view
		if m.peer != "" {
			info += " · " + xClean(m.peer)
		}
		if m.thread != "" {
			info += " ↳ " + m.thread
		}
		if m.status[m.ws] != "" {
			// Keep the destination visible when only part of the inbox can sync.
			info += " · " + m.status[m.ws]
		}
	}
	if m.demo {
		info = "DEMO  " + info
	} else if m.offline {
		info = "OFFLINE  " + info
	}
	sep := desk.Paint(m.color, "38;5;239", strings.Repeat("─", w))
	rows := []string{head, desk.Paint(m.color, "38;5;223", info), sep}
	body := m.renderRows(w)
	h := m.height - 6
	m.scroll = min(m.scroll, max(0, len(body)-h))
	start := m.scroll
	if m.view == "topic" {
		start = max(0, len(body)-h-m.scroll)
	}
	rows = append(rows, body[start:min(len(body), start+h)]...)
	for len(rows) < m.height-3 {
		rows = append(rows, "")
	}
	hint := "1–5 切换 · open N · cd .. · cd home · pair · help"
	if m.view == "topic" {
		hint = "Enter 发送 · reply N 引用 · cd .. · cd home"
	}
	if right == 0 {
		hint = fmt.Sprintf("Todoist %d · ", len(m.rail.State.Items)) + hint
	}
	if m.notice != "" {
		hint = m.notice
	}
	if m.loading {
		hint = "处理中…"
	}
	if len(m.choices) > 0 {
		a := m.selectAt
		hint = fmt.Sprintf("Tab [%d/%d] ", a+1, len(m.choices)) + desk.Paint(m.color, "7", m.choices[a]) + "  " + strings.Join(m.choices[a+1:min(len(m.choices), a+5)], "  ")
	}
	rows = append(rows, sep, m.field.View(), desk.Paint(m.color, "38;5;221", hint))
	panel := *m.rail
	if m.frozen != nil {
		panel.State = *m.frozen
	}
	bodyText := panel.Join(strings.Join(rows, "\n"), m.width, m.height, m.color)
	if !m.color {
		bodyText = ansi.Strip(bodyText)
	}
	return desk.Frame(bodyText, m.field.Cursor(), m.height-2, w, m.height)
}
