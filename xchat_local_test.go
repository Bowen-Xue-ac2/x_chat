package main

import (
	"context"
	"errors"
	"golang.org/x/sys/windows"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"unsafe"
)

func xFakeSQLite(t *testing.T, file, sql string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		t.Fatal(err)
	}
	p, e := windows.BytePtrFromString(file)
	if e != nil {
		t.Fatal(e)
	}
	var h xSQL
	ret, _, _ := xDBOpen.Call(uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&h)), 6, 0)
	runtime.KeepAlive(p)
	if ret != 0 {
		t.Fatal("failed to create test fixture")
	}
	defer h.close()
	if err := h.query(context.Background(), sql, nil); err != nil {
		t.Fatal(err)
	}
}
func TestXChatLocalDBReadOnlyIncremental(t *testing.T) {
	ctx := context.Background()
	root := filepath.Join(t.TempDir(), "微信 db_storage")
	sp := filepath.Join(root, "session", "session.db")
	cp := filepath.Join(root, "contact", "contact.db")
	mp := filepath.Join(root, "message", "message_0.db")
	table := xTable("room@chatroom")
	xFakeSQLite(t, sp, "CREATE TABLE SessionTable(username TEXT, last_timestamp INTEGER, unread_count INTEGER, summary TEXT); INSERT INTO SessionTable VALUES('room@chatroom',101,1,'one');")
	xFakeSQLite(t, cp, "CREATE TABLE contact(username TEXT,nick_name TEXT,remark TEXT,alias TEXT); INSERT INTO contact VALUES('aa','甲','test','alice');")
	xFakeSQLite(t, mp, "CREATE TABLE Name2Id(user_name TEXT);INSERT INTO Name2Id VALUES('aa');CREATE TABLE "+table+"(local_id INTEGER,server_id INTEGER,local_type INTEGER,create_time INTEGER,sort_seq INTEGER,real_sender_id INTEGER,message_content TEXT); INSERT INTO "+table+" VALUES(1,6789000011112222333,1,101,2,1,'aa:'||char(10)||'你好');")
	files, err := xScanDB(root)
	if err != nil || files.plain != 3 || files.other != 0 || len(files.shards) != 1 {
		t.Fatal("invalid inventory", err)
	}
	d := xLocalSource{files: files}
	first, e := d.read(ctx)
	if e != nil || len(first.Messages) != 1 || first.Messages[0].ID != "6789000011112222333" || first.Messages[0].Text != "你好" || first.Messages[0].Sender != "aa" || first.Contacts["aa"].Nickname != "甲" {
		t.Fatal("invalid initial read", e)
	}
	book := xNewBook("", chatSnapshot{Messages: first.Messages, Contacts: first.Contacts})
	if len(d.fetch(ctx).pages[0].Messages) != 0 {
		t.Fatal("unchanged baseline")
	}
	db, e := xOpenSQL(sp)
	if e != nil {
		t.Fatal(e)
	}
	if db.query(ctx, "UPDATE SessionTable SET last_timestamp=0", nil) == nil {
		t.Fatal("write succeeded")
	}
	db.close()
	xFakeSQLite(t, mp, "INSERT INTO "+table+" VALUES(2,6789000011112222334,1,101,3,1,'second');")
	xFakeSQLite(t, sp, "UPDATE SessionTable SET unread_count=2,summary='second';")
	// A missing shard must leave the old baseline intact.
	d.files.shards = append(d.files.shards, filepath.Join(root, "message", "message_404.db"))
	if _, e = d.read(ctx); e == nil || d.previous["room@chatroom"].unread != "1" {
		t.Fatal("uncommitted baseline advanced")
	}
	d.files = files
	next, e := d.read(ctx)
	if e != nil {
		t.Fatal(e)
	}
	got := book.ingest(next, true, "")
	if len(got) != 1 || got[0].Text != "second" {
		t.Fatal("same-second dedup")
	}
	if len(book.ingest(next, true, "")) != 0 {
		t.Fatal("duplicate on replay")
	}
}
func TestXChatDBProtectedAndNoNetworkPaths(t *testing.T) {
	root := t.TempDir()
	for _, sub := range []string{"session/session.db", "message/message_0.db"} {
		p := filepath.Join(root, sub)
		if e := os.MkdirAll(filepath.Dir(p), 0700); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(p, []byte("unknown-file-format-do-not-change"), 0600); e != nil {
			t.Fatal(e)
		}
	}
	info, err := xScanDB(root)
	if err != nil || info.other != 2 || info.plain != 0 {
		t.Fatal("unknown source detection")
	}
	source := xLocalSource{files: info}
	if _, e := source.read(context.Background()); !errors.Is(e, xNoPlain) {
		t.Fatal("unreadable source was opened")
	}
	if xOnDisk("\\\\example.invalid\\share\\db_storage") {
		t.Fatal("network path accepted")
	}
}
