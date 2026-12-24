package main

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/kevmo314/wechat-cli/internal/native"
)

func xWords(line string) (string, string) {
	cmd, tail, _ := strings.Cut(strings.TrimSpace(line), " ")
	return strings.ToLower(cmd), strings.TrimSpace(tail)
}
func (s *xScreen) message(number string) (native.Message, bool) {
	i := xNumber(number, len(s.refs))
	if i < 0 || s.peer == "" {
		return native.Message{}, false
	}
	m, ok := s.book.get(s.peer, s.refs[i])
	return m, ok && visibleChatMessage(m)
}
func (s *xScreen) context(id string) string {
	m, ok := s.book.get(s.peer, id)
	if !ok || !visibleChatMessage(m) {
		return s.gold("  原消息未同步到本机")
	}
	s.focusID = id
	return s.history(11, 0, "")
}
func (s *xScreen) jump(n string) string {
	m, ok := s.message(n)
	if !ok || m.Deleted {
		return s.gold("  请选择当前会话里有效的消息编号")
	}
	ref, ok := native.ReferenceFor(m)
	if !ok {
		return s.gold("  这条消息没有引用")
	}
	return s.context(ref.ID)
}
func xQuotable(m native.Message) bool {
	n, err := strconv.ParseUint(m.ID, 10, 64)
	return err == nil && n > 0 && m.Type > 0 && m.Type != 10000 && m.Type != 10002 && !m.Deleted && visibleChatMessage(m)
}
func (s *xScreen) quote(n string) string {
	m, ok := s.message(n)
	if !ok || !xQuotable(m) {
		return s.gold("  消息无法引用或已撤回")
	}
	s.quoteID = m.ID
	return s.dim("  │ "+s.book.sender(m)+"  "+xShort(xText(m), 56)) + "\n  " + s.blue("send 正文") + s.dim(" 引用回复    Esc 取消")
}
func (s *xScreen) compose(verb, tail string) (string, *xDraft) {
	if s.peer == "" || s.book.owner == "" {
		return s.gold("  请先选择会话"), nil
	}
	// Ignore an obsolete confirmation on its own. It must never become a second
	// message, or be routed to a different chat after navigation.
	if tail == "" || tail == "--apply" {
		return s.gold("  请输入 send 正文 或 reply 编号 正文，回车直接发送"), nil
	}
	tail = strings.TrimSpace(strings.TrimSuffix(tail, " --apply"))
	preview := tail == "--dry-run" || strings.HasSuffix(tail, " --dry-run")
	if preview {
		tail = strings.TrimSpace(strings.TrimSuffix(tail, "--dry-run"))
	}
	d := &xDraft{owner: s.book.owner, peer: s.peer, text: tail}
	id := s.quoteID
	if verb == "reply" || verb == "quote" {
		n, text := xWords(tail)
		m, ok := s.message(n)
		if !ok || text == "" || text == "--apply" {
			return s.gold("  reply 消息编号 正文"), nil
		}
		id = m.ID
		d.text = text
	}
	if id != "" {
		target, ok := s.book.get(s.peer, id)
		if !ok || !xQuotable(target) || target.Peer != s.peer {
			return s.gold("  引用不存在或已撤回，未发送。Esc 取消引用"), nil
		}
		if len(target.Text)+len(d.text) > 48*1024 {
			return s.gold("  正文与引用合计超过 48 KiB"), nil
		}
		d.target = &target
		d.publicName = publicQuoteName(s.book.people, target)
	}
	if !d.validFor(s.book.owner, s.peer) {
		return s.gold("  正文或联系人无效"), nil
	}
	if preview {
		return s.dim("  预览 · 未发送  ") + s.blue(s.book.name(d.peer)), nil
	}
	s.quoteID = ""
	return s.dim("  ↑ ") + s.blue(s.book.name(d.peer)), d
}
func (s *xScreen) global(tail string) string {
	if tail == "" {
		return s.open("~")
	}
	if tail == "--all" {
		return s.gold("  search --all 关键词")
	}
	if strings.HasPrefix(tail, "--all ") {
		return s.list("all", strings.TrimSpace(tail[6:]), 0)
	}
	return s.list("find", tail, 0)
}
func (s *xScreen) output(line string) (string, bool) {
	verb, tail := xWords(line)
	switch verb {
	case "ls", "chats":
		return s.list("ls", tail, 0), true
	case "contacts", "people":
		return s.list("contacts", tail, 0), true
	case "unread":
		return s.list("unread", tail, 0), true
	case "archive":
		if tail == "." {
			return s.archiveItem("", true), true
		}
		if _, err := strconv.Atoi(tail); err == nil {
			return s.archiveItem(tail, true), true
		}
		return s.list("archive", tail, 0), true
	case "unarchive", "restore":
		if tail == "." {
			tail = ""
		}
		return s.archiveItem(tail, false), true
	case "next", "prev":
		if s.mode == "" {
			return s.open("~"), true
		}
		by := xListSize
		if verb == "prev" {
			by = -by
		}
		return s.list(s.mode, s.filter, s.offset+by), true
	case "cd", "open":
		return s.open(tail), true
	case "..", "back", "home", "/":
		return s.open("~"), true
	case "filehelper":
		return s.open(xFilePeer), true
	case "pwd", "who":
		return s.who(), true
	case "read", "history":
		n := 20
		if tail != "" {
			n = xNumber(tail, 200) + 1
			if n < 1 {
				return s.gold("  read 1–200"), true
			}
		}
		return s.history(n, 0, ""), true
	case "older", "newer":
		by := max(1, s.pageSize)
		if verb == "newer" {
			by = -by
		}
		return s.history(max(1, s.pageSize), max(0, s.historyOffset+by), s.search), true
	case "find", "/search":
		return s.global(tail), true
	case "search":
		if s.peer == "" || strings.HasPrefix(tail, "--all ") {
			return s.global(tail), true
		}
		if tail == "" {
			return s.gold("  search 关键词"), true
		}
		return s.history(20, 0, tail), true
	case "jump", "original":
		return s.jump(tail), true
	case "quote":
		return s.quote(tail), true
	case "cancel":
		s.quoteID = ""
		return s.dim("  已取消引用"), true
	case "help", "?":
		return s.help(), true
	}
	if s.peer == "" {
		if _, err := strconv.Atoi(line); err == nil {
			return s.open(line), true
		}
		return s.global(line), true
	}
	return "", false
}
func (s *xScreen) help() string {
	rows := [][2]string{
		{"首页输入关键词 / find 关键词", "查联系人和聊天记录。消息结果可定位上下文"},
		{"search --all 关键词", "搜索全部，包括归档"},
		{"home / unread / ls", "搜索首页 / 未读集合 / 会话列表"},
		{"contacts 关键词", "按备注、昵称、别名或 ID 搜索联系人"},
		{"archive / archive 关键词", "归档入口 / 在归档内搜索"},
		{"archive 01 / unarchive 01", "归档或移回列表项。用 . 指代当前对话"},
		{"next / prev", "列表翻页"},
		{"open 01 / cd 01 / filehelper", "进入会话或查看命中的消息"},
		{"pwd / cd ..", "当前会话与 ID / 返回首页"},
		{"read 20 / older / newer", "消息记录 / 往前翻页 / 往后翻页"},
		{"search 关键词 / jump 03", "在当前会话查找 / 跳到被引用的原消息"},
		{"sync / watch on / watch off", "立即收取 / 持续接收 / 暂停自动收取"},
	}
	if s.book.owner != "" && !s.offline {
		rows = append(rows, [][2]string{
			{"send 正文", "回车即发。末尾加 --dry-run 仅预览。超时不重试"},
			{"reply 03 正文", "直接引用第 03 条消息回复"},
			{"quote 03 / cancel", "选中引用，下一次 send 带上原消息 / 取消引用"},
			{"tui", "全屏搜索与单聊。Enter 发送，Ctrl+G 帮助"},
		}...)
	}
	rows = append(rows, [2]string{"status / quit", "同步状态 / 退出"})
	var out strings.Builder
	out.WriteString(s.title("命令   ·   Tab 补全  ↑ ↓ 历史"))
	for _, r := range rows {
		out.WriteString("\n  " + s.blue(r[0]) + "  " + s.dim(r[1]))
	}
	return out.String()
}
func (s *xScreen) incoming(updates []native.Message) string {
	var lines []string
	for _, m := range updates {
		if s.book.archived(m.Peer) && s.peer != m.Peer {
			continue
		}
		if m.Peer == s.peer && s.search == "" && s.historyOffset == 0 {
			s.refs = append(s.refs, m.ID)
			lines = append(lines, s.line(m, len(s.refs)))
		} else {
			head := "  " + s.green("●") + "  " + s.blue(xShort(s.book.name(m.Peer), 24)) + "  "
			text := xText(m)
			if m.Outgoing || m.Sender != "" {
				text = s.book.sender(m) + "  " + text
			}
			lines = append(lines, head+s.dim(xShort(text, max(s.width-36, 12))))
		}
	}
	if len(lines) > 8 {
		return fmt.Sprintf("  %s  %d 条新消息，read 或 unread 查看", s.green("●"), len(lines))
	}
	return strings.Join(lines, "\n")
}
