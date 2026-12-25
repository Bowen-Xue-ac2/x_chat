package main

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/Bowen-Xue-ac2/x_work/desk"
	"github.com/Bowen-Xue-ac2/x_work/todo"
	"github.com/kevmo314/wechat-cli/internal/native"
	slack "github.com/kevmo314/wechat-cli/internal/xslack"
)

// A number is only a reference into a displayed snapshot. Every operation
// rechecks provider, workspace and channel before using a message ID.
type workKey struct {
	ws       int
	peer, id string
}
type workRow struct {
	workKey
	name, from, body, root string
	when                   int64
	unread                 int
	outgoing               bool
}
type workChat struct {
	toHub                           bool
	returnList                      *chatLocation
	ctx                             context.Context
	demo, offline, color            bool
	rail                            *desk.Rail
	field                           textinput.Model
	frozen                          *todo.Snapshot
	width, height, scroll, selectAt int
	choices                         []string
	history                         []string
	historyAt                       int
	// Slots 1 and 2 are Slack. Slot 3 is always WeChat.
	spaces                                         [3]*workSlack
	mobile                                         [lastWorkspace + 1]*mobileState
	account                                        *xAccount
	book                                           *xBook
	ws                                             int
	view, peer, thread, query, notice, page, focus string
	reply                                          workKey
	initial                                        tea.Cmd
	rows                                           []workRow
	prev                                           string
	loading                                        bool
	pendingWS                                      int
	taskList                                       *todo.Snapshot
	wxBatches                                      int
	wxInboxStamp                                   int64
	polling                                        [lastWorkspace + 1]bool
	paused                                         [lastWorkspace + 1]bool
	next                                           [lastWorkspace + 1]time.Time
	status                                         [lastWorkspace + 1]string
	remote                                         []workRow
}

