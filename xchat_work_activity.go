package main

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Bowen-Xue-ac2/x_work/desk"
	slack "github.com/kevmo314/wechat-cli/internal/xslack"
)

func (m *workChat) fromHome(n int, key string) bool {
	s := desk.ActivitySource{Slot: n}
	switch n {
	case 1, 2:
		if m.spaces[n] == nil {
			return false
		}
		s.Scope = m.spaces[n].localIndex
	case 3:
		if m.account == nil || m.book == nil {
			return false
		}
		s.Scope = m.account.owner + "\x00" + m.account.device
	case 4, 5:
		if m.mobile[n] == nil {
			return false
		}
		s.Scope = m.mobile[n].Self
	default:
		return false
	}
	a, ok := s.Resolve(key)
	if !ok {
		return false
	}
	return m.openActivity(a)
}
func (m *workChat) openActivity(a desk.Activity) bool {
	n := a.Slot
	if n < 1 || n > lastWorkspace || a.Source.Peer == "" || a.Source.Item == "" {
		return false
	}
	k := workKey{n, a.Source.Peer, a.Source.Item}
	thread := ""
	switch n {
	case 1, 2:
		s := m.spaces[n]
		if s == nil || s.Team != a.Source.Space || a.Source.App != "slack" {
			return false
		}
		if _, ok := s.channels[k.peer]; !ok {
			return false
		}
		prefix := "https://app.slack.com/client/" + s.Team + "/" + k.peer + "/thread/" + k.peer + "-"
		if root, found := strings.CutPrefix(a.Source.URL, prefix); found && root != k.id {
			thread = root
		}
	case 3:
		if m.book == nil || a.Source.Space != m.book.owner || a.Source.App != "wechat" {
			return false
		}
		if _, ok := m.book.get(k.peer, k.id); !ok {
			return false
		}
	default:
		s := m.mobile[n]
		if s == nil || a.Source.Space != s.Self || a.Source.App != strings.ToLower(deviceName(n)) || s.Rooms[k.peer].ID != k.peer {
			return false
		}
	}
	m.navigate(n, "ls", "")
	m.initial = m.openPeer(k, thread)
	return m.initial != nil || m.view == "topic" && m.peer == k.peer
}

func chatActivity(n int, cached bool) desk.ActivitySource {
	m := &workChat{}
	src := desk.ActivitySource{Slot: n, Name: m.space(n)}
	switch n {
	case 1, 2:
		ws, e := loadWorkSpaces()
		if e != nil || len(ws) < n {
			return src
		}
		s := makeSlack(ws[n-1], false, cached)
		m.spaces[n] = s
		src.Name = s.Alias
		if s.localIndex == "" {
			return src
		}
		src.Scope = s.localIndex
		src.Collect = func(ctx context.Context, since time.Time) desk.Feed { return m.slackFeed(ctx, n, since) }
	case 3:
		store, e := xDeviceStore(xFlags{})
		if e != nil {
			return src
		}
		a, e := xAccountFor(store, false)
		if e != nil {
			return src
		}
		src.Close = a.close
		src.Scope = a.owner + "\x00" + a.device
		src.Collect = func(ctx context.Context, since time.Time) desk.Feed {
			m.account = a
			m.book = xNewBook(a.owner, a.snapshot)
			if m.book.restore(a.store, false) != nil {
				return desk.Feed{State: desk.FeedMissing}
			}
			return m.wechatFeed(ctx, since)
		}
	case 4, 5:
		s := startMobile(n, false)
		if s.device == nil || s.Self == "" {
			return src
		}
		m.mobile[n] = s
		src.Scope = s.Self
		src.Collect = func(ctx context.Context, since time.Time) desk.Feed { return m.mobileFeed(ctx, n, since) }
	}
	return src
}
func (m *workChat) activity(row workRow, unread bool) desk.Activity {
	_, src, _ := m.rowOrigin(row)
	return desk.Activity{When: row.when, Slot: row.ws, Room: row.name, From: row.from, Body: row.body, Outgoing: row.outgoing, Unread: unread && !row.outgoing, Source: src}
}

