package main

import (
	"bytes"
	tea "charm.land/bubbletea/v2"
	"context"
	"github.com/charmbracelet/x/ansi"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func workFake(t *testing.T) *workChat {
	t.Helper()
	m := newWorkChat(context.Background(), xFlags{plain: true}, true)
	t.Cleanup(m.close)
	return m
}
func cmdForTest(t *testing.T, m *workChat, line string) {
	t.Helper()
	cmd := m.dispatch(line)
	if cmd == nil {
		return
	}
	msg := cmd()
	done, ok := msg.(workDone)
	if !ok {
		t.Fatalf("unexpected command %s", line)
	}
	m.Update(done)
	if done.err != nil {
		t.Fatalf("%s: %v", line, done.err)
	}
}
func TestXChatUnifiedRouting(t *testing.T) {
	m := workFake(t)
	cmdForTest(t, m, "ls")
	if m.ws != 0 || !strings.Contains(m.notice, "1 / 2 / 3") {
		t.Fatal("workspace gate")
	}
	cmdForTest(t, m, "search Welcome")
	var found [lastWorkspace + 1]bool
	for _, r := range m.rows {
		found[r.ws] = true
	}
	if !found[1] || !found[2] || !found[3] || !found[4] || !found[5] {
		t.Fatalf("missing cross-workspace results %v", found)
	}
	cmdForTest(t, m, "1")
	cmdForTest(t, m, "open #general")
	if m.peer != "C01" || m.ws != 1 || len(m.rows) == 0 {
		t.Fatal("selection")
	}
	cmdForTest(t, m, "reply 1")
	if m.reply.id == "" {
		t.Fatal("no target")
	}
	cmdForTest(t, m, "2")
	if m.reply.id != "" || m.peer != "" {
		t.Fatal("stale recipient")
	}
	cmdForTest(t, m, "open #general")
	before := len(m.rows)
	cmdForTest(t, m, "hello")
	if len(m.rows) != before+1 || m.rows[len(m.rows)-1].body != "hello" {
		t.Fatal("top-level post")
	}
	cmdForTest(t, m, "thread 1")
	cmdForTest(t, m, "plain from thread")
	if m.thread != "" || m.rows[len(m.rows)-1].body != "plain from thread" {
		t.Fatal("thread armed by read")
	}
	cmdForTest(t, m, "reply 1 nested")
	if m.thread == "" || m.reply.id != "" || m.rows[len(m.rows)-1].body != "nested" {
		t.Fatal("one shot reply")
	}
	cmdForTest(t, m, "todo 1")
	cmdForTest(t, m, "todo 1")
	if len(m.rail.State.Items) != 3 {
		t.Fatal("duplicate tag")
	}
	cmdForTest(t, m, "3")
	cmdForTest(t, m, "open reader")
	if m.peer != "reader" {
		t.Fatal("WeChat selection")
	}
	cmdForTest(t, m, "reply 1")
	cmdForTest(t, m, "确认")
	if !strings.Contains(m.rows[len(m.rows)-1].body, "↪") || m.reply.id != "" {
		t.Fatal("WeChat quote")
	}
	cmdForTest(t, m, "todo 1")
	if len(m.rail.State.Items) != 4 {
		t.Fatal("missing WeChat task")
	}
	cmdForTest(t, m, "home")
	if m.peer != "" || m.ws != 0 {
		t.Fatal("active recipient on home")
	}
}
func TestXChatWorkIndex(t *testing.T) {
	m := workFake(t)
	s := m.spaces[1]
	root := t.TempDir()
	t.Setenv("LOCALAPPDATA", root)
	s.demo = false
	s.dirty = true
	s.localIndex = filepath.Join(root, "local.slack")
	if e := s.saveIndex(); e != nil {
		t.Fatal(e)
	}
	raw, e := os.ReadFile(s.localIndex)
	if e != nil || bytes.Contains(raw, []byte("Welcome")) {
		t.Fatal("index protection")
	}
	other := &workSlack{workSpace: m.spaces[2].workSpace, localIndex: s.localIndex, seen: map[string]string{}}
	other.loadIndex()
	if other.self != "" {
		t.Fatal("index crossed teams")
	}
	s.self = ""
	s.history = nil
	s.loadIndex()
	if s.self == "" || len(s.history["C01"]) == 0 {
		t.Fatal("cold start")
	}
	m.offline = true
	s.api = nil
	s.poll = nil
	cmdForTest(t, m, "1")
	cmdForTest(t, m, "open #general")
	if m.peer != "C01" || len(m.rows) == 0 {
		t.Fatal("offline selection")
	}
}

func TestXChatWorkMission(t *testing.T) {
	m := workFake(t)
	cmdForTest(t, m, "1")
	cmdForTest(t, m, "open 1")
	before := len(m.rows)
	cmdForTest(t, m, "task @alex 2027-01-01 Review --dry-run")
	if len(m.rows) != before {
		t.Fatal("preview sent")
	}
	cmdForTest(t, m, "task @alex 2027-01-01 Review")
	if len(m.rows) != before+1 || !strings.Contains(m.rows[before].body, "Review") || !strings.Contains(m.rows[before].body, "2027-01-01") {
		t.Fatal("missing card")
	}
	cmdForTest(t, m, "3")
	cmdForTest(t, m, "open reader")
	if m.dispatch("task @alex 2027-01-01 Review") != nil {
		t.Fatal("unexpected WeChat dispatch")
	}
}

func TestXChatWorkIME(t *testing.T) {
	m := workFake(t)
	m.Update(tea.WindowSizeMsg{Width: 112, Height: 28})
	v := m.View()
	if v.Cursor == nil || v.Cursor.Position.Y != 26 || strings.Contains(v.Content, "\x1b[") {
		t.Fatal("no native cursor or ANSI survived")
	}
	x := v.Cursor.Position.X
	m.field.SetValue("中文pin")
	m.field.CursorEnd()
	if got := m.View().Cursor.Position.X - x; got != 7 {
		t.Fatalf("CJK displacement %d", got)
	}
	if !strings.Contains(v.Content, "Todoist") {
		t.Fatal("task rail")
	}
	m.Update(tea.WindowSizeMsg{Width: 48, Height: 14})
	m.field.SetValue(strings.Repeat("中文", 100))
	m.field.CursorEnd()
	v = m.View()
	if v.Cursor.Position.X >= 48 || v.Cursor.Position.Y != 12 {
		t.Fatal("viewport cursor")
	}
	for _, line := range strings.Split(v.Content, "\n") {
		if ansi.StringWidth(line) > 48 {
			t.Fatal("row overflow")
		}
	}
}
func TestXChatWorkOfflineNeverPosts(t *testing.T) {
	m := workFake(t)
	cmdForTest(t, m, "1")
	cmdForTest(t, m, "open 1")
	m.offline = true
	if m.send("hello") != nil {
		t.Fatal("sent offline")
	}
	if m.tasks("add hello") != nil {
		t.Fatal("task write offline")
	}
	m.offline = false
	m.field.SetValue("@a")
	m.field.CursorEnd()
	m.suggest(false)
	if len(m.choices) == 0 || m.choices[0] != "@alex" {
		t.Fatal("mention completion")
	}
	m.complete()
	if m.field.Value() != "@alex " {
		t.Fatal("mention insertion")
	}
}
