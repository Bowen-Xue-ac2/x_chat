package main

import (
	"context"
	"crypto/md5"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/charmbracelet/x/term"
	"github.com/kevmo314/wechat-cli/internal/native"
)

// WeFlow-style session baseline, one-second overlap and per-peer message keys.
// This adapter projects readable copies in memory only. It never joins a
// desktop archive to an authenticated account based on a display name.
type xBaseline struct {
	stamp        uint32
	unread, head string
}
type xLocalSource struct {
	files    xDatabaseSet
	previous map[string]xBaseline
}

func xTable(peer string) string {
	// Fixed SQLite table naming convention. The digest is not a secret.
	return fmt.Sprintf("Msg_%x", md5.Sum([]byte(peer)))
}
func xSessions(ctx context.Context, path string) (map[string]xBaseline, error) {
	db, err := xOpenSQL(path)
	if err != nil {
		return nil, err
	}
	defer db.close()
	items := map[string]xBaseline{}
	err = db.query(ctx, "SELECT username, last_timestamp, unread_count, substr(summary,1,256) FROM SessionTable WHERE username IS NOT NULL ORDER BY last_timestamp DESC LIMIT 200", func(row []string) error {
		if !xValidPeer(row[0]) {
			return nil
		}
		ts, _ := strconv.ParseUint(row[1], 10, 32)
		items[row[0]] = xBaseline{uint32(ts), row[2], row[3]}
		return nil
	})
	return items, err
}
func xContacts(ctx context.Context, path string) (map[string]native.Contact, error) {
	out := map[string]native.Contact{}
	if path == "" {
		return out, nil
	}
	db, err := xOpenSQL(path)
	if err != nil {
		return nil, err
	}
	defer db.close()
	err = db.query(ctx, "SELECT username, substr(nick_name,1,256),substr(remark,1,256),substr(alias,1,256) FROM contact LIMIT 30000", func(r []string) error {
		if xValidPeer(r[0]) {
			out[r[0]] = native.Contact{Username: r[0], Nickname: r[1], Remark: r[2], Alias: r[3]}
		}
		return nil
	})
	return out, err
}
func xReadThread(ctx context.Context, db xSQL, shard, peer string, prev xBaseline, existed bool, hasNames bool) ([]native.Message, error) {
	typ, join := "''", ""
	if hasNames {
		typ = "n.user_name"
		join = " LEFT JOIN Name2Id AS n ON n.rowid=m.real_sender_id"
	}
	lower := uint32(0)
	limit := 50
	if existed {
		limit = 1001
		if prev.stamp > 0 {
			lower = prev.stamp - 1
		}
	}
	// Table identifiers are generated locally. The only interpolated values
	// other than fixed SQL fragments are bounded unsigned timestamps and limits.
	sql := fmt.Sprintf("SELECT m.local_id, m.server_id, m.local_type, m.create_time, %s, CASE WHEN hex(substr(CAST(m.message_content AS BLOB),1,4))='28B52FFD' THEN '[压缩消息]' ELSE substr(CAST(m.message_content AS TEXT),1,65536) END FROM %s AS m%s WHERE m.create_time >= %d ORDER BY m.create_time DESC, m.sort_seq DESC, m.local_id DESC LIMIT %d", typ, xTable(peer), join, lower, limit)
	var rows []native.Message
	err := db.query(ctx, sql, func(v []string) error {
		ts, e := strconv.ParseUint(v[3], 10, 32)
		if e != nil {
			return xDBSchema
		}
		k, e := strconv.ParseInt(v[2], 10, 64)
		if e != nil {
			return xDBSchema
		}
		id := v[1]
		if id == "0" || id == "" {
			id = "local/" + shard + "/" + v[0]
		}
		body := v[5]
		if !utf8.ValidString(body) {
			body = "[二进制消息]"
		}
		m := native.Message{ID: id, Peer: peer, From: peer, Sender: v[4], Type: int32(k), Text: body, Timestamp: uint32(ts)}
		if strings.HasSuffix(peer, "@chatroom") && m.Sender != "" {
			m.Text = strings.TrimPrefix(m.Text, m.Sender+":\n")
		}
		rows = append(rows, m)
		if existed && len(rows) > 1000 {
			return xDBLimit
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	slices.Reverse(rows)
	return rows, nil
}

func (d *xLocalSource) read(ctx context.Context) (chatSyncResult, error) {
	var out chatSyncResult
	if d.files.other > 0 {
		return out, xNoPlain
	}
	if d.files.unavailable > 0 {
		return out, xDBInUse
	}
	next, err := xSessions(ctx, d.files.session)
	if err != nil {
		return out, err
	}
	changed := map[string]bool{}
	for id, b := range next {
		prev, ok := d.previous[id]
		if ok && prev == b {
			continue
		}
		changed[id] = true
	}
	if len(changed) == 0 && d.previous != nil {
		d.previous = next
		return out, nil
	}
	out.Contacts, err = xContacts(ctx, d.files.contact)
	if err != nil {
		return out, err
	}
	found := 0
	for _, file := range d.files.shards {
		err = func() error {
			db, err := xOpenSQL(file)
			if err != nil {
				return err
			}
			defer db.close()
			tables := map[string]bool{}
			err = db.query(ctx, "SELECT lower(name) FROM sqlite_master WHERE type='table' AND (name LIKE 'Msg_%' OR lower(name)='name2id')", func(v []string) error {
				if len(tables) > 100000 {
					return xDBLimit
				}
				tables[v[0]] = true
				return nil
			})
			if err != nil {
				return err
			}
			for peer := range changed {
				if !tables[strings.ToLower(xTable(peer))] {
					continue
				}
				found++
				prev, ok := d.previous[peer]
				rows, err := xReadThread(ctx, db, filepath.Base(file), peer, prev, ok, tables["name2id"])
				if err != nil {
					return err
				}
				out.Messages = append(out.Messages, rows...)
				if len(out.Messages) > 50000 {
					return xDBLimit
				}
			}
			return nil
		}()
		if err != nil {
			return chatSyncResult{}, err
		}
	}
	if d.previous == nil && len(changed) > 0 && found == 0 {
		return chatSyncResult{}, xDBSchema
	}
	// Move the baseline only after every shard was read successfully.
	d.previous = next
	return out, nil
}
func (d *xLocalSource) fetch(ctx context.Context) xPull {
	result, err := d.read(ctx)
	if err != nil {
		return xPull{err: err, retry: errors.Is(err, xDBInUse)}
	}
	return xPull{pages: []chatSyncResult{result}}
}
func xLocal(ctx context.Context, o xFlags) int {
	root := ""
	if len(o.tail) > 1 {
		fmt.Fprintln(os.Stderr, "只接受一个 db_storage 目录")
		return 2
	}
	if len(o.tail) == 1 {
		root = o.tail[0]
	}
	files, err := xScanDB(root)
	if err != nil {
		return xReport(err)
	}
	fmt.Println(files.summary())
	if o.cmd == "db" {
		if files.other > 0 {
			fmt.Println("原库不能直接读取。日常收发使用 x_chat 的独立微信会话。")
		}
		return 0
	}
	source := &xLocalSource{files: files}
	batch, err := source.read(ctx)
	if err != nil {
		return xReport(err)
	}
	book := xNewBook("", chatSnapshot{Messages: batch.Messages, Contacts: batch.Contacts})
	if !term.IsTerminal(os.Stdin.Fd()) || !term.IsTerminal(os.Stdout.Fd()) {
		fmt.Println(book.summary())
		return 0
	}
	screen := &xScreen{book: book, color: !o.plain, device: "本地 SQLite · 只读"}
	_, err = xLine(screen, source.fetch, nil).launch(ctx)
	if err != nil {
		return xReport(err)
	}
	return 0
}