func (m *workChat) wechatFeed(ctx context.Context, since time.Time) desk.Feed {
	f := desk.Feed{State: desk.FeedLocal}
	if a := m.account; a != nil && ctx.Err() == nil {
		_ = wxEnsure(a.store, false)
		h := wxStatus(a.store)
		f.Login = h.State == "login"
		if h.State == "online" {
			f.State = desk.FeedLive
		}
	}
	// Include archived subscriptions as well as joined groups and DMs.
	for peer, t := range m.book.threads {
		remaining := t.unread
		for i := len(t.list) - 1; i >= 0; i-- {
			v := t.list[i]
			unread := xInboxMessage(v) && remaining > 0
			if unread {
				remaining--
			}
			if int64(v.Timestamp) < since.Unix() || !visibleChatMessage(v) || v.ID == "" {
				continue
			}
			f.Items = append(f.Items, m.activity(m.wxRow(peer, v), unread))
		}
	}
	return f
}

type readSlackPage func(context.Context, slack.Query, bool) (slack.Page, error)

// The first history page also contains roots created before the window.
// Inspect latest_reply on those roots before stopping at the time boundary.
func slackWindow(ctx context.Context, read readSlackPage, id string, since int64) ([]slack.Message, bool, error) {
	var list []slack.Message
	complete := true
	roots := []string{}
	seen := map[string]bool{}
	walk := func(q slack.Query) error {
		cursors := map[string]bool{}
		for {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			page, e := read(ctx, q, true)
			if e != nil {
				return e
			}
			old := false
			for _, v := range page.Messages {
				if v.TS == "" {
					complete = false
					continue
				}
				recent := workUnix(v.TS) >= since
				if recent && !seen[v.TS] {
					seen[v.TS] = true
					list = append(list, v)
				}
				if q.Kind == "history" {
					if !recent {
						old = true
					}
					if v.Replies > 0 && (workUnix(v.LatestReply) >= since || v.LatestReply == "" && recent) {
						roots = append(roots, v.TS)
					}
				}
			}
			if page.Next == "" {
				if page.More {
					complete = false
				}
				return nil
			}
			if old {
				// conversations.history cannot filter by last reply. More older
				// roots could contain newer replies outside this history page.
				complete = false
				return nil
			}
			if cursors[page.Next] {
				complete = false
				return nil
			}
			cursors[page.Next] = true
			q.Cursor = page.Next
		}
	}
	if e := walk(slack.Query{Kind: "history", Channel: id, Limit: 200}); e != nil {
		return list, false, e
	}
	for _, ts := range roots {
		if e := walk(slack.Query{Kind: "thread", Channel: id, TS: ts, Limit: 200}); e != nil {
			return list, false, e
		}
	}
	return list, complete, nil
}
func (m *workChat) slackFeed(ctx context.Context, n int, since time.Time) desk.Feed {
	f := desk.Feed{State: desk.FeedMissing}
	s := m.spaces[n]
	c := s.poll
	if c == nil {
		return f
	}
	scopes, e := c.Permissions(ctx)
	if e != nil || s.self != "" && c.Self() != s.self {
		return f
	}
	rooms, e := c.Joined(ctx)
	if e != nil {
		return f
	}
	people, _ := c.People(ctx, false)
	s.receive(slackUpdate{channels: rooms, people: people, self: c.Self()})
	f.State = desk.FeedLive
	// Lack of a scope limits coverage even when every allowed API call succeeds.
	if len(scopes) > 0 {
		for _, v := range []string{"channels:history", "im:history", "mpim:history", "groups:history", "channels:read", "im:read", "mpim:read", "groups:read"} {
			if !slices.Contains(scopes, v) {
				f.State = desk.FeedPartial
			}
		}
	}
	slices.SortStableFunc(rooms, func(a, b slack.Channel) int {
		if a.Updated > b.Updated {
			return -1
		}
		if a.Updated < b.Updated {
			return 1
		}
		return 0
	})
	for _, ch := range rooms {
		if ctx.Err() != nil {
			f.State = desk.FeedPartial
			break
		}
		items, full, e := slackWindow(ctx, c.Read, ch.ID, since.Unix())
		if e != nil || !full {
			f.State = desk.FeedPartial
		}
		s.merge(ch.ID, items)
		if e != nil && strings.Contains(e.Error(), "rate limited") {
			break
		}
	}
	for _, ch := range rooms {
		cutoff := max(ch.LastRead, s.seen[ch.ID])
		for _, v := range s.history[ch.ID] {
			if workUnix(v.TS) < since.Unix() {
				continue
			}
			f.Items = append(f.Items, m.activity(m.slackRow(n, ch.ID, v), cutoff != "" && v.TS > cutoff))
		}
	}
	if ctx.Err() == nil {
		_ = s.saveIndex()
	}
	return f
}

