package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestXChatWorkReplyPreview(t *testing.T) {
	for slot, recipient := range []string{"#general", "#general", "reader", "ari", "fran"} {
		m := workFake(t)
		cmdForTest(t, m, fmt.Sprint(slot+1))
		cmdForTest(t, m, "open "+recipient)
		before := len(m.rows)
		if before == 0 {
			t.Fatalf("empty conversation %d", slot+1)
		}
		for _, line := range []string{"reply 1 draft --dry-run", "reply 1 draft --dry-run --apply", "reply 1 --dry-run", "reply 1 draft --apply --dry-run"} {
			cmdForTest(t, m, line)
			if len(m.rows) != before || m.reply.id != "" || m.thread != "" {
				t.Fatalf("slot %d persisted preview %s", slot+1, line)
			}
		}
		cmdForTest(t, m, "reply 1")
		cmdForTest(t, m, "preview --dry-run")
		if m.reply.id != "" || !strings.Contains(m.notice, "未发送") {
			t.Fatal("pending reply survived preview")
		}
		cmdForTest(t, m, "normal")
		if len(m.rows) != before+1 || m.rows[before].body != "normal" || m.thread != "" || m.rows[before].root != "" && m.rows[before].root != m.rows[before].id {
			t.Fatalf("stale reply target in workspace %d", slot+1)
		}
	}
}

func TestXChatWorkMetaAIInboundOnly(t *testing.T) {
	const peer = "assistant@bot"
	raw := []byte(`{"messages":[
		{"ChatJID":"assistant@bot","ChatName":"Meta AI","MsgID":"1","FromMe":true,"Text":"my task"},
		{"ChatJID":"assistant@bot","ChatName":"Meta AI","MsgID":"2","Text":"automated reply"},
		{"ChatJID":"other@bot","ChatName":"Another bot","MsgID":"3","Text":"other reply"},
		{"ChatJID":"chat@g.us","ChatName":"Meta AI","MsgID":"4","Text":"group reply"}
	],"page":{"next_cursor":"next"}}`)
	list, cursor, err := parseMobileHistory(whatsappSlot, "", raw)
	if err != nil || cursor != "next" || len(list) != 3 || !list[0].Mine || list[1].ID != "3" || list[2].ID != "4" {
		t.Fatalf("unexpected history: %v %s %v", list, cursor, err)
	}
	m := workFake(t)
	m.ws, m.peer, m.view = whatsappSlot, peer, "topic"
	s := m.mobile[whatsappSlot]
	s.Rooms = map[string]mobileContact{peer: {ID: peer, Name: "Meta AI", Last: 100, Unread: 7, Preview: "old reply"}}
	s.Messages = map[string][]mobileMessage{peer: {{ID: "1", Peer: peer, Stamp: 10, Text: "my task", Mine: true}, {ID: "2", Peer: peer, Stamp: 100, Text: "old reply"}}}
	s.merge([]mobileMessage{{ID: "3", Peer: peer, Stamp: 101, Text: "new reply"}})
	if len(s.Messages[peer]) != 2 || s.Messages[peer][1].ID != "2" {
		t.Fatal("changed existing history or stored incoming reply")
	}
	if len(s.listing(whatsappSlot, "unread", "")) != 0 || len(s.listing(whatsappSlot, "all", "old reply")) != 0 {
		t.Fatal("reply leaked into unread or search")
	}
	rows := s.listing(whatsappSlot, "ls", "")
	if len(rows) != 1 || rows[0].when != 10 || rows[0].unread != 0 || rows[0].body != "my task" {
		t.Fatal("preview or sort order changed")
	}
	m.rebuild()
	if len(m.rows) != 1 || m.rows[0].body != "my task" {
		t.Fatal("received a reply")
	}
	cmdForTest(t, m, "another task")
	if len(m.rows) != 2 || !m.rows[1].outgoing || m.rows[1].body != "another task" {
		t.Fatal("blocked demo send")
	}
}

