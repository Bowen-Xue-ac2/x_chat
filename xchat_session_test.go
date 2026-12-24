package main

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestXChatWorkerReconnect(t *testing.T) {
	var h wxHealth
	for i := 0; i < 12; i++ {
		delay := wxStep(&h, xPull{err: errors.New("disconnect"), retry: true}, int64(i))
		if delay != min(120*time.Second, 3*time.Second<<i) || h.State != "network" || h.LastOK != 0 {
			t.Fatal(h, delay)
		}
	}
	if d := wxStep(&h, xPull{more: true}, 100); h.LastOK != 100 || h.Failures != 0 || d != time.Second {
		t.Fatal("resume", h)
	}
	if d := wxStep(&h, xPull{err: errors.New("native session returned status -13; session may need login again")}, 102); d != 0 || h.LastOK != 100 || h.State != "login" || !strings.Contains(h.hint(), "pair 3") {
		t.Fatal("must stop until QR confirmation")
	}
	if d := wxStep(&h, xPull{}, 103); d != 5*time.Second || h.State != "online" || h.LastOK != 103 {
		t.Fatal("renewed", h)
	}
}
func TestXChatWorkerLock(t *testing.T) {
	n := nativeStore{dir: t.TempDir()}
	if wxRunning(n) {
		t.Fatal("phantom worker")
	}
	gate := wxGuard(n, "worker")
	if e := gate.Lock(); e != nil {
		t.Fatal(e)
	}
	defer gate.Close()
	if !wxRunning(n) {
		t.Fatal("missing worker")
	}
	if e := wxEnsure(n, false); e != nil {
		t.Fatal(e)
	}
	if e := gate.Close(); e != nil {
		t.Fatal(e)
	}
	if e := n.save("session-policy.json", wxPolicy{Disabled: true}); e != nil {
		t.Fatal(e)
	}
	if e := wxEnsure(n, false); e != nil || wxRunning(n) {
		t.Fatal("manual stop was ignored")
	}
}
func TestXChatWorkerInboxMerge(t *testing.T) {
	store := nativeStore{dir: t.TempDir()}
	a, b := xNewBook("demo", chatSnapshot{}), xNewBook("demo", chatSnapshot{})
	for _, x := range []*xBook{a, b} {
		if err := x.restore(store, true); err != nil {
			t.Fatal(err)
		}
	}
	a.inbox.Read["one"] = xAnchor{"a", 10}
	if e := a.setArchived("one", true); e != nil {
		t.Fatal(e)
	}
	b.inbox.Read["one"] = xAnchor{"b", 9}
	b.inbox.Read["two"] = xAnchor{"c", 11}
	if e := b.setArchived("two", true); e != nil {
		t.Fatal(e)
	}
	var fresh xInbox
	if e := store.load("inbox.json", &fresh); e != nil || !fresh.Archive["one"] || !fresh.Archive["two"] || fresh.Read["one"].ID != "a" || fresh.Read["two"].ID != "c" {
		t.Fatalf("markers overwritten: %v", e)
	}
}
func TestXChatWorkHomeNavigation(t *testing.T) {
	m := workFake(t)
	for _, cmd := range []string{"search Welcome", "open 1", "reply 1", "cd .."} {
		cmdForTest(t, m, cmd)
	}
	if m.view != "search" || m.query != "Welcome" || m.reply.id != "" || m.peer != "" {
		t.Fatal("back to results", m.view)
	}
	for _, cmd := range []string{"1", "open #general", "thread 1", "cd"} {
		cmdForTest(t, m, cmd)
	}
	if m.view != "topic" || m.thread != "" {
		t.Fatal("back to channel")
	}
	cmdForTest(t, m, "cd ..")
	if m.ws != 1 || m.view != "ls" {
		t.Fatal("back to workspace")
	}
	cmdForTest(t, m, "cd")
	if m.ws != 0 || m.view != "home" {
		t.Fatal("back to chat home")
	}
	if m.dispatch("cd ..") == nil || !m.toHub {
		t.Fatal("back to hub")
	}
	m = workFake(t)
	cmdForTest(t, m, "4")
	cmdForTest(t, m, "open 1")
	if m.dispatch("cd home") == nil || !m.toHub || len(m.rows) != 1 {
		t.Fatal("home was sent")
	}
}
