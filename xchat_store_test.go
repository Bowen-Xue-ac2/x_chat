package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestXChatStore(t *testing.T) {
	data, err := protectedRecord("check-local-privacy")
	if err != nil {
		t.Fatal(xFailure(err))
	}
	if bytes.Contains(data, []byte("check-local-privacy")) || !bytes.HasPrefix(data, []byte(xRecordHeader)) {
		t.Fatal("unprotected")
	}
	reopened, err := xCrypt(data[len(xRecordHeader):], false)
	if err != nil || string(reopened) != "\"check-local-privacy\"" {
		t.Fatal("roundtrip")
	}
	dir := t.TempDir()
	store, err := xOpenStore(Store{Dir: filepath.Join(dir, "tablet")})
	if err != nil {
		t.Fatal(xFailure(err))
	}
	if err = store.save("fixture.json", map[string]int{"a": 5}); err != nil {
		t.Fatal(xFailure(err))
	}
	var val map[string]int
	if err = store.load("fixture.json", &val); err != nil || val["a"] != 5 {
		t.Fatal("bad roundtrip from file")
	}
	payload, err := os.ReadFile(filepath.Join(store.dir, "fixture.json"))
	if err != nil || !bytes.HasPrefix(payload, []byte(xRecordHeader)) {
		t.Fatal("plain payload")
	}
	control := Store{Dir: filepath.Dir(store.dir)}
	lock, err := control.readerLock()
	if err != nil {
		t.Fatal(xFailure(err))
	}
	defer lock.Close()
	other, err := control.readerLock()
	if err == nil {
		other.Close()
		t.Fatal("duplicate reader")
	}
}
