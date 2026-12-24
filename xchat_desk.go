package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/Bowen-Xue-ac2/x_work/desk"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/kevmo314/wechat-cli/internal/native"
)

// Use a single view at a time. An implicit peer chosen by the transcript
// renderer is never a read confirmation or a destination on the home screen.
type xDesk struct {
	screen             *xScreen
	live               *xLive
	chat               chatModel
	input              textinput.Model
	home, help         bool
	tab, index, height int
	hits               []xHit
	notice             string
}

var xDeskTabs = []string{"未读", "会话", "联系人", "归档"}

func xNewDesk(ctx context.Context, s *xScreen, backend chatBackend, fetch func(context.Context) xPull) *xDesk {
	b := s.book
	snap := chatSnapshot{Contacts: b.people}
	for _, t := range b.threads {
		snap.Messages = append(snap.Messages, t.list...)
	}
	native.SortMessages(snap.Messages)
	m := newChatModel(ctx, backend, b.owner, s.device, snap, s.offline)
	m.focus = focusSearch
	m.composer.Blur()
	m.composer.Placeholder = "输入消息…"
	m.syncing = false
	in := textinput.New()
	in.Prompt = "  " + s.blue("搜索") + "  "
	in.Placeholder = "联系人与聊天记录"
	in.CharLimit = 180
	in.KeyMap.Paste.SetEnabled(false)
	live := &xLive{ctx: ctx, screen: s, watch: fetch != nil, fetch: fetch}
	d := &xDesk{screen: s, live: live, chat: m, input: in, home: true}
	d.resize(96, 28)
	d.results(false)
	return d
}

func (d *xDesk) restoreDrafts(store nativeStore) error {
	var saved chatDraftState
	err := store.load("drafts.json", &saved)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	m := &d.chat
	if saved.Owner != m.owner {
		return nil
	}
	if saved.Drafts != nil {
		m.drafts = saved.Drafts
	}
	if saved.Failed != nil {
		m.failedDrafts = saved.Failed
	}
	if saved.Replies != nil {
		m.replyTargets = saved.Replies
	}
	if saved.FailedReplies != nil {
		m.failedReplyTargets = saved.FailedReplies
	}
	m.composer.SetValue(m.drafts[m.selected])
	return nil
}
func (d *xDesk) persist(store nativeStore) error {
	if d.screen.offline {
		return nil
	}
	b, m := d.screen.book, &d.chat
	if err := b.flush(); err != nil {
		return err
	}
	if m.selected != "" {
		m.drafts[m.selected] = m.composer.Value()
	}
	unread := map[string]int{}
	for peer, t := range b.threads {
		if t.unread > 0 {
			unread[peer] = t.unread
		}
	}
	return store.save("drafts.json", chatDraftState{Owner: m.owner, Drafts: m.drafts, Failed: m.failedDrafts, Replies: m.replyTargets, FailedReplies: m.failedReplyTargets, Unread: unread})
}

func xFullscreen(parent context.Context, a *xAccount, s *xScreen, peer string) int {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	var fetch func(context.Context) xPull
	if !s.offline {
		fetch = wxSharedPull(a)
	}
	d := xNewDesk(ctx, s, a.service, fetch)
	if err := d.restoreDrafts(a.store); err != nil {
		return xReport(err)
	}
	if peer != "" {
		d.open(xHit{peer: peer})
		if target, ok := s.book.get(peer, s.quoteID); ok && !target.Deleted {
			d.chat.replyTargets[peer] = target
		}
	}
	_, err := tea.NewProgram(d, tea.WithContext(ctx), tea.WithAltScreen(), tea.WithMouseCellMotion(), tea.WithReportFocus()).Run()
	cancel()
	d.live.wg.Wait()
	if err != nil && !(errors.Is(err, tea.ErrProgramKilled) && parent.Err() != nil) {
		return xReport(err)
	}
	if err := d.persist(a.store); err != nil {
		return xReport(err)
	}
	return 0
}

