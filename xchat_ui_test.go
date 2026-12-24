package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/kevmo314/wechat-cli/internal/native"
)

func xTestStore(t *testing.T) nativeStore {
	t.Helper()
	s, err := xOpenStore(Store{Dir: filepath.Join(t.TempDir(), "user", "desktop")})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestXChatHomeArchiveAndReadRestart(t *testing.T) {
	n := xTestStore(t)
	s := xFixture()
	b := s.book
	if err := b.restore(n, true); err != nil {
		t.Fatal(err)
	}
	if text := s.welcome(false); strings.Contains(text, "本机备注") || !strings.Contains(text, "没有未读消息") {
		t.Fatal("home shows read conversations")
	}
	b.people["bb"] = native.Contact{Username: "bb", Nickname: "gh_not_an_official_account"}
	msg := []native.Message{xMsg("50", "gh_news", "newsletter", 7), xMsg("51", "weixin", "service", 7), xMsg("52", "bb", "Hello new day", 7)}
	b.ingest(chatSyncResult{Messages: msg}, true, "")
	if got := s.welcome(false); !strings.Contains(got, "Hello new day") || strings.Contains(got, "newsletter") || strings.Contains(got, "service") || len(s.hits) != 1 {
		t.Fatal("incorrect unread list")
	}
	if len(b.hits("ls", "")) != 2 || len(b.hits("archive", "")) != 2 || len(b.hits("contacts", "gh_not")) != 1 {
		t.Fatal("archive classification")
	}
	if len(b.hits("find", "newsletter")) != 0 || len(b.hits("all", "newsletter")) != 1 || len(b.hits("archive", "newsletter")) != 1 {
		t.Fatal("archive search")
	}
	if s.incoming(msg[:2]) != "" {
		t.Fatal("archive notifications leaked")
	}
	if err := b.setArchived("gh_news", false); err != nil {
		t.Fatal(err)
	}
	if err := b.setArchived("bb", true); err != nil {
		t.Fatal(err)
	}
	copyBook := func() *xBook {
		var data chatSnapshot
		data.Contacts = b.people
		for _, v := range b.threads {
			data.Messages = append(data.Messages, v.list...)
		}
		c := xNewBook("owner", data)
		if err := c.restore(n, true); err != nil {
			t.Fatal(err)
		}
		return c
	}
	c := copyBook()
	hits := c.hits("home", "")
	if len(hits) != 1 || hits[0].peer != "gh_news" || c.threads["bb"].unread != 1 {
		t.Fatal("manual overrides or unread positions lost")
	}
	c.markSeen("gh_news")
	if err := c.flush(); err != nil {
		t.Fatal(err)
	}
	if len(copyBook().hits("home", "")) != 0 {
		t.Fatal("read marker did not survive restart")
	}
	raw, err := os.ReadFile(filepath.Join(n.dir, "inbox.json"))
	if err != nil || !strings.HasPrefix(string(raw), xRecordHeader) || strings.Contains(string(raw), "gh_news") {
		t.Fatal("unprotected inbox data")
	}
}

func TestXChatLegacyUnreadAndNoCrossOwner(t *testing.T) {
	n := xTestStore(t)
	if err := n.save("drafts.json", chatDraftState{Owner: "owner", Unread: map[string]int{"aa": 1}}); err != nil {
		t.Fatal(err)
	}
	b := xFixture().book
	if err := b.restore(n, true); err != nil {
		t.Fatal(err)
	}
	if len(b.hits("home", "")) != 1 || b.threads["aa"].unread != 1 {
		t.Fatal("legacy unread not restored")
	}
	if err := b.setArchived("bb", true); err != nil {
		t.Fatal(err)
	}
	other := xNewBook("new", chatSnapshot{Messages: []native.Message{xMsg("10", "aa", "example", 2)}})
	if err := other.restore(n, false); err != nil || other.archived("bb") || len(other.hits("home", "")) != 0 {
		t.Fatal("inbox crossed accounts")
	}
	b.writeInbox = func(xInbox) error { return errors.New("read only") }
	if b.setArchived("aa", true) == nil || b.archived("aa") {
		t.Fatal("archive changed after failed save")
	}
}

func TestXChatSearchSelectionAndQuotes(t *testing.T) {
	s := xFixture()
	b := s.book
	b.people["cc"] = native.Contact{Username: "cc", Nickname: "alpha plan"}
	b.ingest(chatSyncResult{Messages: []native.Message{xMsg("19", "aa", "Alpha team plan", 9)}}, true, "")
	result, ok := s.output("alpha plan")
	if !ok || len(s.hits) != 2 || !strings.Contains(result, "消息") || !strings.Contains(result, "联系") {
		t.Fatal("combined matching or case folding failed")
	}
	b.ingest(chatSyncResult{Messages: []native.Message{xMsg("21", "bb", "alpha plan", 11)}}, true, "")
	if view := s.open("02"); s.peer != "aa" || !strings.Contains(view, "›02") {
		t.Fatal("search result changed after sync")
	}
	s.quote("02")
	s.history(1, 0, "")
	if _, dry := s.compose("send", "message --dry-run"); dry != nil || s.quoteID != "19" {
		t.Fatal("preview sent or changed quote")
	}
	_, d := s.compose("send", "message")
	if d == nil || d.target == nil || d.target.ID != "19" || s.quoteID != "" {
		t.Fatal("stable quote was lost or reused")
	}
	_, plain := s.compose("send", "follow-up")
	if plain == nil || plain.target != nil {
		t.Fatal("second send retained a quote")
	}
	s.quote("1")
	s.open("bb")
	if s.quoteID != "" {
		t.Fatal("reply crossed recipients")
	}
	q := xMsg("93", "aa", "<appmsg><title>noted</title><type>57</type><refermsg><svrid>19</svrid><content>preview</content></refermsg></appmsg>", 12)
	q.Type = 49
	b.ingest(chatSyncResult{Messages: []native.Message{q}}, true, "")
	if out := s.open("aa"); !strings.Contains(out, "noted") || !strings.Contains(out, "│ ") {
		t.Fatal("missing quote preview")
	}
	if out := s.jump("03"); !strings.Contains(out, "›02") || s.peer != "aa" {
		t.Fatal("jump failed")
	}
	if len(b.hits("find", "Alpha team")) != 2 {
		t.Fatal("quote content was not indexed")
	}
}

func xKey(text string) tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(text)} }
func TestXChatFullScreenSearchQuoteAndSend(t *testing.T) {
	f := &xStub{}
	s := xFixture()
	d := xNewDesk(t.Context(), s, f, nil)
	d.Init()
	if !d.home || d.visible() || !strings.Contains(d.View(), "聊天记录") || strings.Contains(d.View(), "本机备注") {
		t.Fatal("implicit conversation visible")
	}
	d.Update(xPulled{xPull{pages: []chatSyncResult{{Messages: []native.Message{xMsg("13", "bb", "Study plan", 13), xMsg("18", "gh_post", "newsletter", 18)}}}}})
	if s.book.threads["bb"].unread != 1 || len(d.hits) != 1 || d.hits[0].peer != "bb" {
		t.Fatal("home auto-read or archive leaked")
	}
	d.Update(xKey("study"))
	if len(d.hits) != 1 || d.hits[0].id != "13" {
		t.Fatal("message search failed")
	}
	d.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if d.home || d.chat.selected != "bb" || d.chat.selectedMessageID != "13" || s.book.threads["bb"].unread != 0 {
		t.Fatal("did not open search context")
	}
	d.Update(tea.KeyMsg{Type: tea.KeyUp})
	if d.chat.selected != "bb" || d.chat.selectedMessageID != "10" {
		t.Fatal("up changed recipient")
	}
	d.Update(tea.KeyMsg{Type: tea.KeyCtrlR})
	if d.chat.replyTargets["bb"].ID != "10" || !strings.Contains(d.View(), "引用") {
		t.Fatal("no active reply")
	}
	d.Update(xKey("noted"))
	cmd := d.handle(tea.KeyMsg{Type: tea.KeyEnter})
	if cmd == nil || !d.chat.sending {
		t.Fatal("Enter did not submit")
	}
	if d.handle(tea.KeyMsg{Type: tea.KeyEnter}) != nil {
		t.Fatal("duplicate queued send")
	}
	d.Update(cmd())
	if f.replies != 1 || f.sends != 0 || d.chat.sending || d.chat.replyTargets["bb"].ID != "" {
		t.Fatal("quoted reply not delivered once")
	}
	d.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if !d.home || d.input.Value() != "study" || d.visible() {
		t.Fatal("lost search when returning")
	}
	d.Update(tea.KeyMsg{Type: tea.KeyCtrlK})
	if !d.home || d.input.Value() != "" || len(d.hits) != 0 {
		t.Fatal("home not cleared")
	}
}
func TestXChatFullScreenScopedReadAndLayout(t *testing.T) {
	f := &xStub{}
	s := xFixture()
	d := xNewDesk(t.Context(), s, f, nil)
	d.Init()
	d.Update(tea.BlurMsg{})
	d.Update(xPulled{xPull{pages: []chatSyncResult{{Messages: []native.Message{xMsg("20", "aa", "unread", 12)}}}}})
	d.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if s.book.threads["aa"].unread != 1 {
		t.Fatal("background view marked read")
	}
	d.Update(tea.FocusMsg{})
	if s.book.threads["aa"].unread != 0 {
		t.Fatal("foreground read missed")
	}
	for _, w := range []int{34, 48, 66, 112} {
		d.Update(tea.WindowSizeMsg{Width: w, Height: 16})
		for _, line := range strings.Split(d.View(), "\n") {
			if ansi.StringWidth(line) >= w {
				t.Fatal("overflow", w, ansi.StringWidth(line))
			}
		}
	}
	d.Update(xKey("draft"))
	d.Update(tea.KeyMsg{Type: tea.KeyUp})
	if d.chat.selected != "aa" {
		t.Fatal("typed draft switched recipient")
	}
	d.Update(tea.KeyMsg{Type: tea.KeyEsc})
	d.Update(tea.KeyMsg{Type: tea.KeyTab})
	if len(d.hits) != 2 {
		t.Fatal("cannot reach conversations")
	}
	id := d.hits[0].peer
	d.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'a'}, Alt: true})
	if !s.book.archived(id) {
		t.Fatal("toggle did not archive")
	}
}
func TestXChatInlineAndOneShotNoReplay(t *testing.T) {
	f := &xStub{}
	s := xFixture()
	ui := xLine(s, func(context.Context) xPull { return xPull{} }, f)
	ui.ctx = t.Context()
	ui.input.Focus()
	ui.Update(xKey("本机"))
	if len(ui.matches) != 1 {
		t.Fatal("live lookup")
	}
	ui.Update(tea.KeyMsg{Type: tea.KeyDown})
	ui.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if s.peer != "aa" {
		t.Fatal("selection failed")
	}
	ui.run("send test")
	ui.run("send --apply")
	ui.wg.Wait()
	if f.sends != 1 || len(ui.history) != 0 {
		t.Fatal("send history or dispatch count")
	}
	ui.delivered(chatSendResult{Accepted: true, Peer: "aa", Message: native.Message{Peer: "aa", ID: "99", Outgoing: true, Type: 1}})
	ui.run("send --apply")
	ui.wg.Wait()
	if f.sends != 1 {
		t.Fatal("obsolete confirmation replayed a message")
	}
}
func TestXChatFullScreenOfflineNoWrites(t *testing.T) {
	s := xFixture()
	s.offline = true
	f := &xStub{}
	d := xNewDesk(t.Context(), s, f, nil)
	d.open(xHit{peer: "aa"})
	d.Update(xKey("local only"))
	d.Update(tea.KeyMsg{Type: tea.KeyEnter})
	d.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'a'}, Alt: true})
	n := xTestStore(t)
	if d.persist(n) != nil || f.sends != 0 || s.book.archived("aa") || d.chat.sending {
		t.Fatal("offline side effect")
	}
	if _, err := os.Stat(filepath.Join(n.dir, "drafts.json")); !os.IsNotExist(err) {
		t.Fatal("wrote offline draft")
	}
}
