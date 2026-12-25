package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/Bowen-Xue-ac2/x_work/desk"
)

type mobileContact struct {
	ID, Name, Kind, Handle, Preview string
	Last                            int64
	Unread                          int
	Archived                        bool
}
type mobileMessage struct {
	ID, Peer, From, Sender, Text, Reply string
	Stamp                               int64
	Mine                                bool
}
type mobileData struct {
	Self     string
	Rooms    map[string]mobileContact
	Messages map[string][]mobileMessage
	Seen     map[string]int64
}
type mobileState struct {
	mobileData
	device      *deviceRunner
	demo, dirty bool
	demoSeq     uint64
	stopping    context.CancelFunc
	nextPage    map[string]string
	contacts    map[string]mobileContact // Live directory. Only opened chats enter mobileData.
}

func startMobile(n int, demo bool) *mobileState {
	s := &mobileState{mobileData: mobileData{Rooms: map[string]mobileContact{}, Messages: map[string][]mobileMessage{}, Seen: map[string]int64{}}, demo: demo, nextPage: map[string]string{}}
	if demo {
		s.Self = "sandbox"
		name := "Ari"
		if n == 5 {
			name = "Fran"
		}
		peer := strings.ToLower(name)
		s.Rooms[peer] = mobileContact{ID: peer, Name: name, Handle: "@" + peer, Kind: "user", Last: 1750000022, Unread: 1}
		s.Messages[peer] = []mobileMessage{{Peer: peer, ID: "49", Text: "Welcome · " + deviceName(n), Stamp: 1750000022, From: name}}
		return s
	}
	d, e := newDeviceRunner(n)
	if e != nil || d.binding.Self == "" {
		return s
	}
	s.device = d
	s.Self = d.binding.Self
	path := filepath.Join(d.dir, "recent.bin")
	info, e := os.Lstat(path)
	if e != nil || !info.Mode().IsRegular() || info.Size() > 32<<20 {
		return s
	}
	raw, e := readProtectedRecord(path)
	if e != nil {
		return s
	}
	defer clear(raw)
	var v mobileData
	if json.Unmarshal(raw, &v) == nil && v.Self == s.Self && v.Rooms != nil && v.Messages != nil && v.Seen != nil {
		s.mobileData = v
	}
	return s
}
func (s *mobileState) save() error {
	if s == nil || s.device == nil || !s.dirty || s.demo {
		return nil
	}
	v := s.mobileData
	v.Messages = map[string][]mobileMessage{}
	since := time.Now().Add(-48 * time.Hour).Unix()
	for peer, list := range s.Messages {
		if _, ok := v.Rooms[peer]; !ok {
			continue
		}
		start := max(0, len(list)-100)
		for start > 0 && list[start-1].Stamp >= since {
			start--
		}
		v.Messages[peer] = list[start:]
	}
	raw, e := protectedRecord(v)
	if e != nil {
		return e
	}
	if len(raw) > 32<<20 {
		return os.ErrInvalid
	}
	tmp, e := os.CreateTemp(s.device.dir, ".recent-")
	if e != nil {
		return e
	}
	defer os.Remove(tmp.Name())
	_, e = tmp.Write(raw)
	closed := tmp.Close()
	if e != nil {
		return e
	}
	if closed != nil {
		return closed
	}
	if e = os.Rename(tmp.Name(), filepath.Join(s.device.dir, "recent.bin")); e == nil {
		s.dirty = false
	}
	return e
}
func (s *mobileState) label(id string) string {
	if c := s.Rooms[id]; c.Name != "" {
		return c.Name
	}
	return id
}
func (s *mobileState) merge(list []mobileMessage) {
	groups := map[string]map[string]mobileMessage{}
	for _, v := range list {
		if v.ID == "" || v.Peer == "" {
			continue
		}
		// Some history pages omit the chat name. Use the verified directory
		// as a second check before merging new inbound messages.
		if !v.Mine && desk.IsWhatsAppMetaAI(v.Peer, s.Rooms[v.Peer].Name) {
			continue
		}
		byID, ok := groups[v.Peer]
		if !ok {
			byID = map[string]mobileMessage{}
			groups[v.Peer] = byID
			for _, m := range s.Messages[v.Peer] {
				byID[m.ID] = m
			}
		}
		byID[v.ID] = v
	}
	for peer, byID := range groups {
		result := make([]mobileMessage, 0, len(byID))
		for _, m := range byID {
			result = append(result, m)
		}
		slices.SortFunc(result, func(a, b mobileMessage) int {
			if a.Stamp < b.Stamp {
				return -1
			}
			if a.Stamp > b.Stamp {
				return 1
			}
			i, x := strconv.ParseInt(a.ID, 10, 64)
			j, y := strconv.ParseInt(b.ID, 10, 64)
			if x == nil && y == nil {
				if i < j {
					return -1
				}
				if i > j {
					return 1
				}
			}
			return strings.Compare(a.ID, b.ID)
		})
		s.Messages[peer] = result
		last := result[len(result)-1]
		c := s.Rooms[peer]
		c.ID = peer
		if c.Name == "" {
			c.Name = peer
		}
		if last.Stamp >= c.Last {
			c.Last = last.Stamp
			c.Preview = last.Text
		}
		s.Rooms[peer] = c
	}
	s.dirty = true
}
func (s *mobileState) row(n int, m mobileMessage) workRow {
	from := m.From
	if m.Mine {
		from = "我"
	}
	if from == "" {
		from = s.label(m.Peer)
	}
	return workRow{workKey: workKey{n, m.Peer, m.ID}, root: m.Reply, name: s.label(m.Peer), from: from, body: m.Text, when: m.Stamp, outgoing: m.Mine}
}

