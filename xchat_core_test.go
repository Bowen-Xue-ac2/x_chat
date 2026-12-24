package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kevmo314/wechat-cli/internal/native"
)

type xStub struct {
	pulls                 []chatSyncResult
	calls, sends, replies int
	name                  string
	fail                  error
}

func (f *xStub) sync(ctx context.Context) chatSyncResult {
	f.calls++
	if len(f.pulls) == 0 {
		return chatSyncResult{}
	}
	out := f.pulls[0]
	f.pulls = f.pulls[1:]
	return out
}
func (f *xStub) send(ctx context.Context, id, txt string) chatSendResult {
	f.sends++
	if f.fail != nil {
		return chatSendResult{Err: f.fail}
	}
	return chatSendResult{Accepted: true, Peer: id, Text: txt, Message: native.Message{ID: "99", Peer: id, Text: txt, Type: 1, Outgoing: true}}
}
func (f *xStub) reply(ctx context.Context, v native.Message, txt, name string) chatSendResult {
	f.replies++
	f.name = name
	return chatSendResult{Accepted: true, Peer: v.Peer, Message: native.Message{ID: "98", Peer: v.Peer, Type: 49, Outgoing: true}}
}
func xMsg(id, peer, text string, ts uint32) native.Message {
	return native.Message{ID: id, Peer: peer, Text: text, From: peer, To: "owner", Type: 1, Timestamp: ts}
}
func xFixture() *xScreen {
	snap := chatSnapshot{
		Contacts: map[string]native.Contact{
			"aa": {Username: "aa", Nickname: "甲", Remark: "本机备注"},
			"bb": {Username: "bb", Nickname: "乙"},
		},
		Messages: []native.Message{xMsg("10", "aa", "A", 2), xMsg("10", "bb", "B", 1)},
	}
	return &xScreen{width: 91, book: xNewBook("owner", snap)}
}
func TestXChatViewAndStableReferences(t *testing.T) {
	s := xFixture()
	pane := s.list("ls", "", 0)
	if !strings.Contains(pane, "本机备注") || strings.Contains(pane, "\x1b") {
		t.Fatal("wrong name or color")
	}
	s.book.ingest(chatSyncResult{Messages: []native.Message{xMsg("12", "bb", "new", 11)}}, true, "")
	s.open("01")
	if s.peer != "aa" || s.refs[0] != "10" {
		t.Fatal("row reference changed")
	}
	s.book.ingest(chatSyncResult{Messages: []native.Message{xMsg("20", "aa", "late", 1)}}, true, s.peer)
	target, r := s.compose("reply", "01 Mixed Case")
	if r == nil || r.target.ID != "10" || r.text != "Mixed Case" {
		t.Fatal("wrong quote", target)
	}
	f := &xStub{}
	resp := xDispatch(context.Background(), f, s.book.owner, s.peer, *r)
	if !resp.Accepted || f.replies != 1 || f.sends != 0 || f.name != "甲" {
		t.Fatal("quote leaked a private contact remark")
	}
	if _, again := s.compose("reply", "--apply"); again != nil {
		t.Fatal("legacy confirmation duplicated a reply")
	}
}
func TestXChatDuplicateNamesAndBoundSends(t *testing.T) {
	s := xFixture()
	s.book.people["cc"] = native.Contact{Username: "cc", Nickname: "乙"}
	if len(s.book.matchName("乙")) != 2 || len(s.book.matchName("本机")) != 0 {
		t.Fatal("exact match only")
	}
	s.open("乙")
	if s.peer != "" {
		t.Fatal("ambiguous name resolved")
	}
	s.open("filehelper")
	_, original := s.compose("send", "test 世界")
	s.open("aa")
	if _, d := s.compose("send", "--apply"); d != nil || original == nil || original.peer != xFilePeer {
		t.Fatal("send crossed peers")
	}
	_, d := s.compose("send", "test")
	f := &xStub{fail: context.DeadlineExceeded}
	if d == nil {
		t.Fatal("missing send")
	}
	if xDispatch(context.Background(), f, "other", s.peer, *d).Err == nil || f.sends != 0 {
		t.Fatal("cross-account dispatch")
	}
	if xDispatch(context.Background(), f, "owner", "bb", *d).Err == nil || f.sends != 0 {
		t.Fatal("cross-chat dispatch")
	}
	if xDispatch(context.Background(), f, "owner", s.peer, *d).Err == nil || f.sends != 1 {
		t.Fatal("send was retried")
	}
	if !strings.Contains(xSendNotice(chatSendResult{Accepted: true, Err: os.ErrPermission}), "已接受") {
		t.Fatal("accepted but not stored")
	}
}
func TestXChatRecallScopedByPeer(t *testing.T) {
	s := xFixture()
	s.open("aa")
	s.quote("1")
	if s.quoteID != "10" {
		t.Fatal("no quote target")
	}
	recall := xMsg("1000", "aa", "<sysmsg type=\"revokemsg\"><revokemsg><session>aa</session><newmsgid>10</newmsgid></revokemsg></sysmsg>", 5)
	recall.Type = 10002
	s.book.ingest(chatSyncResult{Messages: []native.Message{recall}}, true, "aa")
	if _, d := s.compose("send", "test"); d != nil {
		t.Fatal("quoted a recall")
	}
	if !s.book.last("aa").Deleted || s.book.last("bb").Deleted {
		t.Fatal("delete scope")
	}
}
func TestXChatIncrementalProjection(t *testing.T) {
	s := xFixture()
	newer := xMsg("14", "aa", "third", 5)
	newer.Sequence = 3
	earlier := xMsg("15", "aa", "second", 5)
	earlier.Sequence = 2
	batch := chatSyncResult{Messages: []native.Message{newer, earlier, newer}}
	events := s.book.ingest(batch, true, "")
	if len(events) != 2 || events[0].ID != "15" || s.book.last("aa").ID != "14" {
		t.Fatal("same-second ordering")
	}
	if len(s.book.ingest(batch, true, "")) != 0 || s.book.threads["aa"].unread != 2 {
		t.Fatal("echo duplicate")
	}
	newer.Timestamp = 8
	newer.Sequence = 5
	s.book.ingest(chatSyncResult{Messages: []native.Message{newer}}, true, "")
	if s.book.last("aa").Timestamp != 8 {
		t.Fatal("receipt order update lost")
	}
	s.list("unread", "", 0)
	s.open("1")
	if s.book.threads["aa"].unread != 0 {
		t.Fatal("unread baseline")
	}
}
func TestXChatSyncFailureAfterDurablePrefix(t *testing.T) {
	f := &xStub{pulls: []chatSyncResult{{More: true}, {Err: context.DeadlineExceeded, Retry: true}}}
	p := xDrain(context.Background(), f, 4)
	if p.err == nil || !p.retry || len(p.pages) != 1 || f.calls != 2 {
		t.Fatal("lost committed page")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if !errors.Is(xDrain(ctx, f, 2).err, context.Canceled) || f.calls != 2 {
		t.Fatal("cancelled sync started")
	}
}
func TestXChatPipelineAndPrivatePreview(t *testing.T) {
	s := chatSnapshot{Contacts: map[string]native.Contact{"p": {Username: "p"}}}
	if _, err := xPipeDraft(strings.NewReader("text"), s, "owner", "missing"); err == nil {
		t.Fatal("unknown ID")
	}
	if d, err := xPipeDraft(strings.NewReader("\ufeff第一行\r\nLine 2\r\n"), s, "owner", "p"); err != nil || d.text != "第一行\nLine 2" {
		t.Fatal("UTF-8 body changed")
	}
	for _, v := range []string{"", "\x00a", " \n", "bad\x1b]window", strings.Repeat("a", xTextLimit+1)} {
		if _, err := xPipeDraft(strings.NewReader(v), s, "owner", xFilePeer); err == nil {
			t.Fatal("accepted invalid body")
		}
	}
	for _, args := range [][]string{{"send", "--apply"}, {"sync", "--apply"}, {"login", "--desktop", "--tablet"}, {"send", "--to", "p", "--offline"}, {"send", "--to", "p", "--apply", "wrong"}} {
		if _, err := xParse(args); err == nil {
			t.Fatal("accepted", args)
		}
	}
	if _, apply, ok := xSendOptions([]string{"--to", "p"}); !ok || !apply {
		t.Fatal("one invocation should send")
	}
	if _, apply, ok := xSendOptions([]string{"--to", "p", "--dry-run"}); !ok || apply {
		t.Fatal("dry run must never send")
	}
	if xDirect("test@chatroom", "o") || xDirect("gh_bot", "o") {
		t.Fatal("group treated as person")
	}
	secret := "do-not-echo"
	if strings.Contains(xFailure(fmt.Errorf("private record %s", secret)), secret) {
		t.Fatal("error disclosed secret")
	}
}
func TestXChatArchiveOwnershipAndEcho(t *testing.T) {
	dir := t.TempDir()
	n, e := xOpenStore(Store{Dir: filepath.Join(dir, "owner", "desktop")})
	if e != nil {
		t.Fatal(e)
	}
	a := xAccount{store: n, owner: "o"}
	m := xMsg("12", "aa", "test", 3)
	m.Outgoing = true
	dup := m
	dup.Peer = "bb"
	for _, r := range []nativeJournal{
		{Owner: "o", Messages: []native.Message{m, dup}},
		{Owner: "other", Messages: []native.Message{xMsg("0", "aa", "hidden", 4)}},
	} {
		if err := n.journal(r); err != nil {
			t.Fatal(err)
		}
	}
	c, err := a.receipts("aa")
	if err != nil || c.sent != 1 || c.lastEcho {
		t.Fatal("local journal treated as independent echo")
	}
	echo := nativeJournal{Owner: "o", Messages: []native.Message{m}, Batch: native.SyncBatch{Commands: []native.SyncCommand{{ID: 5}}}}
	if err := n.journal(echo); err != nil {
		t.Fatal(err)
	}
	c, err = a.receipts("aa")
	if err != nil || !c.lastEcho || c.echoed != 1 {
		t.Fatal("missed echo")
	}
	snap, err := n.chatSnapshot("o")
	if err != nil || len(snap.Messages) != 2 {
		t.Fatal("cross-account leak or lost colliding ID")
	}
}
func TestXChatCommandLoopAndShutdown(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	start := make(chan struct{})
	live := xLine(xFixture(), func(c context.Context) xPull { close(start); <-c.Done(); return xPull{err: c.Err()} }, &xStub{})
	live.ctx = ctx
	live.refresh(false)
	<-start
	if live.refresh(false) != nil {
		t.Fatal("overlapping sync")
	}
	live.screen.open("aa")
	live.run("send private message")
	live.run("contacts private name")
	live.run("status")
	if strings.Join(live.history, " ") != "status" {
		t.Fatal("history retained sensitive input")
	}
	cancel()
	done := make(chan struct{})
	go func() { live.wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("shutdown blocked")
	}
}
func TestXChatUntrustedText(t *testing.T) {
	if s := xClean("a\x1b[2Jb\u202e\u0007"); s != "ab" {
		t.Fatalf("control characters survived %q", s)
	}
	s := xFixture()
	s.color = true
	if !strings.Contains(s.prompt(), "\x1b[") {
		t.Fatal("missing color")
	}
	s.color = false
	if strings.Contains(s.welcome(false)+s.help()+s.prompt(), "\x1b") {
		t.Fatal("NO_COLOR")
	}
}

func TestXChatSessionRenewal(t *testing.T) {
	old := &native.Account{Username: "one", Profile: "desktop"}
	matching := &native.Account{Username: "one", Profile: "desktop"}
	changed := &native.Account{Username: "two", Profile: "desktop"}
	wrongDevice := &native.Account{Username: "one", Profile: "android-tablet"}
	if xCheckRenewal(old, matching) != nil || xCheckRenewal(nil, matching) != nil {
		t.Fatal("same user couldn't renew")
	}
	for _, next := range []*native.Account{nil, changed, wrongDevice, {}} {
		if !errors.Is(xCheckRenewal(old, next), xOtherOwner) {
			t.Fatal("unverified replacement accepted")
		}
	}
	if _, err := xParse([]string{"sync", "--renew"}); err == nil {
		t.Fatal("unrequested login")
	}
	opts, err := xParse([]string{"login", "--renew", "--window", "--desktop"})
	if err != nil || !opts.renew || !opts.window || opts.device != "desktop" {
		t.Fatal("invalid renewal options")
	}
}

func TestXChatDefaultReaderAndOffline(t *testing.T) {
	s := xFixture()
	ui := xLine(s, nil, nil)
	if ui.watch || ui.sender != nil {
		t.Fatal("offline side effect")
	}
	s.open("aa")
	ui.run("send hello")
	if ui.sending {
		t.Fatal("offline send started")
	}
	if !strings.Contains(xUsage(true), "--dry-run") || strings.Contains(xUsage(true), "\x1b") {
		t.Fatal("help failed")
	}
	if _, ok := s.output("read 0"); !ok {
		t.Fatal("reader limit")
	}
	for i := 1; i <= 35; i++ {
		id := fmt.Sprintf("user%02d", i)
		s.book.people[id] = native.Contact{Username: id, Nickname: id}
	}
	s.output("contacts user")
	if len(s.rows) != 16 {
		t.Fatal("page length")
	}
	s.output("next")
	s.open("01")
	if s.peer != "user17" {
		t.Fatal("incorrect second page")
	}
}

func TestXChatProtectedRecordRejectsUnexpectedInput(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "test.json")
	if err := os.WriteFile(path, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := readProtectedRecord(path); err == nil {
		t.Fatal("unexpected plaintext accepted")
	}
	t.Setenv("NO_COLOR", "1")
	o, err := xParse([]string{"status"})
	if err != nil || !o.plain {
		t.Fatal("NO_COLOR ignored")
	}
}