func (d *xDesk) Init() tea.Cmd {
	var focus tea.Cmd
	if d.home {
		focus = d.input.Focus()
	} else {
		focus = d.chat.setFocus(focusCompose)
	}
	return tea.Batch(focus, xTick(), d.live.refresh(false))
}
func (d *xDesk) resize(w, h int) {
	s, m := d.screen, &d.chat
	s.width = max(10, w)
	d.height = max(1, h)
	d.input.Width = max(4, w-11)
	bottom := m.viewport.AtBottom()
	m.width, m.height = s.width, d.height
	m.viewport.Width = max(10, w-4)
	m.viewport.Height = max(1, h-10)
	m.composer.SetWidth(m.viewport.Width)
	m.composer.SetHeight(3)
	m.refreshHistory(bottom)
}
func (d *xDesk) mode() string {
	if d.tab == 3 {
		return "archive"
	}
	if d.tab == 2 {
		return "contacts"
	}
	if strings.TrimSpace(d.input.Value()) != "" {
		return "find"
	}
	if d.tab == 1 {
		return "ls"
	}
	return "home"
}
func (d *xDesk) selected() (xHit, bool) {
	if d.index < 0 || d.index >= len(d.hits) {
		return xHit{}, false
	}
	return d.hits[d.index], true
}
func (d *xDesk) results(hold bool) {
	current, ok := d.selected()
	d.hits = d.screen.book.hits(d.mode(), strings.TrimSpace(d.input.Value()))
	d.index = 0
	if hold && ok {
		for i, h := range d.hits {
			if h == current {
				d.index = i
				break
			}
		}
	}
}
func (d *xDesk) back(clear bool) tea.Cmd {
	m := &d.chat
	d.home = true
	d.help = false
	d.notice = ""
	m.focus = focusSearch
	m.composer.Blur()
	if clear {
		d.tab = 0
		d.input.Reset()
	}
	d.results(!clear)
	return d.input.Focus()
}
func (d *xDesk) open(h xHit) tea.Cmd {
	if h.peer == "" {
		return nil
	}
	m := &d.chat
	d.home = false
	d.input.Blur()
	m.notice = ""
	m.selectPeer(h.peer)
	m.manualMessageSelection = false
	m.selectedMessageID = ""
	m.rebuildRows()
	m.refreshHistory(true)
	cmd := m.setFocus(focusCompose)
	if h.id != "" {
		d.locate(h.id)
	}
	return cmd
}
func (d *xDesk) locate(id string) {
	m := &d.chat
	if _, ok := m.messageStarts[id]; !ok {
		m.notice = "原消息尚未同步"
		return
	}
	m.manualMessageSelection = true
	m.selectedMessageID = id
	m.refreshHistory(false)
	m.viewport.SetYOffset(max(0, m.messageStarts[id]-m.viewport.Height/3))
}
func (d *xDesk) step(step int) {
	m := &d.chat
	t := d.screen.book.threads[m.selected]
	if t == nil {
		return
	}
	pos := len(t.list)
	if m.manualMessageSelection {
		if i, ok := t.index[m.selectedMessageID]; ok {
			pos = i
		}
	} else if step > 0 {
		pos = -1
	}
	for i := pos + step; i >= 0 && i < len(t.list); i += step {
		if visibleChatMessage(t.list[i]) {
			d.locate(t.list[i].ID)
			return
		}
	}
}
func (d *xDesk) jump() {
	if v, ok := d.chat.selectedMessage(); ok && !v.Deleted {
		if ref, ok := native.ReferenceFor(v); ok {
			d.locate(ref.ID)
			return
		}
	}
	d.chat.notice = "选中的消息没有引用"
}
func (d *xDesk) toggleArchive() tea.Cmd {
	peer := d.chat.selected
	if d.home {
		h, ok := d.selected()
		if !ok {
			return nil
		}
		peer = h.peer
	}
	if d.screen.offline {
		d.notice = "离线浏览中，归档设置未更改"
		d.chat.notice = d.notice
		return nil
	}
	b := d.screen.book
	on := !b.archived(peer)
	if err := b.setArchived(peer, on); err != nil {
		d.notice = "归档设置保存失败"
		d.chat.notice = d.notice
		return nil
	}
	focus := d.back(false)
	d.notice = "已移回会话"
	if on {
		d.notice = "已移至归档"
	}
	return focus
}

