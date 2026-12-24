package main

import (
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/charmbracelet/x/ansi"
	"github.com/kevmo314/wechat-cli/internal/native"
)

// A view is scoped to one signed-in account. Keep message IDs and recall
// projection per conversation, including when batches overlap on reconnect.
type xThread struct {
	list            []native.Message
	index           map[string]int
	last            native.Message
	visible, unread int
}
type xBook struct {
	owner      string
	people     map[string]native.Contact
	threads    map[string]*xThread
	inbox      xInbox
	writeInbox func(xInbox) error
	dirty      bool
}

func xNewBook(owner string, s chatSnapshot) *xBook {
	b := &xBook{owner: owner, people: make(map[string]native.Contact), threads: make(map[string]*xThread)}
	for id, c := range s.Contacts {
		b.people[id] = c
	}
	b.ingest(chatSyncResult{Messages: s.Messages}, false, "")
	b.seed(nil)
	return b
}

func (b *xBook) ingest(batch chatSyncResult, notify bool, active string) []native.Message {
	for id, c := range batch.Contacts {
		previous := b.people[id]
		if len(c.Members) == 0 {
			c.Members = previous.Members
		}
		c.Flags = previous.Flags&^c.FlagMask | c.Flags&c.FlagMask
		b.people[id] = c
	}
	touched := map[string]bool{}
	fresh := map[[2]string]bool{}
	for _, msg := range batch.Messages {
		native.NormalizeMessage(&msg)
		if msg.ID == "" || msg.Peer == "" {
			continue
		}
		t := b.threads[msg.Peer]
		if t == nil {
			t = &xThread{index: map[string]int{}}
			b.threads[msg.Peer] = t
		}
		touched[msg.Peer] = true
		if i, ok := t.index[msg.ID]; ok {
			native.MergeMessageOrder(&t.list[i], msg)
			continue
		}
		t.index[msg.ID] = len(t.list)
		t.list = append(t.list, msg)
		if notify {
			fresh[[2]string{msg.Peer, msg.ID}] = true
		}
	}
	var updates []native.Message
	for peer := range touched {
		t := b.threads[peer]
		native.ProjectMessages(t.list)
		native.SortMessages(t.list)
		t.visible = 0
		t.last = native.Message{}
		for i, v := range t.list {
			t.index[v.ID] = i
			if !visibleChatMessage(v) {
				continue
			}
			t.visible++
			t.last = v
			if fresh[[2]string{peer, v.ID}] && !v.Deleted {
				updates = append(updates, v)
			}
		}
		if notify {
			if active == peer {
				b.markSeen(peer)
			} else {
				b.recount(peer)
			}
		}
	}
	native.SortMessages(updates)
	return updates
}
func xClean(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.In(r, unicode.Bidi_Control) || r == '\u200b' || r == '\ufeff' {
			return -1
		}
		return r
	}, oneLine(s))
}
func xShort(s string, n int) string { return ansi.Truncate(xClean(s), max(2, n), "…") }
func (b *xBook) name(id string) string {
	switch id {
	case xFilePeer:
		return "文件传输助手"
	case b.owner:
		if id != "" {
			return "我"
		}
	}
	c := b.people[id]
	for _, v := range []string{c.Remark, c.Nickname, c.Alias, id} {
		if s := xClean(v); s != "" {
			return s
		}
	}
	return "未知用户"
}
func (b *xBook) sender(v native.Message) string {
	if v.Outgoing || v.From == b.owner && b.owner != "" {
		return "我"
	}
	if v.Sender != "" {
		if remark := xClean(b.people[v.Sender].Remark); remark != "" {
			return remark
		}
		if n := xClean(b.people[v.Peer].Members[v.Sender]); n != "" {
			return n
		}
		return b.name(v.Sender)
	}
	return b.name(v.Peer)
}
func xText(m native.Message) string {
	if m.Deleted {
		return "[已撤回]"
	}
	switch m.Type {
	case 1, 10000:
		return xClean(m.Text)
	case 3:
		return "[图片]"
	case 34:
		return "[语音]"
	case 43, 62:
		return "[视频]"
	case 47:
		return "[表情]"
	case 48:
		return "[位置]"
	case 49:
		s := xClean(xmlText(m.Text, "title"))
		label := map[string]string{"57": "引用", "5": "链接", "6": "文件", "19": "转发", "33": "小程序", "36": "小程序", "2000": "转账"}[strings.TrimSpace(xmlText(m.Text, "type"))]
		if label == "" {
			label = "分享"
		}
		return "[" + label + "] " + s
	case 37:
		return "[好友请求]"
	default:
		return xClean(messagePreview(m))
	}
}
func (b *xBook) matchName(name string) []string {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil
	}
	if name == xFilePeer || name == "文件传输助手" {
		return []string{xFilePeer}
	}
	var out []string
	for id, c := range b.people {
		if !xValidPeer(id) || c.Username != id {
			continue
		}
		for _, s := range []string{c.Remark, c.Nickname, c.Alias} {
			if s != "" && s == name && xClean(s) == s {
				out = append(out, id)
				break
			}
		}
	}
	sort.Strings(out)
	return out
}
func (b *xBook) matches(id, q string) bool {
	c := b.people[id]
	return q == "" || strings.Contains(strings.ToLower(strings.Join([]string{b.name(id), id, c.Nickname, c.Remark, c.Alias}, "\n")), strings.ToLower(q))
}
func (b *xBook) peers(people, unread bool, q string) []string {
	return b.filtered(people, unread, false, q)
}
func (b *xBook) filtered(people, unread, archived bool, q string) []string {
	ids := map[string]bool{}
	for id, t := range b.threads {
		if t.visible > 0 && (!unread || t.unread > 0) {
			ids[id] = true
		}
	}
	if !unread {
		for id, c := range b.people {
			if people || c.Pinned() || (archived && (b.inbox.Archive[id] || q != "")) {
				ids[id] = true
			}
		}
		if people && b.owner != "" {
			ids[xFilePeer] = true
		}
	}
	var result []string
	for id := range ids {
		if b.archived(id) == archived && b.matches(id, q) {
			result = append(result, id)
		}
	}
	sort.Slice(result, func(i, j int) bool {
		a, c := result[i], result[j]
		if !people {
			if p1, p2 := b.people[a].Pinned(), b.people[c].Pinned(); p1 != p2 {
				return p1
			}
			if s1, s2 := b.last(a).Timestamp, b.last(c).Timestamp; s1 != s2 {
				return s1 > s2
			}
		}
		if n1, n2 := b.name(a), b.name(c); n1 != n2 {
			return n1 < n2
		}
		return a < c
	})
	return result
}
func (b *xBook) last(peer string) native.Message {
	if t := b.threads[peer]; t != nil {
		return t.last
	}
	return native.Message{}
}
func (b *xBook) get(peer, id string) (native.Message, bool) {
	if t := b.threads[peer]; t != nil {
		if i, ok := t.index[id]; ok {
			return t.list[i], true
		}
	}
	return native.Message{}, false
}
func (b *xBook) summary() string {
	threads, total, unread := 0, 0, 0
	for id, t := range b.threads {
		if t.visible > 0 {
			threads++
			total += t.visible
			if !b.archived(id) {
				unread += t.unread
			}
		}
	}
	return fmt.Sprintf("%d 对话  ·  %d 消息  ·  %d 联系人记录  ·  未读 %d", threads, total, len(b.people), unread)
}
func xTime(ts uint32) string {
	if ts == 0 {
		return "           "
	}
	return time.Unix(int64(ts), 0).Format("01-02 15:04")
}