func telegramRecent(ctx context.Context, d *deviceRunner, since int64, accept func(mobileContact)) ([]mobileMessage, bool) {
	found := map[string]bool{}
	var result []mobileMessage
	full := true
	for _, archived := range []bool{false, true} {
		var rooms []mobileContact
		for limit := 100; ; limit *= 2 {
			args := []string{"chats", "list", "--limit", fmt.Sprint(limit)}
			if archived {
				args = append(args, "--archived")
			}
			raw, e := d.run(ctx, args...)
			if e != nil {
				full = false
				break
			}
			page, e := parseChats(4, raw)
			if e != nil {
				full = false
				break
			}
			rooms = page
			if len(rooms) < limit || rooms[len(rooms)-1].Last < since {
				break
			}
			if limit >= 6400 {
				full = false
				break
			}
		}
		for _, room := range rooms {
			if ctx.Err() != nil {
				return result, false
			}
			accept(room)
			if room.Last < since || found[room.ID] {
				continue
			}
			found[room.ID] = true
			var batch []mobileMessage
			for limit := 100; ; limit *= 2 {
				messages, _, e := d.history(ctx, room.ID, "", limit, 0)
				if e != nil {
					full = false
					break
				}
				batch = messages
				if len(messages) < limit || slices.ContainsFunc(messages, func(v mobileMessage) bool { return v.Stamp < since }) {
					break
				}
				if limit >= 12800 {
					full = false
					break
				}
			}
			result = append(result, batch...)
		}
	}
	return result, full
}

func whatsappRecent(ctx context.Context, d *deviceRunner, since int64) ([]mobileMessage, bool) {
	var result []mobileMessage
	seen := map[string]bool{}
	for cursor := ""; ; {
		if ctx.Err() != nil {
			return result, false
		}
		msgs, next, e := d.history(ctx, "", cursor, 500, since)
		if e != nil {
			return result, false
		}
		result = append(result, msgs...)
		if next == "" {
			return result, true
		}
		if seen[next] {
			return result, false
		}
		seen[next] = true
		cursor = next
	}
}
func (m *workChat) mobileFeed(ctx context.Context, n int, since time.Time) desk.Feed {
	f := desk.Feed{State: desk.FeedMissing}
	s := m.mobile[n]
	d := s.device
	if _, e := d.verify(ctx); e != nil {
		return f
	}
	f.State = desk.FeedLive
	var list []mobileMessage
	var all bool
	if n == 5 {
		syncCtx, cancel := context.WithTimeout(ctx, 18*time.Second)
		cmd := d.command(syncCtx, "sync", "--once", "--idle-exit", "3s", "--presence-mode", "quiet")
		if cmd.Run() != nil {
			f.State = desk.FeedLocal
		}
		cancel()
		rooms, e := d.directory(ctx, false)
		if e != nil || len(rooms) >= 5000 {
			f.State = desk.FeedPartial
		}
		for _, v := range rooms {
			s.Rooms[v.ID] = v
		}
		list, all = whatsappRecent(ctx, d, since.Unix())
	} else {
		list, all = telegramRecent(ctx, d, since.Unix(), func(room mobileContact) { s.Rooms[room.ID] = room })
	}
	if !all {
		f.State = desk.FeedPartial
	}
	s.merge(list)
	// The live device may have a different view if another x_chat is open.
	// This process never advances Seen or marks conversations as read.
	for peer := range s.Messages {
		room, items := s.visibleRoom(n, peer)
		left := room.Unread
		for i := len(items) - 1; i >= 0; i-- {
			v := items[i]
			if v.Stamp < since.Unix() {
				continue
			}
			unread := !v.Mine && left > 0 && v.Stamp > s.Seen[peer]
			if unread {
				left--
			}
			f.Items = append(f.Items, m.activity(s.row(n, v), unread))
		}
	}
	if ctx.Err() == nil {
		_ = s.save()
	}
	return f
}