func newWorkChat(ctx context.Context, o xFlags, demo bool) *workChat {
	m := &workChat{ctx: ctx, demo: demo, offline: o.offline, color: !o.plain, width: 104, height: 30, field: desk.Input(), view: "home", rail: desk.NewRail(demo, o.offline)}
	var spaces []workSpace
	if demo {
		spaces = []workSpace{{Alias: "studio", Team: "T01"}, {Alias: "lab", Team: "T02"}}
		m.book = xNewBook("demo", chatSnapshot{
			Contacts: map[string]native.Contact{"reader": {Username: "reader", Nickname: "小林"}},
			Messages: []native.Message{{Peer: "reader", From: "reader", ID: "701", Timestamp: 1750000001, Type: 1, Text: "Welcome · 确认发布清单"}, {Peer: xFilePeer, From: "demo", Outgoing: true, ID: "702", Timestamp: 1750000002, Type: 1, Text: "Welcome · 今日笔记"}},
		})
		if t := m.book.threads["reader"]; t != nil {
			t.unread = 1
		}
	} else {
		var e error
		spaces, e = loadWorkSpaces()
		if e != nil {
			m.status[1] = "配置不可用"
			m.status[2] = "配置不可用"
		}
		store, e := xDeviceStore(o)
		if e == nil {
			m.account, e = xAccountFor(store, false)
			m.wxBatches = -1
		}
		if e == nil && m.account != nil {
			b := xNewBook(m.account.owner, m.account.snapshot)
			if e = b.restore(m.account.store, !o.offline); e == nil {
				m.book = b
			}
		}
		if e != nil {
			m.status[3] = xFailure(e)
			m.paused[3] = true
		}
	}
	for i, cfg := range spaces {
		n := i + 1
		s := makeSlack(cfg, demo, o.offline)
		m.spaces[n] = s
		m.status[n] = s.hint
		if demo {
			s.receive(slackInbox(ctx, s.poll, true, nil, 0, true))
			s.seen["C01"] = "1740000000.000000"
		}
	}
	for n := telegramSlot; n <= lastWorkspace; n++ {
		m.mobile[n] = startMobile(n, demo)
		if m.mobile[n].Self == "" {
			m.status[n] = fmt.Sprintf("x_chat -w %d login", n)
		}
	}
	m.rebuild()
	return m
}
func (m *workChat) afterPair() {
	if m.account == nil || m.book == nil {
		if s, e := xDeviceStore(xFlags{}); e == nil {
			if a, e := xAccountFor(s, false); e == nil {
				b := xNewBook(a.owner, a.snapshot)
				if e = b.restore(a.store, true); e == nil {
					m.account = a
					m.book = b
					m.wxBatches = -1
				} else {
					a.close()
				}
			}
		}
	}
	for n := telegramSlot; n <= lastWorkspace; n++ {
		if m.mobile[n] == nil || m.mobile[n].Self == "" {
			m.mobile[n] = startMobile(n, false)
		}
	}
	m.paused[3] = false
	m.next[3] = time.Time{}
	m.rebuild()
}
func (m *workChat) close() {
	for _, s := range m.mobile {
		if s != nil && s.stopping != nil {
			s.stopping()
		}
		if !m.offline {
			_ = s.save()
		}
	}
	if !m.demo && !m.offline {
		for _, s := range m.spaces {
			if s != nil {
				_ = s.saveIndex()
			}
		}
	}
	if m.account != nil {
		m.account.close()
	}
}
func (m *workChat) space(n int) string {
	if n >= telegramSlot && n <= lastWorkspace {
		return deviceName(n)
	}
	if n == 3 {
		return "WeChat"
	}
	if n > 0 && n < 3 && m.spaces[n] != nil {
		return m.spaces[n].Alias
	}
	if n > 0 && n < 3 {
		return fmt.Sprintf("Slack %d", n)
	}
	return "home"
}
func (m *workChat) channel(k workKey) string {
	if k.ws >= telegramSlot && k.ws <= lastWorkspace && m.mobile[k.ws] != nil {
		return m.mobile[k.ws].label(k.peer)
	}
	if k.ws == 3 && m.book != nil {
		return m.book.name(k.peer)
	}
	if k.ws > 0 && k.ws < 3 && m.spaces[k.ws] != nil {
		return m.spaces[k.ws].label(k.peer)
	}
	return k.peer
}
func (m *workChat) slackRow(n int, peer string, v slack.Message) workRow {
	s := m.spaces[n]
	root := v.ThreadTS
	if root == "" {
		root = v.TS
	}
	return workRow{workKey: workKey{n, peer, v.TS}, root: root, name: s.label(peer), from: s.user(v), body: s.text(v), when: workUnix(v.TS), outgoing: v.User != "" && v.User == s.self}
}
func (m *workChat) wxRow(peer string, v native.Message) workRow {
	return workRow{workKey: workKey{3, peer, v.ID}, root: v.ID, name: m.book.name(peer), from: m.book.sender(v), body: xText(v), when: int64(v.Timestamp), outgoing: v.Outgoing}
}
func (m *workChat) listing(n int, mode, q string) []workRow {
	if n >= telegramSlot {
		return m.mobile[n].listing(n, mode, q)
	}
	var rows []workRow
	if n == 3 {
		if m.book == nil {
			return nil
		}
		for _, hit := range m.book.hits(mode, q) {
			v := m.book.last(hit.peer)
			if hit.id != "" {
				v, _ = m.book.get(hit.peer, hit.id)
			}
			row := m.wxRow(hit.peer, v)
			if (mode == "find" || mode == "all") && hit.id == "" {
				row.id = ""
				row.body = "联系人"
				row.from = ""
				row.when = 0
			}
			if t := m.book.threads[hit.peer]; t != nil {
				row.unread = t.unread
			}
			rows = append(rows, row)
		}
		return rows
	}
	s := m.spaces[n]
	if s == nil {
		return nil
	}
	for _, peer := range s.ids() {
		if mode == "dm" && !strings.HasPrefix(peer, "D") {
			continue
		}
		if mode == "channels" && strings.HasPrefix(peer, "D") {
			continue
		}
		unread := s.unread(peer)
		if mode == "unread" && unread == 0 {
			continue
		}
		row := workRow{workKey: workKey{n, peer, ""}, name: s.label(peer)}
		list := s.history[peer]
		if len(list) > 0 {
			row = m.slackRow(n, peer, list[len(list)-1])
		}
		if q != "" && !xContains(row.name+" "+peer, xTokens(q)) {
			continue
		}
		row.unread = unread
		rows = append(rows, row)
	}
	return rows
}
func (m *workChat) results(q string) []workRow {
	var rows []workRow
	seen := map[workKey]bool{}
	put := func(r workRow) {
		if !seen[r.workKey] {
			rows = append(rows, r)
			seen[r.workKey] = true
		}
	}
	words := xTokens(q)
	for n := 1; n <= 2; n++ {
		s := m.spaces[n]
		if s == nil {
			continue
		}
		for _, peer := range s.ids() {
			if xContains(s.label(peer)+" "+peer, words) {
				put(workRow{workKey: workKey{n, peer, ""}, name: s.label(peer), body: "会话"})
			}
			for _, msg := range s.history[peer] {
				if xContains(s.user(msg)+" "+s.text(msg), words) {
					put(m.slackRow(n, peer, msg))
				}
			}
		}
	}
	for _, r := range m.remote {
		put(r)
	}
	for _, r := range m.listing(3, "all", q) {
		put(r)
	}
	for n := telegramSlot; n <= lastWorkspace; n++ {
		for _, r := range m.listing(n, "all", q) {
			put(r)
		}
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if (rows[i].id == "") != (rows[j].id == "") {
			return rows[i].id == ""
		}
		return rows[i].when > rows[j].when
	})
	return rows
}
func (m *workChat) topic() []workRow {
	var out []workRow
	if m.ws >= telegramSlot {
		s := m.mobile[m.ws]
		_, messages := s.visibleRoom(m.ws, m.peer)
		for _, msg := range messages {
			if m.thread != "" && msg.ID != m.thread && msg.Reply != m.thread {
				continue
			}
			out = append(out, s.row(m.ws, msg))
		}
		return out
	}
	if m.ws == 3 && m.book != nil {
		t := m.book.threads[m.peer]
		if t == nil {
			return nil
		}
		for _, v := range t.list {
			if visibleChatMessage(v) {
				out = append(out, m.wxRow(m.peer, v))
			}
		}
	} else if m.ws > 0 && m.ws <= 2 && m.spaces[m.ws] != nil {
		for _, v := range m.spaces[m.ws].history[m.peer] {
			if m.thread != "" && v.ThreadTS != m.thread && v.TS != m.thread {
				continue
			}
			if m.thread == "" && v.ThreadTS != "" && v.ThreadTS != v.TS {
				continue
			}
			out = append(out, m.slackRow(m.ws, m.peer, v))
		}
	}
	return out
}
func (m *workChat) rebuild() {
	m.rows = nil
	switch m.view {
	case "home", "unread":
		for n := 1; n <= lastWorkspace; n++ {
			if m.ws != 0 && n != m.ws {
				continue
			}
			rows := m.listing(n, "ls", "")
			recent := 0
			for _, row := range rows {
				if row.unread == 0 {
					if m.view == "unread" || recent >= 3 || row.id == "" && row.when == 0 {
						continue
					}
					recent++
				}
				m.rows = append(m.rows, row)
			}
		}
		sort.SliceStable(m.rows, func(i, j int) bool {
			a, b := m.rows[i], m.rows[j]
			if (a.unread > 0) != (b.unread > 0) {
				return a.unread > 0
			}
			return a.when > b.when
		})
	case "search":
		m.rows = m.results(m.query)
	case "topic":
		m.rows = m.topic()
	case "page":
	default:
		if m.ws != 0 {
			m.rows = m.listing(m.ws, m.view, m.query)
		}
	}
}

