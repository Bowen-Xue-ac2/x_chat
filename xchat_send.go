package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/x/term"
	"github.com/kevmo314/wechat-cli/internal/native"
)

const xFilePeer = "filehelper"
const xTextLimit = 60 * 1024

type xDraft struct {
	owner, peer, text, publicName string
	target                        *native.Message
}

func xValidText(text string) bool {
	return utf8.ValidString(text) && len(text) <= xTextLimit && strings.TrimSpace(text) != "" &&
		!strings.ContainsFunc(text, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\t' })
}
func xValidPeer(id string) bool {
	return id != "" && len(id) <= 256 && utf8.ValidString(id) && !strings.ContainsFunc(id, func(r rune) bool {
		return unicode.IsControl(r) || unicode.IsSpace(r) || unicode.In(r, unicode.Cf)
	})
}
func (d xDraft) validFor(owner, peer string) bool {
	if d.owner == "" || d.owner != owner || d.peer != peer || !xValidPeer(peer) || !xValidText(d.text) {
		return false
	}
	return d.target == nil || (d.target.Peer == peer && xQuotable(*d.target) && len(d.target.Text)+len(d.text) <= 48*1024)
}

// No retry: a timeout may happen after WeChat processed the request.
func xDispatch(ctx context.Context, client xTransport, owner, peer string, d xDraft) chatSendResult {
	if client == nil || !d.validFor(owner, peer) {
		return chatSendResult{Err: errors.New("invalid send target")}
	}
	ctx, stop := context.WithTimeout(ctx, 40*time.Second)
	defer stop()
	if ctx.Err() != nil {
		return chatSendResult{Err: ctx.Err()}
	}
	var r chatSendResult
	if d.target != nil {
		r = client.reply(ctx, *d.target, d.text, d.publicName)
	} else {
		r = client.send(ctx, peer, d.text)
	}
	if r.Accepted && (r.Peer != peer || r.Message.ID == "" || r.Message.Peer != peer || !r.Message.Outgoing) {
		return chatSendResult{Err: errors.New("uncertain result: receipt identity mismatch")}
	}
	return r
}
func xSendNotice(r chatSendResult) string {
	switch {
	case r.Accepted && r.Err == nil:
		return "微信服务器已接受 · 已保存到本机"
	case r.Accepted:
		return "微信服务器已接受 · 本机保存不完整，请先同步，勿重复发送"
	default:
		return "未确认送达 · " + xFailure(r.Err) + " · 没有自动重试"
	}
}
func xSendOptions(args []string) (peer string, apply, ok bool) {
	if (len(args) != 2 && len(args) != 3) || (args[0] != "--to" && args[0] != "--name") || (args[0] == "--to" && !xValidPeer(args[1])) || strings.HasPrefix(args[1], "-") || strings.TrimSpace(args[1]) == "" {
		return
	}
	if len(args) == 3 && args[2] != "--dry-run" && args[2] != "--apply" {
		return
	}
	return args[1], len(args) == 2 || args[2] == "--apply", true
}
func xPipeDraft(in io.Reader, s chatSnapshot, owner, id string) (xDraft, error) {
	var empty xDraft
	_, known := s.Contacts[id]
	if !known && id != xFilePeer {
		for _, v := range s.Messages {
			if v.Peer == id && visibleChatMessage(v) {
				known = true
				break
			}
		}
		if !known {
			return empty, errors.New("无法匹配联系人 ID，请先在 x_chat 里用 contacts 查找")
		}
	}
	raw, err := io.ReadAll(io.LimitReader(in, 2*xTextLimit+4))
	if err != nil || len(raw) > 2*xTextLimit+3 {
		return empty, errors.New("无法读取正文或正文过长")
	}
	defer clear(raw)
	text := strings.TrimPrefix(string(raw), "\ufeff")
	text = strings.TrimSuffix(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	d := xDraft{owner: owner, peer: id, text: text}
	if !d.validFor(owner, id) {
		return empty, errors.New("需要有效 UTF-8 正文，最多 60 KiB")
	}
	return d, nil
}
func xSendFromPipe(ctx context.Context, a *xAccount, args []string) int {
	peer, apply, ok := xSendOptions(args)
	if !ok || term.IsTerminal(os.Stdin.Fd()) {
		fmt.Fprintln(os.Stderr, "请通过标准输入传入 UTF-8 正文，再用 x_chat send --to ID [--dry-run]")
		return 2
	}
	if args[0] == "--name" {
		ids := xNewBook(a.owner, a.snapshot).matchName(peer)
		if len(ids) != 1 || !xDirect(ids[0], a.owner) {
			fmt.Fprintln(os.Stderr, "需要唯一的个人联系人，请用 check --name 核对。群聊请按 ID 选择。")
			return 2
		}
		peer = ids[0]
	}
	d, err := xPipeDraft(os.Stdin, a.snapshot, a.owner, peer)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	if !apply {
		fmt.Printf("预览 · %s · %d 字符 · 仅检查，未发送\n", xClean(args[1]), utf8.RuneCountInString(d.text))
		return 0
	}
	r := xDispatch(ctx, a.service, a.owner, peer, d)
	fmt.Println(xSendNotice(r))
	if !r.Accepted || r.Err != nil {
		return 5
	}
	saved, err := a.store.chatSnapshot(a.owner)
	if err != nil {
		fmt.Fprintln(os.Stderr, "无法核对归档 · 不要重发")
		return 5
	}
	for _, m := range saved.Messages {
		if m.ID == r.Message.ID && m.Peer == peer && m.Outgoing && m.Text == d.text {
			fmt.Println("已核对服务端消息 ID、收件人和本机归档")
			return 0
		}
	}
	fmt.Fprintln(os.Stderr, "归档未匹配 · 请同步核对，勿重发")
	return 5
}
