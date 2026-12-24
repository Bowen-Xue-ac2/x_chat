package main

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/kevmo314/wechat-cli/internal/native"
)

type xScreen struct {
	toHub   bool
	book    *xBook
	width   int
	color   bool
	device  string
	offline bool
	peer    string
	// Only a deliberate list or read command can rebind a displayed row number.
	rows, refs                      []string
	mode, filter, search            string
	offset, historyOffset, pageSize int
	hits                            []xHit
	quoteID, focusID                string
}

func (s *xScreen) c(code, txt string) string {
	if !s.color {
		return txt
	}
	return "\x1b[" + code + "m" + txt + "\x1b[0m"
}
func (s *xScreen) green(t string) string  { return s.c("1;38;2;72;211;143", t) }
func (s *xScreen) blue(t string) string   { return s.c("38;2;109;199;255", t) }
func (s *xScreen) gold(t string) string   { return s.c("38;2;255;203;109", t) }
func (s *xScreen) dim(t string) string    { return s.c("38;2;146;160;184", t) }
func (s *xScreen) purple(t string) string { return s.c("38;2;200;162;255", t) }
func (s *xScreen) title(t string) string  { return "  " + s.green("◆  ") + s.blue(t) }
func (s *xScreen) prompt() string {
	loc := "~"
	if s.peer != "" {
		loc += "/" + xShort(s.book.name(s.peer), min(24, s.width/3))
	}
	return s.green("x_chat") + " " + s.purple(loc) + s.blue(" > ")
}
func xNumber(s string, n int) int {
	if s == "" {
		return -1
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return -1
		}
	}
	i, e := strconv.Atoi(s)
	if e != nil || i < 1 || i > n {
		return -1
	}
	return i - 1
}

const xListSize = 16

func (s *xScreen) open(raw string) string {
	switch raw {
	case "..", "/", "~", "":
		return s.welcome(s.offline)
	case "filehelper", "文件传输助手":
		if s.book.owner == "" && s.book.threads[xFilePeer] == nil {
			return s.gold("  没有此会话")
		}
		return s.pick(xHit{peer: xFilePeer})
	}
	if i := xNumber(raw, len(s.hits)); i >= 0 {
		return s.pick(s.hits[i])
	}
	if _, e := strconv.Atoi(raw); e == nil {
		return s.gold("  超出当前页的编号范围")
	}
	if _, ok := s.book.people[raw]; ok || s.book.threads[raw] != nil {
		return s.pick(xHit{peer: raw})
	}
	ids := s.book.matchName(raw)
	if len(ids) != 1 {
		return s.gold("  请用 contacts 关键词 搜索，再用 open N 选择唯一会话")
	}
	return s.pick(xHit{peer: ids[0]})
}
func (s *xScreen) who() string {
	if s.peer == "" {
		return s.title("首页")
	}
	return s.title(xShort(s.book.name(s.peer), 42)) + "  " + s.dim(xClean(s.peer))
}
func (s *xScreen) line(v native.Message, n int) string {
	name := xShort(s.book.sender(v), 28)
	sender := s.blue(name)
	if v.Outgoing {
		sender = s.green(name)
	}
	marker := s.purple(fmt.Sprintf("%02d", n))
	if s.focusID == v.ID {
		marker = s.gold(fmt.Sprintf("›%02d", n))
	}
	body := xText(v)
	if v.Deleted {
		body = s.dim("[已撤回]")
	}
	if v.Type == 49 && !v.Deleted {
		if q, ok := native.ReferenceFor(v); ok {
			text := q.Content
			sender := xClean(q.Name)
			if ref, found := s.book.get(v.Peer, q.ID); found {
				text = xText(ref)
				sender = s.book.sender(ref)
			}
			if sender != "" {
				sender += " · "
			}
			body = s.dim("│ "+xShort(sender+text, max(12, s.width-14))) + "\n" + xSafeBody(xmlText(v.Text, "title"))
		}
	}
	if v.Type == 1 && !v.Deleted {
		body = xSafeBody(v.Text)
	}
	return "  " + marker + "  " + s.dim(xTime(v.Timestamp)) + "  " + sender + "\n      " + strings.ReplaceAll(ansi.Hardwrap(body, max(12, s.width-9), true), "\n", "\n      ")
}
func xSafeBody(body string) string {
	lines := strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n")
	for i, v := range lines {
		lines[i] = xClean(v)
	}
	return strings.Join(lines, "\n")
}

func (s *xScreen) history(size, offset int, q string) string {
	if s.peer == "" {
		return s.gold("  请先 open N 或 filehelper")
	}
	t := s.book.threads[s.peer]
	if t == nil || t.visible == 0 {
		s.refs = nil
		return s.who() + "\n  " + s.dim("还没有已同步的消息")
	}
	var matches []native.Message
	for _, v := range t.list {
		if !visibleChatMessage(v) {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(xText(v)), strings.ToLower(q)) {
			continue
		}
		matches = append(matches, v)
	}
	if len(matches) == 0 {
		s.refs = nil
		return s.dim("  未找到消息")
	}
	if s.focusID != "" {
		for i, m := range matches {
			if m.ID == s.focusID {
				offset = max(0, len(matches)-min(len(matches), max(size, i+size/2+1)))
				break
			}
		}
	}
	if offset >= len(matches) {
		return s.dim("  已到最早记录")
	}
	end := len(matches) - max(0, offset)
	start := max(0, end-size)
	s.refs = nil
	s.pageSize = size
	s.search = q
	s.historyOffset = offset
	var out strings.Builder
	out.WriteString(s.who() + s.dim(fmt.Sprintf("  %d–%d / %d", start+1, end, len(matches))))
	for _, m := range matches[start:end] {
		s.refs = append(s.refs, m.ID)
		out.WriteString("\n" + s.line(m, len(s.refs)))
	}
	s.focusID = ""
	if offset == 0 && q == "" {
		s.book.markSeen(s.peer)
	}
	return out.String()
}