type chatLocation struct {
	ws, scroll int
	mode, q    string
	remote     []workRow
	contacts   map[string]mobileContact
}

func (m *workChat) navigate(ws int, mode, q string) {
	if mode == "topic" && m.view != "topic" {
		prev := &chatLocation{ws: m.ws, mode: m.view, q: m.query, remote: m.remote, scroll: m.scroll}
		if m.ws >= telegramSlot && m.mobile[m.ws] != nil {
			prev.contacts = m.mobile[m.ws].contacts
		}
		m.returnList = prev
	} else if mode != "topic" {
		m.returnList = nil
	}
	if m.ws >= telegramSlot && m.mobile[m.ws] != nil {
		m.mobile[m.ws].contacts = nil
	}
	m.ws = ws
	m.view = mode
	m.peer = ""
	m.thread = ""
	m.query = q
	m.page = ""
	m.focus = ""
	m.reply = workKey{}
	m.scroll = 0
	m.remote = nil
	m.rebuild()
}
func (m *workChat) show(text string) {
	if m.view != "page" {
		m.prev = m.view
	}
	m.page = text
	m.view = "page"
	m.scroll = 0
	m.rows = nil
}
func (m *workChat) back() {
	if m.view == "page" {
		m.page = ""
		if m.prev != "" {
			m.view = m.prev
			m.prev = ""
		} else if m.peer != "" {
			m.view = "topic"
		} else if m.ws != 0 {
			m.view = "ls"
		} else {
			m.view = "home"
		}
		m.rebuild()
		m.scroll = 0
		return
	}
	if m.thread != "" {
		m.thread = ""
		m.reply = workKey{}
		m.scroll = 0
		m.rebuild()
		return
	}
	if m.peer != "" && m.returnList != nil {
		prev := m.returnList
		m.navigate(prev.ws, prev.mode, prev.q)
		if prev.ws >= telegramSlot && m.mobile[prev.ws] != nil {
			m.mobile[prev.ws].contacts = prev.contacts
		}
		m.remote = prev.remote
		m.scroll = prev.scroll
		m.rebuild()
		return
	}
	if m.peer != "" || m.view == "archive" || m.view == "dm" || m.view == "contacts" || m.view == "channels" || m.ws != 0 && m.view == "ls" && m.query != "" {
		m.navigate(m.ws, "ls", "")
		return
	}
	m.navigate(0, "home", "")
}
func (m *workChat) pick(arg string) (workRow, bool) {
	i := xNumber(arg, len(m.rows))
	if i < 0 {
		return workRow{}, false
	}
	return m.rows[i], true
}
func (m *workChat) mark() {
	if m.view != "topic" || m.scroll != 0 || m.offline || m.demo || m.thread != "" {
		return
	}
	if m.ws >= telegramSlot {
		s := m.mobile[m.ws]
		s.Seen[m.peer] = s.Rooms[m.peer].Last
		s.dirty = true
	} else if m.ws == 3 && m.book != nil && !m.paused[3] {
		m.book.markSeen(m.peer)
		if e := m.book.flush(); e != nil {
			m.notice = "本地未读位置暂未保存"
		}
	} else if m.ws > 0 && m.ws <= 2 && len(m.rows) > 0 {
		m.spaces[m.ws].remember(m.peer, m.rows[len(m.rows)-1].id)
	}
}