func (d *xDesk) visible() bool {
	return !d.home && !d.help && d.screen.width >= 34 && d.height >= 14 && d.chat.chatVisible()
}
func (d *xDesk) pull(p xPull) tea.Cmd {
	b, m, sync := d.screen.book, &d.chat, d.live
	sync.busy = false
	bottom := m.viewport.AtBottom()
	changed := false
	for _, page := range p.pages {
		if len(page.Contacts)+len(page.Messages) == 0 {
			continue
		}
		b.ingest(page, true, "")
		m.addMessages(page.Messages, false)
		changed = true
	}
	if changed {
		m.contacts = b.people
		m.rebuildRows()
		m.refreshHistory(bottom)
		if d.home {
			d.results(true)
		}
	}
	if p.err != nil {
		sync.failures++
		if !p.retry {
			sync.watch = false
		}
		sync.next = time.Now().Add(time.Duration(min(60, 3<<min(sync.failures, 4))) * time.Second)
		d.notice = xFailure(p.err) + " · Alt+S 重试"
		return nil
	}
	if sync.failures > 0 || sync.manual {
		d.notice = "已同步"
	}
	sync.failures = 0
	sync.manual = false
	sync.last = time.Now()
	sync.next = sync.last.Add(3 * time.Second)
	if p.more && sync.watch && !m.sending {
		return sync.refresh(false)
	}
	return nil
}
func (d *xDesk) forward(msg tea.Msg) tea.Cmd {
	m := &d.chat
	contactWasOpen := m.contactUI.Open
	model, cmd := m.update(msg)
	d.chat = model.(chatModel)
	if contactWasOpen && !m.contactUI.Open {
		if k, ok := msg.(tea.KeyMsg); ok && k.String() == "enter" && m.selected != "" {
			return d.open(xHit{peer: m.selected})
		}
		if d.home {
			return d.back(false)
		}
	}
	switch v := msg.(type) {
	case chatSendResult:
		if v.Accepted {
			d.screen.book.ingest(chatSyncResult{Messages: []native.Message{v.Message}}, true, "")
		}
		m.notice = xSendNotice(v)
		d.live.next = time.Now()
		if d.home {
			d.results(true)
			d.notice = m.notice
		}
	case chatContactResult:
		if d.home {
			d.results(true)
		}
	}
	return cmd
}
func (d *xDesk) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	cmd := d.handle(msg)
	if !d.visible() || d.screen.offline {
		return d, cmd
	}
	m, b := &d.chat, d.screen.book
	if m.viewport.AtBottom() {
		if t := b.threads[m.selected]; t != nil && t.unread != 0 {
			b.markSeen(m.selected)
		}
		if b.flush() != nil {
			m.notice = "未能保存本机未读位置"
		}
	}
	return d, tea.Batch(cmd, m.scheduleRead(), m.scheduleRoster())
}

