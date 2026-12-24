package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Read exported, ordinary SQLite databases. Never change a WeChat database,
// copy an encrypted file, load a provider, or query another process.
var xSQLite = windows.NewLazySystemDLL("winsqlite3.dll")
var (
	xDBOpen     = xSQLite.NewProc("sqlite3_open_v2")
	xDBClose    = xSQLite.NewProc("sqlite3_close_v2")
	xDBExec     = xSQLite.NewProc("sqlite3_exec")
	xReadOnly   = xSQLite.NewProc("sqlite3_db_readonly")
	xNoPlain    = errors.New("desktop data is not a plain SQLite source")
	xDBSchema   = errors.New("unsupported desktop data schema")
	xDBInUse    = errors.New("desktop data temporarily unavailable")
	xDBLimit    = errors.New("desktop data exceeds current page limit")
	xDBLocation = errors.New("cannot select a single local desktop data folder")
)

func xIsSQLite(path string) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close()
	var header [16]byte
	if _, err = io.ReadFull(f, header[:]); err != nil {
		return false, err
	}
	return string(header[:]) == "SQLite format 3\x00", nil
}

type xSQL uintptr

func xOpenSQL(path string) (xSQL, error) {
	ok, e := xIsSQLite(path)
	if e != nil {
		return 0, e
	}
	if !ok {
		return 0, xNoPlain
	}
	// SQLite can create missing WAL sidecars even with a read-only main file.
	// Refuse an incomplete pair. For a WAL snapshot without sidecars we require
	// a clean standalone export, never force immutable mode on a live database.
	wal, shm := false, false
	for _, suffix := range []string{"-wal", "-shm"} {
		fi, err := os.Lstat(path + suffix)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil || !fi.Mode().IsRegular() || !xPlainPath(path+suffix) {
			return 0, xDBInUse
		}
		if suffix == "-wal" {
			wal = true
		} else {
			shm = true
		}
	}
	if wal != shm {
		return 0, xDBInUse
	}
	if !wal {
		f, e := os.Open(path)
		if e != nil {
			return 0, e
		}
		var mode [2]byte
		_, e = f.ReadAt(mode[:], 18)
		f.Close()
		if e != nil || mode[0] == 2 || mode[1] == 2 {
			return 0, xDBInUse
		}
	}
	for _, fn := range []*windows.LazyProc{xDBOpen, xDBClose, xDBExec, xReadOnly} {
		if e := fn.Find(); e != nil {
			return 0, xDBSchema
		}
	}
	ptr, e := windows.BytePtrFromString(path)
	if e != nil {
		return 0, xDBLocation
	}
	var db xSQL
	const flags = 0x1 | 0x40000 // READONLY | PRIVATECACHE. URI parsing is never requested.
	code, _, _ := xDBOpen.Call(uintptr(unsafe.Pointer(ptr)), uintptr(unsafe.Pointer(&db)), flags, 0)
	runtime.KeepAlive(ptr)
	if code != 0 || db == 0 {
		db.close()
		return 0, xDBInUse
	}
	main, _ := windows.BytePtrFromString("main")
	ro, _, _ := xReadOnly.Call(uintptr(db), uintptr(unsafe.Pointer(main)))
	runtime.KeepAlive(main)
	if ro != 1 {
		db.close()
		return 0, xDBInUse
	}
	err := db.query(context.Background(), "PRAGMA query_only=ON;PRAGMA trusted_schema=OFF;PRAGMA temp_store=MEMORY;BEGIN;", nil)
	if err != nil {
		db.close()
		return 0, err
	}
	return db, nil
}
func (db xSQL) close() {
	if db != 0 {
		xDBClose.Call(uintptr(db))
	}
}

type xRows struct {
	ctx context.Context
	row func([]string) error
	err error
}

var xQueries sync.Map
var xQuerySeq atomic.Uint64
var xCallback = windows.NewCallbackCDecl(xSQLRow)