type chatPulse time.Time
type chatSync struct {
	n          int
	mobile     mobileUpdate
	batch      slackUpdate
	wx         xPull
	health     wxHealth
	batches    int
	inboxStamp int64
}
type workDone struct {
	apply func()
	err   error
}

func pulse() tea.Cmd { return tea.Tick(time.Second, func(t time.Time) tea.Msg { return chatPulse(t) }) }
func (m *workChat) refresh(n int, force bool) tea.Cmd {
	if m.demo || m.offline || m.polling[n] || (!force && (m.paused[n] || time.Now().Before(m.next[n]))) {
		return nil
	}
	parent := m.ctx
	if n >= telegramSlot {
		return m.refreshMobile(n, force)
	}
	if n == 3 {
		if m.account == nil || m.book == nil {
			return nil
		}
		m.polling[n] = true
		a, count := m.account, m.wxBatches
		return func() tea.Msg { return wxJournal(a, count) }
	}
	s := m.spaces[n]
	if s == nil || s.poll == nil {
		return nil
	}
	m.polling[n] = true
	c := s.poll
	dir := force || time.Since(s.checked) > 4*time.Minute
	ids := []string{}
	if m.ws == n && m.peer != "" {
		ids = append(ids, m.peer)
	}
	all := s.ids()
	if !dir && len(all) > 0 {
		for i := 0; i < min(4, len(all)); i++ {
			ids = append(ids, all[(s.rotate+i)%len(all)])
		}
	}
	start := s.rotate
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(parent, 30*time.Second)
		defer cancel()
		return chatSync{n: n, batch: slackInbox(ctx, c, dir, ids, start, false)}
	}
}
func (m *workChat) updates(v chatSync) {
	n := v.n
	m.polling[n] = false
	m.status[n] = ""
	m.paused[n] = false
	if n >= telegramSlot {
		m.receiveMobile(n, v.mobile)
	} else if n == 3 {
		m.status[3] = v.health.hint()
		m.wxBatches = v.batches
		for _, part := range v.wx.pages {
			m.book.ingest(part, true, "")
		}
		if e := m.book.flush(); e != nil {
			m.status[3] = "本地未读位置暂未保存"
		} else if m.account != nil && m.wxInboxStamp != v.inboxStamp {
			if e := m.book.restore(m.account.store, true); e == nil {
				m.wxInboxStamp = v.inboxStamp
			}
		}
		m.next[3] = time.Now().Add(2 * time.Second)
		if v.wx.more {
			m.next[3] = time.Now()
		}
		if v.wx.err != nil {
			m.paused[3] = !v.wx.retry
			m.status[3] = xFailure(v.wx.err)
			m.next[3] = time.Now().Add(time.Minute)
		}
	} else {
		s := m.spaces[n]
		s.receive(v.batch)
		m.status[n] = s.hint
		m.next[n] = time.Now().Add(20 * time.Second)
		if v.batch.err != nil || v.batch.partial {
			m.next[n] = time.Now().Add(75 * time.Second)
		}
	}
	if m.field.Value() == "" && !m.loading && m.scroll == 0 && m.view != "page" {
		m.rebuild()
		m.mark()
	}
}
