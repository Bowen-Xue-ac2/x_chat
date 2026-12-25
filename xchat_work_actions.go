package main

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/Bowen-Xue-ac2/x_work/desk"
	"github.com/Bowen-Xue-ac2/x_work/todo"
	"github.com/kevmo314/wechat-cli/internal/native"
	slack "github.com/kevmo314/wechat-cli/internal/xslack"
)

func (m *workChat) fail(s string) tea.Cmd { m.notice = s; return nil }
func (m *workChat) action(f func(context.Context) (func(), error)) tea.Cmd {
	m.loading = true
	parent := m.ctx
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(parent, 55*time.Second)
		defer cancel()
		done, e := f(ctx)
		return workDone{done, e}
	}
}
func (m *workChat) workspaceID(arg string) int {
	arg = strings.ToLower(strings.TrimSpace(arg))
	switch arg {
	case "wx", "wechat", "weixin", "微信":
		return 3
	case "s1", "slack1":
		return 1
	case "s2", "slack2":
		return 2
	}
	if slot := deviceSlot(arg); slot != 0 {
		return slot
	}
	if arg == "" {
		return 0
	}
	for n := 1; n <= lastWorkspace; n++ {
		if arg == strconv.Itoa(n) || strings.EqualFold(arg, m.space(n)) || n < 3 && m.spaces[n] != nil && strings.EqualFold(arg, m.spaces[n].Team) {
			return n
		}
	}
	return 0
}

func (m *workChat) selectWS(arg string) tea.Cmd {
	if arg == "" {
		var lines []string
		for i := 1; i <= lastWorkspace; i++ {
			label := fmt.Sprintf("  F%d   ws %d   %s", i, i, m.space(i))
			if i == m.ws {
				label += "  ← 当前"
			}
			lines = append(lines, label)
		}
		m.show(strings.Join(lines, "\n"))
		return m.fail("输入 1–5 切换工作区 · Esc 返回")
	}
	n := m.workspaceID(arg)
	if n == 0 {
		return m.fail("选择 1 / 2 / 3 / 4 / 5 · ws 查看工作区")
	}
	return m.switchWorkspace(n)
}

