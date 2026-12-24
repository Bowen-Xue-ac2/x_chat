package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	slack "github.com/kevmo314/wechat-cli/internal/xslack"
)

// Recent messages power local search and cold starts. Bind the snapshot to
// the current workspace and credential. Never serialize a client or token.
type workIndex struct {
	Team, Self  string
	Updated     time.Time
	Names, Refs map[string]string
	Channels    map[string]slack.Channel
	History     map[string][]slack.Message
}

func (s *workSlack) loadIndex() {
	if s.localIndex == "" || s.demo {
		return
	}
	info, err := os.Lstat(s.localIndex)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 12<<20 {
		return
	}
	raw, err := readProtectedRecord(s.localIndex)
	if err != nil {
		return
	}
	defer clear(raw)
	var v workIndex
	if json.Unmarshal(raw, &v) != nil || v.Team != s.Team || v.Self == "" || v.Names == nil || v.Refs == nil || v.Channels == nil || v.History == nil || time.Since(v.Updated) > 72*time.Hour {
		return
	}
	s.self, s.names, s.refs, s.channels, s.history = v.Self, v.Names, v.Refs, v.Channels, v.History
	for id := range s.channels {
		if data, e := os.ReadFile(s.marker(id)); e == nil && len(data) < 30 {
			s.seen[id] = string(data)
		}
	}
}
func (s *workSlack) saveIndex() error {
	if !s.dirty || s.demo || s.self == "" || s.localIndex == "" {
		return nil
	}
	v := workIndex{Team: s.Team, Self: s.self, Updated: time.Now(), Names: s.names, Refs: s.refs, Channels: s.channels, History: map[string][]slack.Message{}}
	remaining := 4000
	for _, id := range s.ids() {
		list := s.history[id]
		n := min(remaining, 160, len(list))
		if n == 0 {
			continue
		}
		v.History[id] = list[len(list)-n:]
		remaining -= n
	}
	buf, err := protectedRecord(v)
	if err != nil {
		return err
	}
	if len(buf) > 12<<20 {
		return os.ErrInvalid
	}
	dir := filepath.Dir(s.localIndex)
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".snapshot-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(buf)
	closed := tmp.Close()
	if err != nil {
		return err
	}
	if closed != nil {
		return closed
	}
	if err = os.Rename(tmp.Name(), s.localIndex); err != nil {
		return err
	}
	s.dirty = false
	return nil
}