// Keep pre-existing history intact. Derive the preview, sort time and
// unread indicator from visible messages, even for a cached conversation.
func (s *mobileState) visibleRoom(n int, peer string) (mobileContact, []mobileMessage) {
	c, list := s.Rooms[peer], s.Messages[peer]
	if n != whatsappSlot || !desk.IsWhatsAppMetaAI(peer, c.Name) {
		return c, list
	}
	c.Last, c.Preview, c.Unread = 0, "", 0
	var own []mobileMessage
	for _, msg := range list {
		if msg.Mine {
			own = append(own, msg)
			c.Last, c.Preview = msg.Stamp, msg.Text
		}
	}
	return c, own
}
func (s *mobileState) listing(n int, mode, q string) []workRow {
	if s == nil {
		return nil
	}
	words := xTokens(q)
	var rows []workRow
	for id := range s.Rooms {
		c, messages := s.visibleRoom(n, id)
		personal := c.Kind == "user" || c.Kind == "dm" || c.Kind == "direct" || strings.HasSuffix(id, "@s.whatsapp.net") || strings.HasSuffix(id, "@lid")
		if (mode == "dm" || mode == "contacts") && !personal || mode == "channels" && personal || mode == "archive" && !c.Archived || c.Archived && mode != "archive" && mode != "all" && mode != "home" {
			continue
		}
		if mode == "all" {
			for _, v := range messages {
				if xContains(v.Text+" "+v.From, words) {
					rows = append(rows, s.row(n, v))
				}
			}
		}
		if q != "" && !xContains(c.Name+" "+c.Handle+" "+id, words) {
			continue
		}
		row := workRow{workKey: workKey{n, id, ""}, name: s.label(id), body: c.Preview, when: c.Last}
		if mode == "all" || mode == "contacts" {
			row.body = c.Handle
		} else if len(messages) > 0 && messages[len(messages)-1].Stamp >= c.Last {
			row = s.row(n, messages[len(messages)-1])
		}
		if c.Last > s.Seen[id] {
			row.unread = c.Unread
		}
		if mode == "unread" && row.unread == 0 {
			continue
		}
		rows = append(rows, row)
	}
	if mode == "contacts" && len(s.contacts) != 0 {
		shown := make(map[string]bool, len(rows))
		for _, row := range rows {
			shown[row.peer] = true
		}
		for id, c := range s.contacts {
			if shown[id] {
				continue
			}
			rows = append(rows, workRow{workKey: workKey{n, id, ""}, name: c.Name, body: c.Handle})
		}
	}
	sort.Slice(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		if a.when == b.when {
			if mode == "contacts" && a.name != b.name {
				return a.name < b.name
			}
			return a.peer < b.peer
		}
		return a.when > b.when
	})
	return rows
}

type tgPeer struct {
	ID                   int64
	Type, Name, Username string
}