func TestXChatWorkMobile(t *testing.T) {
	m := workFake(t)
	for n := 4; n <= 5; n++ {
		cmdForTest(t, m, fmt.Sprint(n))
		cmdForTest(t, m, "ls")
		cmdForTest(t, m, "open 1")
		if m.ws != n || m.peer == "" || len(m.rows) != 1 {
			t.Fatal("wrong target", n)
		}
		cmdForTest(t, m, "reply 1")
		cmdForTest(t, m, "你好")
		if m.reply.id != "" || m.rows[1].root != "49" {
			t.Fatal("quote")
		}
		cmdForTest(t, m, "hello")
		if m.rows[len(m.rows)-1].root != "" {
			t.Fatal("stale quote")
		}
		cmdForTest(t, m, "thread 1")
		if len(m.rows) != 2 {
			t.Fatalf("slot %d thread %s, rows %#v", n, m.thread, m.rows)
		}
		cmdForTest(t, m, "back")
		cmdForTest(t, m, "todo 1")
		cmdForTest(t, m, "react 1 👍")
		cmdForTest(t, m, "reply 1")
		cmdForTest(t, m, "home")
		if m.reply.id != "" {
			t.Fatal("reply target after switch")
		}
		cmdForTest(t, m, "dm")
		if m.ws != 0 {
			t.Fatal("workspace gate")
		}
	}
	if len(m.rail.State.Items) != 4 {
		t.Fatal("source dedup")
	}
	cmdForTest(t, m, "search Welcome")
	if len(m.rows) < 5 {
		t.Fatal("search")
	}
	m.View()
}
func TestXChatWorkMobileContacts(t *testing.T) {
	for _, slot := range []int{telegramSlot, whatsappSlot} {
		m := workFake(t)
		cmdForTest(t, m, fmt.Sprint(slot))
		s := m.mobile[slot]
		d := &deviceRunner{n: slot, binding: deviceBinding{Slot: slot, Match: deviceMatch(slot, "+12025550101")}}
		s.device = d
		calls := 0
		d.runTest = func(_ context.Context, a []string) (json.RawMessage, error) {
			calls++
			switch strings.Join(a, " ") {
			case "whoami":
				return json.RawMessage(`{"id":8,"phone":"+12025550101"}`), nil
			case "--read-only auth status":
				return json.RawMessage(`{"authenticated":true,"linked_jid":"12025550101:1@s.whatsapp.net"}`), nil
			case "contacts list":
				return json.RawMessage(`{"peers":[{"id":12,"type":"user","name":"Alex","username":"alex"},{"id":19,"type":"user","name":"Alex"},{"id":23,"type":"channel","name":"Alex"},{"id":16,"type":"user","name":"Pat"}]}`), nil
			case "--read-only contacts search --limit 5000 -- alex":
				return json.RawMessage(`[{"jid":"12@s.whatsapp.net","alias":"Alex"},{"jid":"19@lid","name":"Alex"},{"jid":"42@g.us","name":"Alex"},{"jid":"@lid","name":"Alex"}]`), nil
			case "history id:12 --limit 100", "--read-only messages list --limit 100 --chat 12@s.whatsapp.net":
				return json.RawMessage(`{"messages":[]}`), nil
			default:
				t.Fatal("unexpected command", a)
				return nil, errors.New("unexpected")
			}
		}
		m.demo = false
		m.offline = true
		cmdForTest(t, m, "contacts alex")
		if calls != 0 {
			t.Fatal("offline lookup touched device")
		}
		m.offline = false
		cmdForTest(t, m, "contacts alex")
		if len(m.rows) != 2 || len(s.Rooms) != 1 || calls != 2 {
			t.Fatalf("unexpected contact hits in slot %d", slot)
		}
		target := m.rows[0].peer
		cmdForTest(t, m, "open 1")
		m.demo = true
		if m.view != "topic" || m.peer != target || s.Rooms[target].Name != "Alex" || len(s.Rooms) != 2 || s.contacts != nil || calls != 4 {
			t.Fatal("did not isolate selected contact", slot)
		}
	}
}

