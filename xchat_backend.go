package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/kevmo314/wechat-cli/internal/native"
)

// Every running reader has exactly one lock and owns one account. Sources are
// never selected by scanning someone else's profile or by "latest modified".
type xAccount struct {
	store         nativeStore
	owner, device string
	snapshot      chatSnapshot
	service       *chatService
	unlock        func() error
}

var xNotPaired = errors.New("x_chat · 当前设备尚未登录")
var xProfileMismatch = errors.New("x_chat · 设备与已保存的登录类型不一致")

func xAccountFor(s Store, exclusive bool) (*xAccount, error) {
	n, err := xOpenStore(s)
	if err != nil {
		return nil, err
	}
	a := &xAccount{store: n, device: filepath.Base(s.Dir)}
	if exclusive {
		lock, err := s.readerLock()
		if err != nil {
			return nil, err
		}
		a.unlock = lock.Close
	}
	ok := false
	defer func() {
		if !ok {
			a.close()
		}
	}()
	st, err := n.state()
	if err != nil {
		return nil, err
	}
	if st.Account == nil {
		return nil, xNotPaired
	}
	profile, err := native.NormalizeProfile(a.device)
	if err != nil || st.Account.Username == "" || st.Account.Profile != profile {
		return nil, xProfileMismatch
	}
	a.owner = st.Account.Username
	a.snapshot, err = n.chatSnapshot(a.owner)
	if err != nil {
		return nil, err
	}
	a.service = &chatService{store: n, owner: a.owner}
	ok = true
	return a, nil
}
func (a *xAccount) close() {
	if a.service != nil {
		a.service.close()
	}
	if a.unlock != nil {
		a.unlock()
		a.unlock = nil
	}
}

func xStatusLine(device string, snap chatSnapshot) string {
	peers := map[string]bool{}
	visible := 0
	for _, m := range snap.Messages {
		if visibleChatMessage(m) {
			visible++
			peers[m.Peer] = true
		}
	}
	return fmt.Sprintf("x_chat · %s · 已保存会话 · %d 个对话 · %d 条可见消息 · %d 条联系人记录", device, len(peers), visible, len(snap.Contacts))
}
func xReport(err error) int {
	if errors.Is(err, xNotPaired) {
		fmt.Fprintln(os.Stderr, "x_chat · 尚未登录，运行 x_chat login --window")
		return 3
	}
	if errors.Is(err, xProfileMismatch) {
		fmt.Fprintln(os.Stderr, err)
		return 3
	}
	fmt.Fprintln(os.Stderr, "x_chat · "+xFailure(err))
	return 1
}

type xTransport interface {
	sync(context.Context) chatSyncResult
	send(context.Context, string, string) chatSendResult
	reply(context.Context, native.Message, string, string) chatSendResult
}

type xPull struct {
	pages       []chatSyncResult
	err         error
	retry, more bool
}

// Journal and cursor changes belong to chatService. A later network failure
// cannot roll back pages already committed, so callers receive that prefix.
func xDrain(parent context.Context, client xTransport, limit int) xPull {
	var p xPull
	for len(p.pages) < limit {
		if err := parent.Err(); err != nil {
			p.err = err
			break
		}
		ctx, cancel := context.WithTimeout(parent, 35*time.Second)
		part := client.sync(ctx)
		cancel()
		if part.Err != nil {
			p.err = part.Err
			p.retry = part.Retry
			break
		}
		p.pages = append(p.pages, part)
		p.more = part.More
		if !p.more {
			break
		}
	}
	return p
}

func xSyncOnce(ctx context.Context, a *xAccount) int {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	before := len(a.snapshot.Messages)
	pages := 0
	for pages < 512 {
		p := xDrain(ctx, a.service, 8)
		pages += len(p.pages)
		if p.err != nil {
			fmt.Fprintf(os.Stderr, "已完成 %d 批 · ", pages)
			return xReport(p.err)
		}
		if !p.more {
			break
		}
		if pages == 512 {
			fmt.Fprintln(os.Stderr, "本轮已保存 512 批，仍有后续，请再执行 sync。")
			return 4
		}
	}
	// Verify the durable projection rather than the in-memory wire count.
	snap, err := a.store.chatSnapshot(a.owner)
	if err != nil {
		return xReport(err)
	}
	fmt.Printf("同步成功 · %d 批 · 新增 %d 条记录\n%s\n", pages, len(snap.Messages)-before, xStatusLine(a.device, snap))
	return 0
}
