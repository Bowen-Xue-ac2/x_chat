package main

import (
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
	"github.com/kevmo314/wechat-cli/internal/native"
)

// A result keeps immutable conversation and message IDs. List positions never
// become recipient IDs just because another message arrived in the meantime.
type xHit struct{ peer, id string }

func xTokens(q string) []string { return strings.Fields(strings.ToLower(xClean(q))) }
func xContains(haystack string, words []string) bool {
	haystack = strings.ToLower(haystack)
	for _, word := range words {
		if !strings.Contains(haystack, word) {
			return false
		}
	}
	return true
}
func (b *xBook) messageSearchText(m native.Message) string {
	text := xText(m)
	if ref, ok := native.ReferenceFor(m); ok {
		if original, found := b.get(m.Peer, ref.ID); found {
			if !original.Deleted {
				text += " " + xText(original)
			}
		} else {
			text += " " + xClean(ref.Content)
		}
	}
	return text
}
func (b *xBook) hits(mode, query string) []xHit {
	words := xTokens(query)
	archive := mode == "archive"
	if mode != "find" && mode != "all" && !(archive && len(words) > 0) {
		ids := b.filtered(mode == "contacts", mode == "unread" || mode == "home", archive, query)
		out := make([]xHit, 0, len(ids))
		for _, id := range ids {
			out = append(out, xHit{peer: id})
		}
		return out
	}
	if len(words) == 0 {
		return nil
	}
	var people, messages []xHit
	candidates := map[string]bool{}
	for id := range b.people {
		candidates[id] = true
	}
	for id := range b.threads {
		candidates[id] = true
	}
	if b.owner != "" {
		candidates[xFilePeer] = true
	}
	for id := range candidates {
		if id == "" || mode != "all" && b.archived(id) != archive {
			continue
		}
		c := b.people[id]
		if xContains(strings.Join([]string{b.name(id), id, c.Remark, c.Nickname, c.Alias}, " "), words) {
			people = append(people, xHit{peer: id})
		}
		if t := b.threads[id]; t != nil {
			for i := len(t.list) - 1; i >= 0; i-- {
				m := t.list[i]
				if m.Deleted || !visibleChatMessage(m) {
					continue
				}
				if xContains(b.messageSearchText(m), words) {
					messages = append(messages, xHit{id, m.ID})
				}
			}
		}
	}
	sort.Slice(people, func(i, j int) bool {
		a, z := people[i].peer, people[j].peer
		exact := func(id string) bool { return strings.EqualFold(b.name(id), query) || strings.EqualFold(id, query) }
		if exact(a) != exact(z) {
			return exact(a)
		}
		if b.last(a).Timestamp != b.last(z).Timestamp {
			return b.last(a).Timestamp > b.last(z).Timestamp
		}
		if b.name(a) != b.name(z) {
			return b.name(a) < b.name(z)
		}
		return a < z
	})
	sort.SliceStable(messages, func(i, j int) bool {
		a, _ := b.get(messages[i].peer, messages[i].id)
		z, _ := b.get(messages[j].peer, messages[j].id)
		if a.Timestamp != z.Timestamp {
			return a.Timestamp > z.Timestamp
		}
		return a.Peer < z.Peer
	})
	// Interleave result types so contacts cannot bury matching messages.
	out := make([]xHit, 0, len(people)+len(messages))
	for len(people) > 0 || len(messages) > 0 {
		p, m := min(4, len(people)), min(8, len(messages))
		out = append(out, people[:p]...)
		out = append(out, messages[:m]...)
		people, messages = people[p:], messages[m:]
	}
	return out
}

