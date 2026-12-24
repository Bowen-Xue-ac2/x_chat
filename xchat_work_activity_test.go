package main

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/Bowen-Xue-ac2/x_work/desk"
	slack "github.com/kevmo314/wechat-cli/internal/xslack"
	"slices"
	"testing"
	"time"
)

func TestXChatWorkSlackWindow(t *testing.T) {
	steps := 0
	get := func(_ context.Context, q slack.Query, fresh bool) (slack.Page, error) {
		steps++
		if q.Channel != "C123" || !fresh {
			t.Fatal("channel")
		}
		switch {
		case q.Kind == "history" && q.Cursor == "":
			return slack.Page{Messages: []slack.Message{{TS: "120.000000"}}, Next: "next"}, nil
		case q.Kind == "history" && q.Cursor == "next":
			return slack.Page{Messages: []slack.Message{{TS: "120.000000"}, {TS: "50.000000", Replies: 2, LatestReply: "115.000000"}}}, nil
		case q.Kind == "thread" && q.TS == "50.000000" && q.Cursor == "":
			return slack.Page{Messages: []slack.Message{{TS: q.TS}, {TS: "107.000000", ThreadTS: q.TS}}, Next: "next"}, nil
		case q.Kind == "thread" && q.TS == "50.000000" && q.Cursor == "next":
			return slack.Page{Messages: []slack.Message{{TS: "115.000000", ThreadTS: q.TS}}}, nil
		}
		return slack.Page{}, errors.New("unexpected cursor")
	}
	found, ok, e := slackWindow(t.Context(), get, "C123", 100)
	if e != nil || !ok || steps != 4 || len(found) != 3 || found[2].ThreadTS != "50.000000" {
		t.Fatalf("pages=%d ok=%t len=%d err=%v", steps, ok, len(found), e)
	}
	_, ok, e = slackWindow(t.Context(), func(context.Context, slack.Query, bool) (slack.Page, error) { return slack.Page{Next: "repeat"}, nil }, "C123", 100)
	if ok || e != nil {
		t.Fatal("repeated cursor")
	}
}
func TestXChatWorkNoticeTargets(t *testing.T) {
	for n := 1; n <= lastWorkspace; n++ {
		m := workFake(t)
		m.selectWS(string(rune('0' + n)))
		cmdForTest(t, m, "open 1")
		if len(m.rows) == 0 {
			t.Fatalf("slot %d", n)
		}
		a := m.activity(m.rows[0], true)
		before := a.Source
		if !m.openActivity(a) {
			t.Fatalf("jump slot %d", n)
		}
		if m.initial != nil {
			m.Update(m.initial())
		}
		if m.peer != before.Peer || m.ws != n || m.focus != before.Item || m.reply.id != "" {
			t.Fatalf("wrong focus slot %d", n)
		}
		_, src, err := m.tag("1")
		if err != nil || src.Key() != before.Key() {
			t.Fatal("todo has a different origin")
		}
		a.Source.Space = "other"
		if m.openActivity(a) {
			t.Fatal("mismatched account accepted")
		}
	}
	if workFake(t).openActivity(desk.Activity{}) {
		t.Fatal("missing")
	}
}
func TestXChatWorkMobileWindow(t *testing.T) {
	d := &deviceRunner{n: 5}
	steps := 0
	d.runTest = func(_ context.Context, args []string) (json.RawMessage, error) {
		if !slices.Contains(args, "--after") || !slices.Contains(args, "--read-only") {
			t.Fatal("unbounded activity read")
		}
		steps++
		if steps == 1 {
			return json.RawMessage(`{"messages":[{"MsgID":"M","ChatJID":"demo@g.us","Timestamp":"2026-01-01T12:00:00Z"}],"page":{"next_cursor":"a"}}`), nil
		}
		if !slices.Contains(args, "a") {
			t.Fatal("missing cursor")
		}
		return json.RawMessage(`{"messages":[{"MsgID":"B","ChatJID":"demo@g.us","Timestamp":"2026-01-01T11:00:00Z"}]}`), nil
	}
	out, ok := whatsappRecent(t.Context(), d, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).Unix())
	if !ok || len(out) != 2 {
		t.Fatal("wa window")
	}
	d = &deviceRunner{n: 4}
	d.runTest = func(_ context.Context, args []string) (json.RawMessage, error) {
		if args[0] == "history" {
			return json.RawMessage(`{"peer":{"id":7},"messages":[{"id":1,"date":123}]}`), nil
		}
		if slices.Contains(args, "--archived") {
			return json.RawMessage(`{"chats":[{"peer":{"id":7,"type":"user"},"last_date":123}]}`), nil
		}
		return json.RawMessage(`{"chats":[{"peer":{"id":8,"type":"user"},"last_date":2}]}`), nil
	}
	out, ok = telegramRecent(t.Context(), d, 100, func(mobileContact) {})
	if !ok || len(out) != 1 || out[0].Peer != "7" {
		t.Fatal("tg archive")
	}
}