func (d *xDesk) handle(msg tea.Msg) tea.Cmd {
	m := &d.chat
	switch v := msg.(type) {
	case tea.WindowSizeMsg:
		d.resize(v.Width, v.Height)
		return nil
	case tea.FocusMsg:
		m.terminalFocused = true
		return nil
	case tea.BlurMsg:
		m.terminalFocused = false
		return nil
	case xBeat:
		if d.live.watch && !d.live.busy && !m.sending && time.Now().After(d.live.next) {
			return tea.Batch(xTick(), d.live.refresh(false))
		}
		return xTick()
	case xPulled:
		return d.pull(v.p)
	case chatReadDue:
		if !d.visible() {
			delete(m.readScheduled, v.Peer+"/"+v.MessageID)
			return nil
		}
		return d.forward(msg)
	case chatReadResult, chatRoomResult, chatSendResult, chatContactResult, chatTranslationResult, chatLinkResult, chatAttachmentResult:
		return d.forward(msg)
	case tea.MouseMsg:
		if d.help || m.contactUI.Open || m.mediaOpen || m.actionsOpen || d.screen.width < 34 || d.height < 14 {
			return nil
		}
		return d.mouse(v)
	case tea.KeyMsg:
		if !v.Paste {
			key := v.String()
			if key == "ctrl+c" || key == "ctrl+q" {
				if m.sending || m.contactUI.Busy {
					m.notice = "操作进行中，稍后退出"
					d.notice = m.notice
					return nil
				}
				return tea.Quit
			}
			if d.screen.width < 34 || d.height < 14 {
				return nil
			}
			if d.help {
				d.help = false
				return nil
			}
			if m.contactUI.Open || m.actionsOpen || m.mediaOpen {
				return d.forward(msg)
			}
			switch key {
			case "ctrl+g":
				d.help = true
				return nil
			case "ctrl+k", "ctrl+n":
				return d.back(true)
			case "alt+a":
				return d.toggleArchive()
			case "alt+c":
				d.input.Blur()
				return m.openContacts()
			case "alt+s":
				if d.live.fetch == nil || d.live.busy || m.sending {
					return nil
				}
				d.live.watch = true
				return d.live.refresh(true)
			}
			if d.home {
				switch key {
				case "tab", "shift+tab":
					delta := 1
					if key == "shift+tab" {
						delta = -1
					}
					d.tab = (d.tab + len(xDeskTabs) + delta) % len(xDeskTabs)
					d.results(false)
					return nil
				case "esc":
					return d.back(true)
				case "up", "down", "pgup", "pgdown":
					step := 1
					if key == "pgup" || key == "pgdown" {
						step = d.slots()
					}
					if key == "up" || key == "pgup" {
						step = -step
					}
					d.shift(step)
					return nil
				case "enter":
					if nav := desk.Navigate(d.input.Value()); nav != desk.Stay {
						if m.sending || m.contactUI.Busy {
							return nil
						}
						if nav == desk.Parent && d.tab != 0 {
							return d.back(true)
						}
						d.screen.toHub = true
						return tea.Quit
					}
					if h, ok := d.selected(); ok {
						return d.open(h)
					}
					return nil
				}
			} else {
				switch key {
				case "esc":
					return d.back(false)
				case "ctrl+p":
					return nil
				case "alt+j":
					d.jump()
					return nil
				case "up", "down":
					if m.composer.Value() != "" {
						var cmd tea.Cmd
						m.composer, cmd = m.composer.Update(msg)
						return cmd
					}
					step := -1
					if key == "down" {
						step = 1
					}
					d.step(step)
					return nil
				case "enter", "ctrl+s":
					if nav := desk.Navigate(m.composer.Value()); nav != desk.Stay {
						if m.sending || m.contactUI.Busy {
							return nil
						}
						m.composer.Reset()
						if nav == desk.Parent {
							return d.back(false)
						}
						d.screen.toHub = true
						return tea.Quit
					}
					if d.screen.offline {
						m.notice = "离线浏览中，未发送"
						return nil
					}
					if m.sending || !xValidPeer(m.selected) || !xValidText(m.composer.Value()) {
						return nil
					}
					if ref, ok := m.replyTargets[m.selected]; ok {
						current, found := d.screen.book.get(m.selected, ref.ID)
						if !found || ref.Peer != m.selected || current.Deleted || !xQuotable(current) {
							m.notice = "原消息已失效，Ctrl+X 取消引用"
							return nil
						}
						m.replyTargets[m.selected] = current
					}
					return m.submit()
				case "ctrl+r":
					if v, ok := m.selectedMessage(); ok && xQuotable(v) {
						return m.beginReply(v)
					}
					m.notice = "请先选择可引用的消息"
					return nil
				}
			}
		}
	}
	if m.contactUI.Open || m.actionsOpen || m.mediaOpen || !d.home {
		return d.forward(msg)
	}
	prev := d.input.Value()
	var cmd tea.Cmd
	d.input, cmd = d.input.Update(msg)
	if prev != d.input.Value() {
		d.results(false)
	}
	return cmd
}

