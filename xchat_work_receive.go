package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
)

var mobileTones = []string{"", "141", "81", "79", "75", "114"}

type mobileStopped struct{ err error }
type mobileUpdate struct {
	rooms        []mobileContact
	messages     []mobileMessage
	cursor, peer string
	partial      bool
	err          error
}

func (m *workChat) startReceiver() tea.Cmd {
	if m.demo || m.offline {
		return nil
	}
	s := m.mobile[5]
	if s == nil || s.device == nil || s.stopping != nil {
		return nil
	}
	d := s.device
	ctx, cancel := context.WithCancel(m.ctx)
	s.stopping = cancel
	return func() tea.Msg {
		if _, e := d.verify(ctx); e != nil {
			return mobileStopped{e}
		}
		c := d.command(ctx, "sync", "--follow", "--presence-mode", "quiet")
		return mobileStopped{c.Run()}
	}
}
func mobileInbox(ctx context.Context, d *deviceRunner, peer string, archive bool, last map[string]int64) mobileUpdate {
	var p mobileUpdate
	if _, e := d.verify(ctx); e != nil {
		p.err = e
		return p
	}
	rooms, e := d.directory(ctx, archive)
	if e != nil {
		p.err = e
		return p
	}
	p.rooms = rooms
	p.peer = peer
	if d.n == 5 {
		p.messages, p.cursor, p.err = d.history(ctx, peer, "", 500, 0)
		if p.cursor != "" && peer == "" {
			p.partial = true
		}
		return p
	}
	p.partial = len(rooms) >= 100
	ids := []string{}
	if peer != "" {
		ids = append(ids, peer)
	}
	for _, r := range rooms {
		if r.ID != peer && r.Last > last[r.ID] && r.Last >= time.Now().Add(-24*time.Hour).Unix() {
			if len(ids) < 4 {
				ids = append(ids, r.ID)
			} else {
				p.partial = true
			}
		}
	}
	for _, id := range ids {
		messages, _, e := d.history(ctx, id, "", 100, 0)
		if e != nil {
			p.partial = true
			continue
		}
		p.messages = append(p.messages, messages...)
	}
	return p
}
func (m *workChat) refreshMobile(n int, force bool) tea.Cmd {
	s := m.mobile[n]
	if s == nil || s.device == nil {
		return nil
	}
	active, arch := "", false
	if m.ws == n {
		active = m.peer
		arch = m.view == "archive"
	}
	last := map[string]int64{}
	for id, items := range s.Messages {
		if len(items) > 0 {
			last[id] = items[len(items)-1].Stamp
		}
	}
	d, parent := s.device, m.ctx
	m.polling[n] = true
	job := func() tea.Msg {
		ctx, stop := context.WithTimeout(parent, 50*time.Second)
		defer stop()
		return chatSync{n: n, mobile: mobileInbox(ctx, d, active, arch, last)}
	}
	if force && n == 5 && s.stopping == nil {
		return tea.Batch(job, m.startReceiver())
	}
	return job
}
func (m *workChat) receiveMobile(n int, p mobileUpdate) {
	s := m.mobile[n]
	wait := 24 * time.Second
	if n == 5 {
		wait = 9 * time.Second
	}
	if p.err != nil {
		m.status[n] = p.err.Error()
		wait = 75 * time.Second
	}
	if p.partial {
		m.status[n] = "部分历史 · open N 阅读"
	}
	for _, r := range p.rooms {
		s.Rooms[r.ID] = r
	}
	if p.peer != "" && s.nextPage[p.peer] == "" {
		s.nextPage[p.peer] = p.cursor
	}
	if p.err == nil {
		s.merge(p.messages)
	}
	if n == 5 && s.stopping == nil && !m.demo && !m.offline {
		m.status[n] = "本机快照 · sync 重连"
	}
	m.next[n] = time.Now().Add(wait)
}
func (m *workChat) openMobile(k workKey, thread string, apply func()) tea.Cmd {
	s := m.mobile[k.ws]
	if s == nil || s.Self == "" {
		return m.fail("请先使用 x_chat pair")
	}
	_, known := s.Rooms[k.peer]
	contact, selected := s.contacts[k.peer]
	if !known && (!selected || m.view != "contacts" || m.ws != k.ws || m.offline || m.demo) {
		return m.fail("当前账号找不到该会话")
	}
	if m.demo || m.offline {
		apply()
		return nil
	}
	d := s.device
	if d == nil {
		return m.fail("设备未连接")
	}
	if known && len(s.Messages[k.peer]) > 0 {
		apply()
		return m.refresh(k.ws, true)
	}
	return m.action(func(ctx context.Context) (func(), error) {
		if _, e := d.verify(ctx); e != nil {
			return nil, e
		}
		messages, cursor, e := d.history(ctx, k.peer, "", 100, 0)
		if e != nil {
			return nil, e
		}
		return func() {
			if _, ok := s.Rooms[k.peer]; !ok && selected {
				s.Rooms[k.peer] = contact
			}
			s.merge(messages)
			s.nextPage[k.peer] = cursor
			apply()
		}, nil
	})
}
func (m *workChat) resolveMobile(arg string) tea.Cmd {
	s := m.mobile[m.ws]
	if s == nil || s.Self == "" {
		return m.fail("请先使用 x_chat pair")
	}
	var ids []string
	ref := strings.TrimPrefix(arg, "id:")
	for id, c := range s.Rooms {
		if ref == id || strings.EqualFold(arg, c.Name) || c.Handle != "" && strings.EqualFold(arg, c.Handle) {
			ids = append(ids, id)
		}
	}
	if len(ids) == 1 {
		return m.openPeer(workKey{m.ws, ids[0], ""}, "")
	}
	if len(ids) > 1 {
		return m.fail("名称不唯一 · 用 ls 筛选后选编号")
	}
	if m.offline || m.demo || s.device == nil {
		return m.fail("未找到此会话")
	}
	if m.ws == 4 && strings.HasPrefix(arg, "@") && len(arg) >= 3 && !strings.ContainsAny(arg, " \t/") {
		n, d := m.ws, s.device
		return m.action(func(ctx context.Context) (func(), error) {
			if _, e := d.verify(ctx); e != nil {
				return nil, e
			}
			raw, e := d.run(ctx, "chat", "get", "--", arg)
			if e != nil {
				return nil, e
			}
			room, e := mobilePeer(raw)
			if e != nil {
				return nil, e
			}
			items, _, e := d.history(ctx, room.ID, "", 75, 0)
			if e != nil {
				return nil, e
			}
			return func() {
				s.Rooms[room.ID] = room
				s.merge(items)
				m.navigate(n, "topic", "")
				m.peer = room.ID
				m.rebuild()
				m.mark()
			}, nil
		})
	}
	return m.fail("未找到此会话 · 搜索姓名或打开已同步的联系人")
}
func (m *workChat) moreMobile() tea.Cmd {
	s, n, peer := m.mobile[m.ws], m.ws, m.peer
	if m.demo || m.offline || s.device == nil {
		return m.fail("当前仅显示本机历史")
	}
	cur, d, previous := s.nextPage[peer], s.device, len(s.Messages[peer])
	if n == 5 && cur == "" {
		return m.fail("没有更早的消息")
	}
	limit := 100
	if n == 4 {
		limit += previous
	}
	return m.action(func(ctx context.Context) (func(), error) {
		messages, cursor, e := d.history(ctx, peer, cur, limit, 0)
		if e != nil {
			return nil, e
		}
		return func() {
			s.merge(messages)
			s.nextPage[peer] = cursor
			m.rebuild()
			if len(s.Messages[peer]) == previous {
				m.notice = "没有更早的消息"
			} else {
				m.scroll += max(1, m.height-8)
			}
		}, nil
	})
}
func (m *workChat) mobileTools(verb, tail string) tea.Cmd {
	if verb == "people" || verb == "who" {
		return m.browseMobileContacts(tail)
	}
	if verb == "emoji" {
		m.show("👍   👀   ❤️   🎉   ✅   👏   👋")
		return nil
	}
	if verb == "permissions" {
		m.show(deviceName(m.ws) + " · 本人会话 · ls · dm · reply · react · todo")
		return nil
	}
	ref, body := xWords(tail)
	row, ok := m.pick(ref)
	if !ok || m.view != "topic" || row.ws != m.ws || row.peer != m.peer || row.id == "" {
		return m.fail("先在会话里选择消息编号")
	}
	s, n, id := m.mobile[m.ws], m.ws, row.id
	if verb == "link" {
		return m.fail(deviceName(n) + " / " + row.peer + " / " + id)
	}
	if m.offline {
		return m.fail("离线")
	}
	if verb == "edit" && (!row.outgoing || !xValidText(body) || n != 4) {
		return m.fail("仅 Telegram 本人消息可编辑")
	}
	if verb != "edit" && verb != "react" && verb != "unreact" {
		return m.fail("help")
	}
	if verb == "react" && body == "" {
		body = "👍"
	}
	if verb == "unreact" {
		body = ""
	}
	if emoji, ok := map[string]string{":+1:": "👍", ":eyes:": "👀", ":heart:": "❤️", ":tada:": "🎉", ":white_check_mark:": "✅"}[body]; ok {
		body = emoji
	}
	i := slices.IndexFunc(s.Messages[m.peer], func(v mobileMessage) bool { return v.ID == id })
	if i < 0 {
		return m.fail("消息已更新")
	}
	target := s.Messages[m.peer][i]
	args := []string{verb, "--", "id:" + row.peer, id}
	if verb != "unreact" {
		args = append(args, body)
	}
	if n == 5 {
		args = []string{"send", "react", "--to", row.peer, "--id", id, "--reaction=" + body}
		if target.Sender != "" {
			args = append(args, "--sender", target.Sender)
		}
	}
	demo, d := m.demo, s.device
	return m.action(func(ctx context.Context) (func(), error) {
		if !demo {
			if d == nil {
				return nil, errors.New("未登录")
			}
			if _, e := d.verify(ctx); e != nil {
				return nil, e
			}
			if _, e := d.run(ctx, args...); e != nil {
				return nil, e
			}
		}
		return func() {
			if verb == "edit" {
				target.Text = body
				s.merge([]mobileMessage{target})
				m.rebuild()
			}
			m.notice = fmt.Sprint("✓ ", deviceName(n), " · ", verb)
		}, nil
	})
}