func mobilePeer(raw []byte) (mobileContact, error) {
	var v struct{ Peer tgPeer }
	if json.Unmarshal(raw, &v) != nil || v.Peer.ID <= 0 {
		return mobileContact{}, errors.New("未能核实目标用户")
	}
	return mobileContact{ID: fmt.Sprint(v.Peer.ID), Kind: v.Peer.Type, Name: v.Peer.label(), Handle: v.Peer.label()}, nil
}
func (p tgPeer) label() string {
	if p.Username != "" {
		return "@" + xClean(p.Username)
	}
	if p.Name != "" {
		return xClean(p.Name)
	}
	if p.ID > 0 {
		return fmt.Sprint(p.ID)
	}
	return ""
}
func parseChats(n int, raw []byte) ([]mobileContact, error) {
	var list []mobileContact
	if n == telegramSlot {
		var data struct {
			Chats []struct {
				Peer     tgPeer
				Unread   int
				Archived bool
				Last     string `json:"last_message"`
				Stamp    int64  `json:"last_date"`
			}
		}
		if json.Unmarshal(raw, &data) != nil {
			return nil, errors.New("Telegram 会话格式不符")
		}
		for _, v := range data.Chats {
			if v.Peer.ID <= 0 {
				continue
			}
			c := mobileContact{ID: fmt.Sprint(v.Peer.ID), Name: v.Peer.label(), Kind: v.Peer.Type, Preview: xClean(v.Last), Last: v.Stamp, Archived: v.Archived, Unread: v.Unread}
			if v.Peer.Username != "" {
				c.Handle = "@" + xClean(v.Peer.Username)
			}
			if v.Peer.Name != "" {
				c.Name = xClean(v.Peer.Name)
			}
			list = append(list, c)
		}
	} else {
		var data []struct {
			JID, Kind, Name  string
			Last             time.Time `json:"last_message_ts"`
			Archived, Unread bool
			Count            int `json:"unread_count"`
		}
		if json.Unmarshal(raw, &data) != nil {
			return nil, errors.New("WhatsApp 会话格式不符")
		}
		for _, v := range data {
			if v.JID == "" || !strings.Contains(v.JID, "@") {
				continue
			}
			if v.Count == 0 && v.Unread {
				v.Count = 1
			}
			if v.Name == "" {
				v.Name = v.JID
			}
			list = append(list, mobileContact{ID: v.JID, Kind: v.Kind, Name: xClean(v.Name), Last: v.Last.Unix(), Archived: v.Archived, Unread: v.Count})
		}
	}
	return list, nil
}
func parseMobileHistory(n int, peer string, raw []byte) ([]mobileMessage, string, error) {
	var list []mobileMessage
	if n == telegramSlot {
		var data struct {
			Peer     tgPeer
			Messages []struct {
				ID          int64
				Date        int64
				Out         bool
				From        tgPeer
				Text, Media string
				Reply       int64 `json:"reply_to"`
			}
		}
		if json.Unmarshal(raw, &data) != nil || len(data.Messages) > 0 && fmt.Sprint(data.Peer.ID) != peer {
			return nil, "", errors.New("Telegram 会话标识不匹配")
		}
		for _, v := range data.Messages {
			if v.ID <= 0 {
				continue
			}
			body := v.Text
			if body == "" && v.Media != "" {
				body = "[" + v.Media + "]"
			}
			item := mobileMessage{ID: fmt.Sprint(v.ID), Peer: peer, From: v.From.label(), Sender: fmt.Sprint(v.From.ID), Text: xClean(body), Stamp: v.Date, Mine: v.Out}
			if v.Reply != 0 {
				item.Reply = fmt.Sprint(v.Reply)
			}
			list = append(list, item)
		}
		return list, "", nil
	}
	var data struct {
		Messages []struct {
			ChatJID, ChatName, MsgID, SenderJID, SenderName, Text, DisplayText, MediaType, Filename, MediaCaption string
			Timestamp                                                                                             time.Time
			FromMe, Revoked, DeletedForMe                                                                         bool
			Quoted                                                                                                string `json:"quoted_msg_id"`
		}
		Page struct {
			Cursor string `json:"next_cursor"`
		}
	}
	if json.Unmarshal(raw, &data) != nil {
		return nil, "", errors.New("WhatsApp 消息格式不符")
	}
	for _, v := range data.Messages {
		if peer != "" && v.ChatJID != peer {
			return nil, "", errors.New("WhatsApp 会话标识不匹配")
		}
		if v.ChatJID == "" || v.MsgID == "" {
			continue
		}
		if !v.FromMe && desk.IsWhatsAppMetaAI(v.ChatJID, v.ChatName) {
			continue
		}
		body := v.Text
		if body == "" {
			body = v.DisplayText
		}
		if body == "" && v.MediaType != "" {
			body = strings.TrimSpace("[" + v.MediaType + "] " + v.Filename + " " + v.MediaCaption)
		}
		if v.Revoked || v.DeletedForMe {
			body = "[消息已撤回]"
		}
		from := v.SenderName
		if from == "" {
			from = strings.Split(v.SenderJID, "@")[0]
		}
		list = append(list, mobileMessage{ID: v.MsgID, Peer: v.ChatJID, From: xClean(from), Sender: v.SenderJID, Text: xClean(body), Stamp: v.Timestamp.Unix(), Reply: v.Quoted, Mine: v.FromMe})
	}
	return list, data.Page.Cursor, nil
}
func (d *deviceRunner) directory(ctx context.Context, archive bool) ([]mobileContact, error) {
	args := []string{"--read-only", "chats", "list", "--limit", "5000"}
	if d.n == 4 {
		args = []string{"chats", "list", "--limit", "100"}
		if archive {
			args = append(args, "--archived")
		}
	}
	raw, e := d.run(ctx, args...)
	if e != nil {
		return nil, e
	}
	return parseChats(d.n, raw)
}
func (d *deviceRunner) history(ctx context.Context, peer, cursor string, limit int, since int64) ([]mobileMessage, string, error) {
	args := []string{"--read-only", "messages", "list", "--limit", fmt.Sprint(limit)}
	if d.n == 4 {
		if peer == "" {
			return nil, "", errors.New("请选择 Telegram 会话")
		}
		args = []string{"history", "id:" + peer, "--limit", fmt.Sprint(limit)}
	} else {
		if peer != "" {
			args = append(args, "--chat", peer)
		}
		if cursor != "" {
			args = append(args, "--cursor", cursor)
		}
		if since > 0 {
			args = append(args, "--after", time.Unix(since-1, 0).UTC().Format(time.RFC3339))
		}
	}
	raw, e := d.run(ctx, args...)
	if e != nil {
		return nil, "", e
	}
	return parseMobileHistory(d.n, peer, raw)
}
func (d *deviceRunner) post(ctx context.Context, peer, reply, text string) (mobileMessage, error) {
	if peer == "" || !xValidText(text) {
		return mobileMessage{}, errors.New("请选择会话并填写正文")
	}
	if _, err := d.verify(ctx); err != nil {
		return mobileMessage{}, err
	}
	args := []string{"send", "text", "--to", peer, "--no-preview", "--message=" + text}
	if reply != "" {
		args = append(args, "--reply-to", reply)
	}
	if d.n == 4 {
		args = []string{"send", "--peer", "id:" + peer, "--", text}
		if reply != "" {
			args = []string{"reply", "--", "id:" + peer, reply, text}
		}
	}
	raw, err := d.run(ctx, args...)
	if err != nil {
		return mobileMessage{}, errors.New("发送未确认，请先检查回显，未重新提交")
	}
	var v struct {
		MessageID int64 `json:"message_id"`
		ID, To    string
		Sent      bool
	}
	if json.Unmarshal(raw, &v) != nil || d.n == 4 && v.MessageID <= 0 || d.n == 5 && (!v.Sent || v.ID == "" || v.To != "" && v.To != peer) {
		return mobileMessage{}, errors.New("未确认回执，请先核对原会话")
	}
	if d.n == 4 {
		v.ID = fmt.Sprint(v.MessageID)
	}
	return mobileMessage{ID: v.ID, Peer: peer, Reply: reply, Text: text, Mine: true, Stamp: time.Now().Unix()}, nil
}
func (m *workChat) mobilePost(text string, reply workKey) tea.Cmd {
	n, peer := m.ws, m.peer
	s := m.mobile[n]
	if s == nil || s.Self == "" || s.Rooms[peer].ID == "" {
		return m.fail("请先登录并打开会话")
	}
	if reply.id != "" && !slices.ContainsFunc(s.Messages[peer], func(v mobileMessage) bool { return v.ID == reply.id && v.Peer == peer }) {
		return m.fail("引用目标失效")
	}
	d, demo := s.device, m.demo
	if d == nil && !demo {
		return m.fail("账号未连接")
	}
	m.reply = workKey{}
	var demoID string
	if demo {
		s.demoSeq++
		demoID = strconv.FormatUint(1000+s.demoSeq, 10)
	}
	return m.action(func(ctx context.Context) (func(), error) {
		msg := mobileMessage{ID: demoID, Peer: peer, Text: text, Mine: true, Stamp: time.Now().Unix(), Reply: reply.id}
		if !demo {
			var e error
			msg, e = d.post(ctx, peer, reply.id, text)
			if e != nil {
				return nil, e
			}
		}
		return func() {
			s.merge([]mobileMessage{msg})
			m.scroll = 0
			m.focus = ""
			m.thread = ""
			m.rebuild()
			m.mark()
			m.notice = "✓ " + deviceName(n) + " · " + msg.ID
			if demo {
				m.notice = "DEMO · 仅本机"
			}
		}, nil
	})
}