func xSQLRow(token uintptr, n int32, values, columns **byte) uintptr {
	v, ok := xQueries.Load(token)
	if !ok {
		return 1
	}
	r := v.(*xRows)
	if r.err = r.ctx.Err(); r.err != nil {
		return 1
	}
	if r.row == nil {
		return 0
	}
	if n < 1 || n > 32 || values == nil {
		r.err = xDBSchema
		return 1
	}
	row := make([]string, int(n))
	for i, p := range unsafe.Slice(values, int(n)) {
		if p != nil {
			row[i] = windows.BytePtrToString(p)
		}
	}
	if r.err = r.row(row); r.err != nil {
		return 1
	}
	return 0
}
func (db xSQL) query(ctx context.Context, q string, fn func([]string) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	ptr, err := windows.BytePtrFromString(q)
	if err != nil {
		return xDBSchema
	}
	r := &xRows{ctx: ctx, row: fn}
	id := uintptr(xQuerySeq.Add(1))
	xQueries.Store(id, r)
	defer xQueries.Delete(id)
	code, _, _ := xDBExec.Call(uintptr(db), uintptr(unsafe.Pointer(ptr)), xCallback, id, 0)
	runtime.KeepAlive(ptr)
	if r.err != nil {
		return r.err
	}
	switch code {
	case 0:
		return nil
	case 5, 6, 10, 14:
		return xDBInUse
	default:
		return xDBSchema
	}
}
func xPlainPath(path string) bool {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return false
	}
	attrs, err := windows.GetFileAttributes(p)
	return err == nil && attrs&windows.FILE_ATTRIBUTE_REPARSE_POINT == 0
}

type xDatabaseSet struct {
	root, session, contact    string
	shards                    []string
	plain, other, unavailable int
}

func (s xDatabaseSet) summary() string {
	return fmt.Sprintf("微信本地库 · %d 个消息分库 · %d 个普通 SQLite · %d 个非明文或未知格式 · %d 个不可用", len(s.shards), s.plain, s.other, s.unavailable)
}
func xDBRoot(raw string) (string, error) {
	if raw == "" {
		doc, err := windows.KnownFolderPath(windows.FOLDERID_Documents, 0)
		if err != nil {
			return "", xDBLocation
		}
		home := filepath.Join(doc, "xwechat_files")
		if !xOnDisk(home) || !xPlainPath(home) {
			return "", xDBLocation
		}
		dirs, err := os.ReadDir(home)
		if err != nil {
			return "", xDBLocation
		}
		for _, d := range dirs {
			parent := filepath.Join(home, d.Name())
			if !d.IsDir() || !xPlainPath(parent) {
				continue
			}
			sub := filepath.Join(parent, "db_storage")
			if !xPlainPath(sub) {
				continue
			}
			if raw != "" {
				return "", xDBLocation
			}
			raw = sub
		}
	}
	if raw == "" {
		return "", xDBLocation
	}
	root, e := filepath.Abs(raw)
	if e != nil || !xOnDisk(root) {
		return "", xDBLocation
	}
	for here := root; len(here) > 3; here = filepath.Dir(here) {
		if !xPlainPath(here) {
			return "", xDBLocation
		}
	}
	return root, nil
}
func xOnDisk(path string) bool {
	volume := filepath.VolumeName(path)
	if len(volume) != 2 || !filepath.IsAbs(path) {
		return false
	}
	drive, err := windows.UTF16PtrFromString(volume + "\\")
	return err == nil && windows.GetDriveType(drive) == windows.DRIVE_FIXED
}
func xScanDB(path string) (s xDatabaseSet, err error) {
	s.root, err = xDBRoot(path)
	if err != nil {
		return
	}
	for _, dir := range []string{"session", "message"} {
		if !xPlainPath(filepath.Join(s.root, dir)) {
			return s, xDBLocation
		}
	}
	s.session = filepath.Join(s.root, "session", "session.db")
	var files []string
	files = append(files, s.session)
	if xPlainPath(filepath.Join(s.root, "contact")) {
		file := filepath.Join(s.root, "contact", "contact.db")
		if xPlainPath(file) {
			s.contact = file
			files = append(files, file)
		}
	}
	dir := filepath.Join(s.root, "message")
	list, err := os.ReadDir(dir)
	if err != nil {
		return s, xDBLocation
	}
	for _, item := range list {
		n := strings.TrimSuffix(strings.TrimPrefix(item.Name(), "message_"), ".db")
		if item.IsDir() || n == "" || !strings.HasPrefix(item.Name(), "message_") || !strings.HasSuffix(item.Name(), ".db") || strings.Trim(n, "0123456789") != "" {
			continue
		}
		file := filepath.Join(dir, item.Name())
		s.shards = append(s.shards, file)
		files = append(files, file)
	}
	if len(s.shards) == 0 {
		return s, xDBLocation
	}
	for _, file := range files {
		if !xPlainPath(file) {
			s.unavailable++
			continue
		}
		ok, err := xIsSQLite(file)
		switch {
		case err != nil:
			s.unavailable++
		case ok:
			s.plain++
		default:
			s.other++
		}
	}
	return s, nil
}