func (m *workChat) switchWorkspace(n int) tea.Cmd {
	// A foreground command owns the current peer until its completion callback runs.
	if m.loading {
		m.pendingWS = n
		return nil
	}
	saving := m.view == "topic" && strings.TrimSpace(m.field.Value()) != ""
	if saving && !m.keepInput() {
		return nil
	}
	m.field.Reset()
	m.choices, m.frozen = nil, nil
	m.prev = ""
	m.navigate(n, "ls", "")
	if !saving {
		m.notice = fmt.Sprintf("%d %s · open N 进入会话 · ws 切换", n, m.space(n))
	}
	return m.refresh(n, false)
}
func (m *workChat) openPeer(k workKey, thread string) tea.Cmd {
	if k.ws < 1 || k.ws > lastWorkspace || k.peer == "" {
		return m.fail("请选择有效会话")
	}
	apply := func() {
		m.navigate(k.ws, "topic", "")
		m.peer = k.peer
		m.thread = thread
		m.focus = k.id
		m.rebuild()
		if k.id != "" && k.id != m.lastID() {
			for i, r := range m.rows {
				if r.id == k.id {
					m.scroll = max(0, len(m.rows)-i-max(2, m.height/3))
					break
				}
			}
		}
		m.mark()
	}
	if k.ws >= telegramSlot {
		return m.openMobile(k, thread, apply)
	}
	if k.ws == 3 {
		if m.book == nil {
			return m.fail("微信不可用")
		}
		if _, ok := m.book.people[k.peer]; !ok && m.book.threads[k.peer] == nil && k.peer != xFilePeer {
			return m.fail("会话不在当前账号")
		}
		apply()
		return nil
	}
	s := m.spaces[k.ws]
	if m.offline && s != nil {
		if _, ok := s.channels[k.peer]; !ok {
			return m.fail("此会话不在本机索引")
		}
		apply()
		return nil
	}
	if s == nil || s.api == nil {
		return m.fail("Slack 未连接")
	}
	q := slack.Query{Kind: "history", Channel: k.peer, Limit: 60}
	if thread != "" {
		q.Kind = "thread"
		q.TS = thread
		q.Limit = 100
	}
	c := s.api
	return m.action(func(ctx context.Context) (func(), error) {
		p, e := c.Read(ctx, q, true)
		if e != nil {
			return nil, e
		}
		return func() {
			if _, ok := s.channels[k.peer]; !ok {
				s.channels[k.peer] = slack.Channel{ID: k.peer}
			}
			s.merge(k.peer, p.Messages)
			s.cursors[k.peer+thread] = p.Next
			apply()
		}, nil
	})
}
func (m *workChat) lastID() string {
	if len(m.rows) == 0 {
		return ""
	}
	return m.rows[len(m.rows)-1].id
}
func (m *workChat) open(arg string) tea.Cmd {
	if row, ok := m.pick(arg); ok {
		if m.view == "topic" {
			if m.ws == 3 || m.ws >= telegramSlot {
				m.show(row.from + "\n\n" + row.body)
				return nil
			}
			return m.openPeer(row.workKey, row.root)
		}
		if m.view == "search" && row.ws < 3 && row.root != "" && row.root != row.id {
			return m.openPeer(row.workKey, row.root)
		}
		return m.openPeer(row.workKey, "")
	}
	if m.ws == 0 || arg == "" {
		return m.fail("open 编号 · 或先选择工作区")
	}
	if m.ws >= telegramSlot {
		return m.resolveMobile(arg)
	}
	if m.ws == 3 && m.book != nil {
		ids := m.book.matchName(arg)
		if c, ok := m.book.people[arg]; ok && c.Username == arg && !slices.Contains(ids, arg) {
			ids = append(ids, arg)
		}
		if len(ids) == 1 {
			return m.openPeer(workKey{3, ids[0], ""}, "")
		}
		return m.fail("联系人不唯一或未找到，请 search 后按编号打开")
	}
	if m.ws < 3 && m.spaces[m.ws] != nil {
		s := m.spaces[m.ws]
		for id := range s.channels {
			name := s.label(id)
			if strings.EqualFold(id, arg) || strings.EqualFold(name, arg) || strings.EqualFold(strings.TrimPrefix(name, "#"), arg) {
				return m.openPeer(workKey{m.ws, id, ""}, "")
			}
		}
		if len(arg) > 2 && strings.ContainsAny(arg[:1], "CGD") {
			return m.openPeer(workKey{m.ws, arg, ""}, "")
		}
	}
	return m.fail("找不到会话 · ls 或 open 编号")
}
func (m *workChat) more() tea.Cmd {
	if m.ws >= telegramSlot && m.peer != "" {
		return m.moreMobile()
	}
	if m.peer == "" || m.ws == 3 {
		m.scroll += max(1, m.height-8)
		return nil
	}
	s := m.spaces[m.ws]
	key := m.peer + m.thread
	if s == nil || s.api == nil || s.cursors[key] == "" {
		return m.fail("没有更早的消息")
	}
	q := slack.Query{Kind: "history", Channel: m.peer, Limit: 60, Cursor: s.cursors[key]}
	if m.thread != "" {
		q.Kind = "thread"
		q.TS = m.thread
		q.Limit = 100
	}
	c := s.api
	return m.action(func(ctx context.Context) (func(), error) {
		p, e := c.Read(ctx, q, true)
		if e != nil {
			return nil, e
		}
		return func() {
			s.merge(q.Channel, p.Messages)
			s.cursors[key] = p.Next
			m.rebuild()
			m.scroll += max(1, m.height-8)
		}, nil
	})
}
func (m *workChat) direct(arg string) tea.Cmd {
	if arg == "" {
		if m.ws == 3 {
			m.navigate(3, "contacts", "")
		} else {
			m.navigate(m.ws, "dm", "")
		}
		return nil
	}
	if m.ws >= 3 || m.offline {
		return m.open(arg)
	}
	s := m.spaces[m.ws]
	if s == nil || s.api == nil {
		return m.fail("Slack 未连接")
	}
	c, n := s.api, m.ws
	return m.action(func(ctx context.Context) (func(), error) {
		uid, e := c.Resolve(ctx, strings.TrimPrefix(arg, "@"))
		if e != nil {
			return nil, e
		}
		id, e := c.DM(ctx, strings.TrimPrefix(arg, "@"))
		if e != nil {
			return nil, e
		}
		p, e := c.Read(ctx, slack.Query{Kind: "history", Channel: id, Limit: 60}, true)
		if e != nil {
			return nil, e
		}
		return func() {
			s.channels[id] = slack.Channel{ID: id, User: uid}
			s.merge(id, p.Messages)
			s.cursors[id] = p.Next
			m.navigate(n, "topic", "")
			m.peer = id
			m.rebuild()
			m.mark()
		}, nil
	})
}
func (m *workChat) send(text string) tea.Cmd {
	return m.dispatchPost(text, false)
}
func (m *workChat) dispatchPost(text string, card bool) tea.Cmd {
	if m.view != "topic" || m.peer == "" {
		return m.fail("先 open 会话，再输入正文")
	}
	if m.offline {
		return m.fail("离线模式未发送")
	}
	text = strings.TrimSpace(text)
	dry := false
	for {
		i := strings.LastIndexAny(text, " \t\n")
		flag := text[i+1:]
		if flag != "--apply" && flag != "--dry-run" {
			break
		}
		dry = dry || flag == "--dry-run"
		text = strings.TrimSpace(text[:i+1])
	}
	if dry {
		// A preview completes this one-shot reply, even with an empty body.
		m.reply = workKey{}
	}
	if !xValidText(text) || text == "--apply" || text == "--dry-run" {
		return m.fail("请输入正文")
	}
	n, peer, reply := m.ws, m.peer, m.reply
	if card && n >= 3 {
		return m.fail("此处可用 todo N 添加待办")
	}
	if reply.id != "" && (reply.peer != peer || reply.ws != n) {
		return m.fail("引用目标已改变，Esc 取消")
	}
	if dry {
		return m.fail("预览 · " + m.space(n) + " / " + m.channel(workKey{ws: n, peer: peer}) + " · 未发送")
	}
	return m.postCheckpoint(text, card, reply, nil)
}
func (m *workChat) postText(text string, card bool, reply workKey) tea.Cmd {
	n, peer := m.ws, m.peer
	if n >= telegramSlot {
		return m.mobilePost(text, reply)
	}
	if n == 3 {
		if m.book == nil || m.paused[3] && !m.demo || !m.demo && m.account == nil {
			return m.fail("微信会话不可写")
		}
		if !m.demo && wxStatus(m.account.store).State == "login" {
			return m.fail("微信授权失效 · 输入 pair 3 重新扫码 · 未发送")
		}
		d := xDraft{owner: m.book.owner, peer: peer, text: text}
		if reply.id != "" {
			target, ok := m.book.get(peer, reply.id)
			if !ok || !xQuotable(target) {
				return m.fail("引用不存在或已撤回")
			}
			d.target = &target
			d.publicName = publicQuoteName(m.book.people, target)
		}
		if !d.validFor(m.book.owner, peer) {
			return m.fail("正文或引用无效")
		}
		account, demo := m.account, m.demo
		m.reply = workKey{}
		return m.action(func(ctx context.Context) (func(), error) {
			var r chatSendResult
			if demo {
				body := text
				if d.target != nil {
					body = "↪ " + d.target.Text + " · " + text
				}
				r = chatSendResult{Peer: peer, Accepted: true, Message: native.Message{ID: strconv.FormatInt(time.Now().UnixNano(), 10), From: d.owner, Peer: peer, Outgoing: true, Timestamp: uint32(time.Now().Unix()), Type: 1, Text: body}}
			} else {
				r = xDispatch(ctx, account.service, d.owner, peer, d)
			}
			if !r.Accepted {
				return nil, errors.New(xSendNotice(r))
			}
			return func() {
				m.notice = xSendNotice(r)
				if demo {
					m.notice = "DEMO · 仅本机"
				}
				if r.Accepted {
					m.book.ingest(chatSyncResult{Messages: []native.Message{r.Message}}, true, peer)
					m.scroll = 0
					m.focus = ""
					m.rebuild()
					m.mark()
				}
			}, nil
		})
	}
	s := m.spaces[n]
	if s == nil || s.api == nil {
		return m.fail("Slack 未连接")
	}
	root := ""
	if reply.id != "" {
		for _, v := range s.history[peer] {
			if v.TS == reply.id {
				root = v.ThreadTS
				if root == "" {
					root = v.TS
				}
				break
			}
		}
		if root == "" {
			return m.fail("找不到此会话的引用消息")
		}
	}
	// Thread browsing alone never arms a reply.
	refs, c := maps.Clone(s.refs), s.api
	m.reply = workKey{}
	return m.action(func(ctx context.Context) (func(), error) {
		post := slack.Post{Rich: true, Channel: peer, TS: root}
		var e error
		if card {
			owner, rest, _ := strings.Cut(text, " ")
			due, title, _ := strings.Cut(strings.TrimSpace(rest), " ")
			post, e = c.TaskPost(ctx, post, strings.TrimPrefix(owner, "@"), due, title)
		} else {
			post.Text, e = c.Compose(ctx, text, refs)
		}
		if e != nil {
			return nil, e
		}
		ts, e := c.Send(ctx, post)
		if e != nil {
			return nil, e
		}
		user := c.Self()
		return func() {
			v := slack.Message{TS: ts, ThreadTS: root, User: user, Text: post.Text}
			if root != "" {
				for i := range s.history[peer] {
					if s.history[peer][i].TS == root {
						s.history[peer][i].Replies++
					}
				}
			}
			s.merge(peer, []slack.Message{v})
			m.thread = root
			m.focus = ""
			m.scroll = 0
			m.rebuild()
			m.mark()
			m.notice = "✓ " + m.space(n) + " / " + s.label(peer) + " · " + ts
			if s.demo {
				m.notice = "DEMO · 仅本机"
			}
		}, nil
	})
}
func (m *workChat) replyTo(tail string) tea.Cmd {
	m.reply = workKey{}
	num, body := xWords(tail)
	row, ok := m.pick(num)
	if !ok || m.view != "topic" || row.peer != m.peer || row.ws != m.ws || row.id == "" {
		return m.fail("在会话里使用 reply 消息编号 [正文]")
	}
	if row.ws == 3 {
		if v, found := m.book.get(row.peer, row.id); !found || !xQuotable(v) {
			return m.fail("此消息无法引用")
		}
	}
	m.reply = row.workKey
	if body != "" {
		cmd := m.send(body)
		m.reply = workKey{}
		return cmd
	}
	return m.fail("↪ " + row.from + " · " + xShort(row.body, 50) + "   Esc 取消")
}
func (m *workChat) tag(arg string) (string, todo.Origin, error) {
	row, ok := m.pick(arg)
	if !ok || row.id == "" {
		return "", todo.Origin{}, errors.New("todo 消息编号 [自定义标题]")
	}
	return m.rowOrigin(row)
}
func (m *workChat) rowOrigin(row workRow) (string, todo.Origin, error) {
	src := todo.Origin{Peer: row.peer, Item: row.id}
	if row.ws >= telegramSlot {
		src.App = strings.ToLower(m.space(row.ws))
		src.Space = m.mobile[row.ws].Self
	} else if row.ws == 3 {
		if m.book == nil {
			return "", src, errors.New("微信未连接")
		}
		src.App = "wechat"
		src.Space = m.book.owner
	} else {
		s := m.spaces[row.ws]
		src.App = "slack"
		src.Space = s.Team
		src.URL = "https://app.slack.com/client/" + s.Team + "/" + row.peer + "/thread/" + row.peer + "-" + row.root
	}
	title := row.body
	if title == "" {
		title = row.name
	}
	return title, src, nil
}
func (m *workChat) tasks(tail string) tea.Cmd {
	args := strings.Fields(tail)
	seen, b := m.rail.State, m.rail.Board
	if m.frozen != nil {
		seen = *m.frozen
	}
	if ref, ok := todo.DetailRef(args); ok {
		if ref == "" {
			return m.fail("todo open T01")
		}
		m.rail.TaskCommand("todo open "+ref, seen, false)
		return nil
	}
	if m.offline {
		if tail != "" && tail != "list" && tail != "ls" {
			return m.fail("offline")
		}
		m.taskList = &seen
		m.show(seen.List())
		return nil
	}
	if b == nil {
		return m.fail(todo.ErrLogin.Error())
	}
	if m.view == "page" && m.taskList != nil && strings.HasPrefix(strings.TrimSpace(m.page), "◆  Todoist ·") {
		seen = *m.taskList
	}
	var title string
	var src todo.Origin
	var err error
	if len(args) > 0 {
		title, src, err = m.tag(args[0])
	}
	return m.action(func(ctx context.Context) (func(), error) {
		result, e := b.Execute(ctx, seen, args, func(string) (string, todo.Origin, error) { return title, src, err })
		if e != nil {
			return nil, e
		}
		return func() {
			m.rail.State = result
			m.taskList = &result
			m.rail.Alert = ""
			if len(args) == 0 || args[0] == "ls" || args[0] == "list" {
				m.show(result.List())
			} else {
				m.notice = fmt.Sprintf("✓ Todoist · %d", len(result.Items))
				if m.view == "page" {
					m.page = result.List()
				}
			}
		}, nil
	})
}
func (m *workChat) find(tail string) tea.Cmd {
	remote := strings.HasPrefix(tail, "--remote ")
	q := strings.TrimSpace(strings.TrimPrefix(tail, "--remote "))
	if q == "" || q == "--remote" {
		return m.fail("search [--remote] 关键词")
	}
	m.navigate(0, "search", q)
	m.notice = "跨区本机索引 · search --remote 关键词 可加查 Slack"
	if !remote || m.offline {
		return nil
	}
	clients := map[int]*slack.Client{}
	rooms := map[int][]string{}
	searchOK := map[int]bool{}
	for i := 1; i <= 2; i++ {
		if s := m.spaces[i]; s != nil && s.api != nil {
			clients[i] = s.api
			rooms[i] = s.ids()
			searchOK[i] = s.searchOK
		}
	}
	return m.action(func(ctx context.Context) (func(), error) {
		pages := map[int][]slack.Match{}
		type result struct {
			n       int
			hits    []slack.Match
			sampled map[string]slack.Page
			partial bool
		}
		out := make(chan result, len(clients))
		for i, c := range clients {
			go func() {
				r := result{n: i}
				defer func() { out <- r }()
				if searchOK[i] {
					hits, e := c.Search(ctx, q)
					if e == nil {
						r.hits = hits
						r.partial = len(hits) == 100
						return
					}
				}
				r.sampled = map[string]slack.Page{}
				ids := rooms[i]
				if len(ids) == 0 {
					chs, e := c.Joined(ctx)
					if e != nil {
						r.partial = true
						return
					}
					for _, ch := range chs {
						ids = append(ids, ch.ID)
					}
				}
				for _, id := range ids {
					if ctx.Err() != nil {
						r.partial = true
						break
					}
					page, e := c.Read(ctx, slack.Query{Kind: "history", Channel: id, Limit: 100}, true)
					if e != nil {
						r.partial = true
						if strings.Contains(e.Error(), "rate limited") {
							break
						}
						continue
					}
					r.sampled[id] = page
					if page.More {
						r.partial = true
					}
				}
			}()
		}
		all := []result{}
		for range clients {
			r := <-out
			all = append(all, r)
			if r.sampled == nil {
				pages[r.n] = r.hits
			}
		}
		return func() {
			scanned := 0
			partial := ""
			for _, r := range all {
				if r.partial {
					partial = " · 部分结果"
				}
				for id, page := range r.sampled {
					s := m.spaces[r.n]
					if _, ok := s.channels[id]; !ok {
						s.channels[id] = slack.Channel{ID: id}
					}
					s.merge(id, page.Messages)
					scanned++
				}
			}
			for n, hits := range pages {
				s := m.spaces[n]
				for _, v := range hits {
					if _, ok := s.channels[v.Channel.ID]; !ok {
						s.channels[v.Channel.ID] = v.Channel
					}
					m.remote = append(m.remote, m.slackRow(n, v.Channel.ID, v.Message))
				}
			}
			m.rebuild()
			m.notice = fmt.Sprintf("Slack 搜索 %d 区 · 另查 %d 个会话各最近 100 条%s", len(pages), scanned, partial)
		}, nil
	})
}
func (m *workChat) slackTools(verb, tail string) tea.Cmd {
	if m.ws >= telegramSlot {
		return m.mobileTools(verb, tail)
	}
	if m.ws < 1 || m.ws > 2 || m.spaces[m.ws] == nil || m.spaces[m.ws].api == nil {
		return m.fail("请选择已连接的 Slack 工作区")
	}
	s := m.spaces[m.ws]
	c := s.api
	if verb == "people" || verb == "who" {
		var names []string
		for id, name := range s.names {
			if tail == "" || xContains(name+" "+id, xTokens(tail)) {
				names = append(names, "@"+name+"  "+id)
			}
		}
		sort.Strings(names)
		m.show(strings.Join(names, "\n"))
		return nil
	}
	if verb == "emoji" || verb == "permissions" {
		return m.action(func(ctx context.Context) (func(), error) {
			var items []string
			var e error
			if verb == "emoji" {
				items, e = c.Emoji(ctx)
			} else {
				items, e = c.Permissions(ctx)
			}
			if e != nil {
				return nil, e
			}
			return func() {
				if verb == "emoji" {
					for _, name := range items {
						s.refs[":"+name+":"] = ""
					}
				}
				m.show(strings.Join(items, "  "))
			}, nil
		})
	}
	num, data := xWords(tail)
	row, ok := m.pick(num)
	if !ok || m.view != "topic" || row.peer != m.peer || row.ws != m.ws || row.id == "" {
		return m.fail(verb + " 消息编号 [内容]")
	}
	var original slack.Message
	for _, v := range s.history[row.peer] {
		if v.TS == row.id {
			original = v
			break
		}
	}
	if original.TS == "" {
		return m.fail("消息已更新")
	}
	return m.action(func(ctx context.Context) (func(), error) {
		var result string
		var err error
		switch verb {
		case "link":
			result, err = c.Link(ctx, row.peer, row.id)
		case "react", "unreact":
			err = c.React(ctx, row.peer, row.id, strings.Trim(data, ":"), verb == "unreact")
		case "edit":
			err = c.UpdateText(ctx, row.peer, original, data)
		}
		if err != nil {
			return nil, err
		}
		page, e := c.Read(ctx, slack.Query{Kind: "history", Channel: row.peer, Limit: 50}, true)
		return func() {
			if e == nil {
				s.merge(row.peer, page.Messages)
				m.rebuild()
			}
			m.notice = "✓ " + verb
			if result != "" {
				m.show(result)
			}
		}, nil
	})
}
func (m *workChat) file(num string) tea.Cmd {
	row, ok := m.pick(num)
	if !ok || row.ws != 3 || m.book == nil || m.account == nil || m.demo || m.offline || wxStatus(m.account.store).State == "login" {
		return m.fail("在已连接的微信里使用 vim 消息编号")
	}
	v, ok := m.book.get(row.peer, row.id)
	if !ok || v.Deleted {
		return m.fail("文件消息不可用")
	}
	meta, ok := native.AttachmentFor(v)
	if !ok || meta.Kind != "file" {
		return m.fail("此消息没有可读文件")
	}
	name := safeAttachmentName(meta.Name)
	switch strings.ToLower(filepath.Ext(name)) {
	case ".md", ".markdown", ".txt", ".csv", ".doc", ".docx", ".json", ".html", ".xml", ".rtf", ".yml", ".yaml", ".tsv", ".htm", ".odt", ".ics", ".css", ".js", ".py":
	default:
		return m.fail("文件类型不支持 Vim 阅读")
	}
	self, e := os.Executable()
	if e != nil {
		return m.fail("找不到安装目录")
	}
	exe := filepath.Join(filepath.Dir(self), "x_notion.exe")
	if _, e = os.Stat(exe); e != nil {
		return m.fail("需要同目录的 x_notion")
	}
	svc := m.account.service
	ctx := m.ctx
	m.loading = true
	return tea.Exec(desk.External(func() error {
		c, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		result := svc.attachment(c, v)
		if result.Err != nil {
			return errors.New("微信附件下载失败")
		}
		cmd := exec.CommandContext(ctx, exe, "wechatfile", "import", result.Path, name)
		cmd.Stdin = os.Stdin
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		if cmd.Run() != nil {
			return errors.New("本地文件已下载 · 用 x_notion wf 查看同步状态")
		}
		return nil
	}), func(err error) tea.Msg { return workDone{func() { m.notice = "WeChatFile · 已阅读" }, err} })
}