func TestXChatWorkContactDirectoryAndDeliveryHeader(t *testing.T) {
	d := &deviceRunner{n: whatsappSlot, binding: deviceBinding{Slot: whatsappSlot, Match: deviceMatch(whatsappSlot, "+12025550101")}}
	d.runTest = func(_ context.Context, args []string) (json.RawMessage, error) {
		switch strings.Join(args, " ") {
		case "--read-only auth status":
			return json.RawMessage(`{"authenticated":true,"linked_jid":"12025550101:1@s.whatsapp.net"}`), nil
		case "--read-only contacts search --limit 5000 -- @":
			return json.RawMessage(`[{"jid":"19@lid","name":"Alex"}]`), nil
		default:
			t.Fatalf("unexpected directory query %q", args)
			return nil, errors.New("unexpected")
		}
	}
	rows, err := d.contacts(context.Background(), "")
	if err != nil || len(rows) != 1 {
		t.Fatal("directory", err)
	}
	m := workFake(t)
	cmdForTest(t, m, "5")
	cmdForTest(t, m, "open 1")
	m.status[5] = "partial"
	header := strings.Split(m.View().Content, "\n")[1]
	if !strings.Contains(header, "Fran") || !strings.Contains(header, "partial") {
		t.Fatalf("hidden recipient %q", header)
	}
}

func TestXChatWorkMobileWire(t *testing.T) {
	raw := []byte(`{"chats":[{"peer":{"id":42,"type":"user","username":"alex"},"unread":2,"last_date":12345}]}`)
	rooms, e := parseChats(4, raw)
	if e != nil || len(rooms) != 1 || rooms[0].ID != "42" {
		t.Fatal(e)
	}
	tg := []byte(`{"peer":{"id":42},"messages":[{"id":11,"date":12345,"text":"ok","reply_to":9,"from":{"username":"ari"}}]}`)
	msgs, _, e := parseMobileHistory(4, "42", tg)
	if e != nil || len(msgs) != 1 || msgs[0].Reply != "9" || msgs[0].From != "@ari" {
		t.Fatal("tg format", e)
	}
	if _, _, e := parseMobileHistory(4, "43", tg); e == nil {
		t.Fatal("unexpected channel")
	}
	wa := []byte(`{"messages":[{"MsgID":"M","ChatJID":"mock@g.us","SenderName":"Ari","Text":"check","Timestamp":"2025-06-06T06:00:00Z","quoted_msg_id":"OLD"}],"page":{"next_cursor":"more"}}`)
	msgs, page, e := parseMobileHistory(5, "mock@g.us", wa)
	if e != nil || page != "more" || msgs[0].Reply != "OLD" {
		t.Fatal("wa format", e)
	}
	if _, e := devicePayload([]byte(`{"success":false,"data":{}}`)); e == nil {
		t.Fatal("negative response")
	}
}
func TestXChatWorkMobileSendReceipt(t *testing.T) {
	for _, slot := range []int{4, 5} {
		phone := "+12025550101"
		d := &deviceRunner{n: slot, binding: deviceBinding{Slot: slot, Match: deviceMatch(slot, phone)}}
		sends := 0
		d.runTest = func(_ context.Context, args []string) (json.RawMessage, error) {
			if args[0] == "whoami" {
				return json.RawMessage(`{"id":8,"phone":"+12025550101"}`), nil
			}
			if args[0] == "--read-only" {
				return json.RawMessage(`{"authenticated":true,"linked_jid":"12025550101:1@s.whatsapp.net"}`), nil
			}
			sends++
			if sends > 1 {
				return nil, errors.New("unknown outcome")
			}
			if slot == 4 {
				if !slices.Equal(args, []string{"reply", "--", "id:42", "8", "--demo test"}) {
					t.Fatal("tg dispatch")
				}
				return json.RawMessage(`{"message_id":9}`), nil
			}
			if !strings.Contains(strings.Join(args, " "), "--reply-to 8") {
				t.Fatal("wa dispatch")
			}
			return json.RawMessage(`{"sent":true,"id":"9"}`), nil
		}
		ctx := context.Background()
		if v, e := d.post(ctx, "42", "8", "--demo test"); e != nil || v.ID != "9" {
			t.Fatal(e)
		}
		if _, e := d.post(ctx, "42", "8", "test"); e == nil || sends != 2 {
			t.Fatal("unconfirmed send retried")
		}
		d.binding.Match = deviceMatch(slot, "+12025550102")
		if _, e := d.post(ctx, "42", "8", "test"); e == nil || sends != 2 {
			t.Fatal("wrong account")
		}
	}
}