func xExcerpt(raw, query string, width int) string {
	text := xClean(raw)
	words := xTokens(query)
	if len(words) > 0 && ansi.StringWidth(text) > width {
		lower := strings.ToLower(text)
		if at := strings.Index(lower, words[0]); at > 0 {
			start := utf8.RuneCountInString(lower[:at]) - max(3, width/5)
			if start > 0 {
				text = "…" + string([]rune(text)[start:])
			}
		}
	}
	return xShort(text, width)
}
func (s *xScreen) row(hit xHit, index int, mode, q string, selected bool) string {
	id := hit.peer
	last := s.book.last(id)
	isMsg := hit.id != ""
	if isMsg {
		last, _ = s.book.get(hit.peer, hit.id)
	}
	name := xShort(s.book.name(id), min(26, max(8, s.width/4)))
	badge := ""
	if t := s.book.threads[id]; t != nil && t.unread > 0 {
		badge = s.gold(fmt.Sprintf(" ●%d", t.unread))
	}
	if s.book.archived(id) {
		badge += s.dim(" 存")
	}
	marker := "  "
	if selected {
		marker = s.gold("› ")
	}
	num := s.blue(fmt.Sprintf("%02d", index))
	kind := ""
	if isMsg {
		kind = s.purple("消息") + " "
	} else if mode == "find" || mode == "contacts" || mode == "all" || mode == "archive" && q != "" {
		kind = s.blue("联系") + " "
		if strings.HasSuffix(id, "@chatroom") {
			kind = s.purple("群聊") + " "
		}
	} else if s.book.people[id].Pinned() {
		kind = s.gold("◆ ")
	}
	head := marker + num + "  " + kind + s.green(name) + badge
	if !isMsg && (mode == "contacts" || mode == "find" || mode == "all" || mode == "archive" && q != "") {
		if name != id {
			head += "  " + s.dim(xClean(id))
		}
	} else if last.ID != "" {
		if s.width >= 62 {
			head += "  " + s.dim(xTime(last.Timestamp))
		}
		body := xText(last)
		if isMsg {
			body = s.book.messageSearchText(last)
		}
		if last.Outgoing || last.Sender != "" {
			body = s.book.sender(last) + "  " + body
		}
		head += "  " + s.dim(xExcerpt(body, q, max(6, s.width-ansi.StringWidth(head)-5)))
	}
	return ansi.Truncate(head, max(10, s.width-2), "…")
}
func (s *xScreen) bind(hits []xHit) {
	s.hits = append([]xHit(nil), hits...)
	s.rows = nil
	for _, v := range hits {
		s.rows = append(s.rows, v.peer)
	}
}
func (s *xScreen) leave() {
	s.peer = ""
	s.quoteID = ""
	s.refs = nil
	s.search = ""
	s.focusID = ""
	s.historyOffset = 0
}
func (s *xScreen) list(mode, q string, offset int) string {
	all := s.book.hits(mode, q)
	offset = max(0, offset)
	if offset > 0 && offset >= len(all) {
		return s.dim("  已到末页")
	}
	s.leave()
	s.mode = mode
	s.filter = q
	s.offset = offset
	end := min(len(all), offset+xListSize)
	s.bind(all[offset:end])
	label := map[string]string{"ls": "会话", "unread": "未读", "archive": "归档", "contacts": "联系人", "find": "联系人与聊天记录", "all": "搜索 · 含归档", "home": "未读"}[mode]
	var lines []string
	if len(all) == 0 {
		note := "没有匹配结果"
		switch mode {
		case "home", "unread":
			note = "没有未读消息"
		case "find":
			note = "没有匹配结果，search --all 关键词 可包含归档"
		case "archive":
			note = "没有匹配的归档"
		}
		return s.title(label) + "  " + s.dim(note)
	}
	lines = append(lines, s.title(label)+s.dim(fmt.Sprintf("   %d–%d / %d", offset+1, end, len(all))))
	for i, h := range s.hits {
		lines = append(lines, s.row(h, i+1, mode, q, false))
	}
	if len(all) > xListSize {
		lines = append(lines, "  "+s.dim("next / prev  翻页   open N  打开当前页条目"))
	}
	return strings.Join(lines, "\n")
}

func (s *xScreen) heading(offline bool) string {
	label := s.device
	if offline {
		label += " · 离线"
	}
	chats, unread := s.book.unreadCount()
	head := "  " + s.green("x_chat") + "  " + s.dim(xVersion) + "  " + s.purple(label)
	if s.width < 66 {
		head += "\n  "
	} else {
		head += "     "
	}
	return head + s.gold(fmt.Sprintf("未读 %d / %d 个对话", unread, chats)) + "   " + s.dim(fmt.Sprintf("归档 %d", s.book.archiveCount()))
}
func (s *xScreen) welcome(offline bool) string {
	body := s.list("home", "", 0)
	return s.heading(offline) + "\n\n" + s.title("搜索") + "  " + s.dim("直接输入关键词，查联系人与聊天记录") + "\n\n" + body + "\n\n  " + s.blue("open N") + " 打开   " + s.blue("ls") + " 会话   " + s.blue("archive") + " 归档   " + s.blue("help") + " 命令"
}
func (s *xScreen) pick(hit xHit) string {
	if hit.peer == "" {
		return s.gold("  会话已失效")
	}
	s.leave()
	s.peer = hit.peer
	if hit.id != "" {
		return s.context(hit.id)
	}
	s.book.markSeen(s.peer)
	return s.history(20, 0, "")
}
func (s *xScreen) archiveItem(arg string, archive bool) string {
	if s.offline || s.book.owner == "" {
		return s.gold("  只读浏览中，归档设置未更改")
	}
	id := s.peer
	if arg != "" {
		i := xNumber(arg, len(s.rows))
		if i < 0 {
			return s.gold("  请使用当前列表编号")
		}
		id = s.rows[i]
	}
	if id == "" {
		return s.gold("  请先选中会话或指定编号")
	}
	if err := s.book.setArchived(id, archive); err != nil {
		return s.gold("  保存归档设置失败，已保留原设置")
	}
	verb := "已移回"
	if archive {
		verb = "已归档"
	}
	if id == s.peer {
		s.leave()
	}
	return s.green("  "+verb) + "  " + s.book.name(id)
}
