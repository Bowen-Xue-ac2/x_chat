package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

func xDirect(id, owner string) bool {
	return id != owner && xValidPeer(id) && !strings.Contains(id, "@") && !strings.HasPrefix(id, "gh_")
}

type xReceiptCheck struct {
	sent, echoed, incomingAfter int
	lastEcho                    bool
}

// Match the local accept receipt with an independent incoming sync command.
// A send journal alone is not a server echo or a peer read receipt.
func (a *xAccount) receipts(peer string) (xReceiptCheck, error) {
	var r xReceiptCheck
	paths, err := filepath.Glob(filepath.Join(a.store.dir, "batches", "*.json"))
	if err != nil {
		return r, err
	}
	sort.Strings(paths)
	last := ""
	latest := uint32(0)
	accepted := map[string]bool{}
	echoed := map[string]bool{}
	for _, path := range paths {
		var rec nativeJournal
		if err = a.store.load(filepath.Join("batches", filepath.Base(path)), &rec); err != nil {
			return r, err
		}
		if rec.Owner != a.owner {
			continue
		}
		for _, m := range rec.Messages {
			if m.Peer != peer || !m.Outgoing || m.ID == "" {
				continue
			}
			if len(rec.Batch.Commands) == 0 {
				accepted[m.ID] = true
				last = m.ID
				latest = m.Timestamp
			} else {
				echoed[m.ID] = true
			}
		}
	}
	r.sent = len(accepted)
	for id := range accepted {
		if echoed[id] {
			r.echoed++
		}
	}
	r.lastEcho = echoed[last]
	if last != "" {
		for _, m := range a.snapshot.Messages {
			if m.Peer == peer && m.Timestamp > latest && !m.Outgoing && !m.Deleted && visibleChatMessage(m) {
				r.incomingAfter++
			}
		}
	}
	return r, nil
}

func xCheck(a *xAccount, args []string) int {
	if len(args) != 2 || (args[0] != "--to" && args[0] != "--name") {
		fmt.Fprintln(os.Stderr, "x_chat check --name 姓名 或 --to ID")
		return 2
	}
	book := xNewBook(a.owner, a.snapshot)
	peer := args[1]
	if args[0] == "--name" {
		ids := book.matchName(peer)
		if len(ids) != 1 {
			fmt.Printf("精确匹配 %d 项 · 未选中\n", len(ids))
			return 2
		}
		peer = ids[0]
	} else if _, found := book.people[peer]; !found && book.threads[peer] == nil && peer != xFilePeer {
		fmt.Println("没有匹配的对话")
		return 2
	}
	count := 0
	if th := book.threads[peer]; th != nil {
		count = th.visible
	}
	kind := "群聊或服务账号"
	if peer == xFilePeer {
		kind = "文件传输助手"
	} else if xDirect(peer, book.owner) {
		kind = "个人会话"
	}
	fmt.Printf("唯一匹配 · %s · 可见消息 %d\n", kind, count)
	r, err := a.receipts(peer)
	if err != nil {
		return xReport(err)
	}
	fmt.Printf("本机发送回执 %d · 独立同步匹配 %d", r.sent, r.echoed)
	if r.sent != 0 {
		latest := "未见"
		if r.lastEcho {
			latest = "已匹配"
		}
		fmt.Printf(" · 最近回显%s · 之后新收到 %d 条", latest, r.incomingAfter)
	}
	fmt.Println()
	return 0
}
