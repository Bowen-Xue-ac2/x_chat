package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

const xRecordHeader = "X_CHAT:DPAPI:2\n"

// Set once by build.ps1. An installed binary and a development build must
// resolve the same user-owned archive regardless of the current directory.
var xPrivateBase string

func xStore() (Store, error) {
	if !filepath.IsAbs(xPrivateBase) || len(filepath.VolumeName(xPrivateBase)) != 2 {
		return Store{}, errors.New("需要本机 x_chat 私有目录")
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return Store{}, errors.New("无法识别 Windows 用户")
	}
	return Store{Dir: filepath.Join(xPrivateBase, user.User.Sid.String(), "desktop")}, nil
}

// Avoid following junctions and links into other directories. Protect each
// record using the current Windows user's DPAPI context.
func xOpenStore(store Store) (nativeStore, error) {
	n := nativeStore{dir: filepath.Join(store.Dir, "native")}
	for _, path := range []string{filepath.Dir(filepath.Dir(store.Dir)), filepath.Dir(store.Dir), store.Dir, n.dir, filepath.Join(n.dir, "batches")} {
		if err := os.MkdirAll(path, 0700); err != nil {
			return n, err
		}
		info, err := os.Lstat(path)
		if err != nil {
			return n, err
		}
		name, err := windows.UTF16PtrFromString(path)
		if err != nil {
			return n, err
		}
		attrs, err := windows.GetFileAttributes(name)
		if err != nil {
			return n, err
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || attrs&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
			return n, errors.New("unexpected private record path")
		}
	}
	return n, nil
}

func xCrypt(data []byte, protect bool) ([]byte, error) {
	if len(data) == 0 || len(data) > 128<<20 {
		return nil, errors.New("invalid private record size")
	}
	in := windows.DataBlob{Size: uint32(len(data)), Data: &data[0]}
	var out windows.DataBlob
	var err error
	if protect {
		err = windows.CryptProtectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	} else {
		err = windows.CryptUnprotectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	}
	runtime.KeepAlive(data)
	if err != nil {
		return nil, errors.New("Windows 无法访问当前用户的 x_chat 私有记录")
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	tmp := unsafe.Slice(out.Data, int(out.Size))
	defer clear(tmp)
	return bytes.Clone(tmp), nil
}
func protectedRecord(value any) ([]byte, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	defer clear(raw)
	sealed, err := xCrypt(raw, true)
	if err != nil {
		return nil, err
	}
	return append([]byte(xRecordHeader), sealed...), nil
}
func readProtectedRecord(path string) ([]byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if !bytes.HasPrefix(data, []byte(xRecordHeader)) {
		return nil, errors.New("unrecognized x_chat private record")
	}
	return xCrypt(data[len(xRecordHeader):], false)
}