func (d *xDesk) shift(n int) { d.index = max(0, min(len(d.hits)-1, d.index+n)) }
func (d *xDesk) mouse(v tea.MouseMsg) tea.Cmd {
	m := &d.chat
	if v.Button == tea.MouseButtonWheelDown || v.Button == tea.MouseButtonWheelUp {
		step := 3
		if v.Button == tea.MouseButtonWheelUp {
			step = -3
		}
		if d.home {
			d.shift(step)
			return nil
		}
		m.viewport.SetYOffset(max(0, m.viewport.YOffset+step))
		return nil
	}
	if v.Action != tea.MouseActionPress {
		return nil
	}
	if d.home {
		row := v.Y - d.listTop()
		at := d.start() + row
		if v.Button == tea.MouseButtonLeft && row >= 0 && row < d.slots() && at < len(d.hits) {
			d.index = at
			return d.open(d.hits[at])
		}
		return nil
	}
	if v.Y < 2 || v.Y >= 2+m.viewport.Height {
		return nil
	}
	i := m.viewport.YOffset + v.Y - 2
	if i < 0 || i >= len(m.historyHits) {
		return nil
	}
	h := m.historyHits[i]
	if h.MessageID == "" {
		return nil
	}
	if h.QuoteTargetID != "" && v.Button == tea.MouseButtonLeft {
		d.locate(h.QuoteTargetID)
		return nil
	}
	m.manualMessageSelection = true
	m.selectedMessageID = h.MessageID
	m.refreshHistory(false)
	if v.Button == tea.MouseButtonRight {
		if q, ok := m.selectedMessage(); ok && xQuotable(q) {
			return m.beginReply(q)
		}
	}
	return nil
}

