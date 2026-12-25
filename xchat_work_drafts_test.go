package main

import (
	"github.com/Bowen-Xue-ac2/x_work/drafts"
	"strings"
	"testing"
)

func TestXChatWorkDraftSaveAndResume(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	m := workFake(t)
	cmdForTest(t, m, "1")
	cmdForTest(t, m, "open 1")
	before := len(m.rows)
	m.field.SetValue("new message")
	if !m.keepInput() || m.field.Value() != "" || len(m.rows) != before {
		t.Fatal("save sent or lost text")
	}
	s, err := drafts.Local()
	if err != nil {
		t.Fatal(err)
	}
	rows, err := s.List("chat", m.draftOwner())
	if err != nil || len(rows) != 1 {
		t.Fatal("no local draft", err)
	}
	id := rows[0].ID
	cmdForTest(t, m, "2")
	cmdForTest(t, m, "open 1")
	if m.dispatch("send-draft "+id) != nil {
		t.Fatal("cross-workspace post")
	}
	cmdForTest(t, m, "1")
	cmdForTest(t, m, "open 1")
	cmdForTest(t, m, "recover "+id)
	if !strings.Contains(m.page, "new message") {
		t.Fatal("missing preview")
	}
	cmdForTest(t, m, "send-draft "+id)
	if m.rows[len(m.rows)-1].body != "new message" {
		t.Fatal("not sent")
	}
	if _, err = s.Load(id); err == nil {
		t.Fatal("accepted draft replayable")
	}
}
func TestXChatWorkUnconfirmedDoesNotRetry(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	m := workFake(t)
	cmdForTest(t, m, "3")
	cmdForTest(t, m, "open reader")
	s, d, err := m.messageDraft("sample", chatReference{})
	if err != nil {
		t.Fatal(err)
	}
	d.State = "unconfirmed"
	if err = s.Save(d); err != nil {
		t.Fatal(err)
	}
	if m.dispatch("send-draft "+d.ID) != nil {
		t.Fatal("unexpected replay")
	}
}