func (d *xDesk) listTop() int {
	if d.screen.width < 66 {
		return 7
	}
	return 6
}
func (d *xDesk) slots() int { return max(1, d.height-d.listTop()-3) }
func (d *xDesk) start() int { return max(0, min(d.index-d.slots()/2, len(d.hits)-d.slots())) }
func (d *xDesk) state() string {
	if d.screen.offline {
		return "本机浏览"
	}
	if d.live.busy {
		return "收取中…"
	}
	if d.live.failures != 0 {
		return "同步异常 · Alt+S"
	}
	if d.live.last.IsZero() {
		return "连接中"
	}
	return "同步 " + d.live.last.Format("15:04:05")
}
func (d *xDesk) homeView() string {
	s := d.screen
	tabs := make([]string, len(xDeskTabs))
	for i, v := range xDeskTabs {
		if i == d.tab {
			tabs[i] = s.gold("› " + v)
		} else {
			tabs[i] = s.dim(v)
		}
	}
	heading := strings.Join(tabs, "   ")
	if d.mode() == "find" {
		heading = s.purple("联系人与聊天记录")
	}
	lines := []string{s.heading(s.offline), "", d.input.View(), "", "  " + heading + s.blue(fmt.Sprintf("   %d", len(d.hits))), ""}
	start := d.start()
	for i := start; i < min(start+d.slots(), len(d.hits)); i++ {
		lines = append(lines, s.row(d.hits[i], i+1, d.mode(), d.input.Value(), i == d.index))
	}
	if len(d.hits) == 0 {
		label := "没有匹配结果"
		if d.mode() == "home" {
			label = "没有未读消息"
		}
		if d.mode() == "archive" {
			label = "没有匹配的归档"
		}
		lines = append(lines, "  "+s.dim(label))
	}
	for len(lines) < d.slots()+6 {
		lines = append(lines, "")
	}
	hint := "  ↑↓ 选择   Enter 打开   Tab 分类   Alt+A 归档或移回   Ctrl+G 帮助   Ctrl+Q 退出"
	if s.width < 66 {
		hint = "  ↑↓ 选择  Enter 打开  Tab 分类  Ctrl+G 帮助"
	}
	lines = append(lines, "", "  "+s.green(d.state())+"   "+s.gold(d.notice), s.dim(hint))
	return strings.Join(lines, "\n")
}
func (d *xDesk) detail() string {
	s, m := d.screen, &d.chat
	bar := s.dim("  " + strings.Repeat("─", max(2, s.width-4)))
	header := "  " + s.blue("‹ Esc") + "   " + s.green(xShort(s.book.name(m.selected), max(8, s.width/3))) + "  " + s.dim(xShort(m.selected, 28))
	status := m.notice
	if d.live.failures != 0 || status == "" {
		status = d.state()
	}
	if m.sending {
		status = "等待微信回执…"
	}
	note := "  " + s.dim(status)
	if target, ok := m.replyTargets[m.selected]; ok {
		title := "原消息已失效"
		if v, ok := s.book.get(m.selected, target.ID); ok && !v.Deleted {
			title = s.book.sender(v) + " · " + xText(v)
		}
		note = "  " + s.gold("引用  Ctrl+X 取消") + "  " + s.dim(xShort(title, max(8, s.width-25)))
	}
	hint := "  ↑↓ 选消息   Ctrl+R 引用   Alt+J 跳原文   Enter 发送   Alt+Enter 换行   Ctrl+G 帮助"
	if s.width < 66 {
		hint = "  ↑↓ 选择  Ctrl+R 引用  Enter 发送  Ctrl+G 帮助"
	}
	if s.offline {
		hint = "  ↑↓ 选消息   Alt+J 跳原文   Esc 返回   Ctrl+G 帮助"
	}
	indent := func(body string) string { return "  " + strings.ReplaceAll(body, "\n", "\n  ") }
	return strings.Join([]string{header, bar, indent(m.viewport.View()), bar, note, indent(m.composer.View()), "", s.blue(hint)}, "\n")
}
func (d *xDesk) View() string {
	m, s := &d.chat, d.screen
	if s.width < 34 || d.height < 14 {
		return "x_chat · 34 × 14\nCtrl+Q 退出"
	}
	if m.contactUI.Open || m.mediaOpen || m.actionsOpen {
		return m.View()
	}
	var body string
	switch {
	case d.help:
		body = s.title("快捷键") + "\n\n" + strings.Join([]string{
			"  首页输入关键词    搜索联系人和聊天记录",
			"  Tab / Shift+Tab   切换未读、会话、联系人、归档",
			"  Alt+A   归档 / 移回     Alt+C   管理联系人",
			"  ↑↓ 选消息   Ctrl+R 引用   Ctrl+X 取消引用",
			"  Alt+J 定位原消息   PgUp / PgDn 翻页",
			"  Enter 发送一次    Alt+Enter 换行",
			"  Ctrl+O 附件   Ctrl+E 详情   Ctrl+T 翻译",
			"  Ctrl+Y 取回失败草稿     Alt+S 刷新",
			"  Esc 返回   Ctrl+K 新搜索   Ctrl+Q 退出",
			"  任意键关闭帮助",
		}, "\n")
	case d.home:
		body = d.homeView()
	default:
		body = d.detail()
	}
	lines := strings.Split(body, "\n")
	for i, l := range lines {
		lines[i] = ansi.Truncate(l, s.width-1, "…")
	}
	return strings.Join(lines[:min(len(lines), d.height)], "\n")
}
