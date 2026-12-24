package main

import (
	"errors"
	"maps"
	"os"
	"strings"

	"github.com/kevmo314/wechat-cli/internal/native"
)

// Each read marker is scoped to an account and conversation. No message text
// is copied into the UI state. The journal remains the authoritative history.
type xAnchor struct {
	ID        string
	Timestamp uint32
}
type xInbox struct {
	Owner   string
	Read    map[string]xAnchor
	Archive map[string]bool
}

func xAutoArchive(id string) bool {
	id = strings.ToLower(id)
	if strings.HasPrefix(id, "gh_") {
		return true
	}
	// Match service IDs, never a person's display name or what they shared.
	switch id {
	case "weixin", "weixinteam", "weixinreminder", "brandservicesessionholder", "brandsessionholder", "notifymessage", "notification_messages", "newsapp", "mphelper", "fmessage", "qqmail", "tmessage", "qmessage", "medianote", "feedsapp", "mpnews", "appbrandcustomerservicemsg", "opencustomerservicemsg":
		return true
	}
	return false
}
func (b *xBook) archived(peer string) bool {
	if value, ok := b.inbox.Archive[peer]; ok {
		return value
	}
	return peer != b.owner && xAutoArchive(peer)
}
func (b *xBook) setArchived(peer string, v bool) error {
	if peer == "" {
		return errors.New("no selected conversation")
	}
	prior, had := b.inbox.Archive[peer]
	wasDirty := b.dirty
	if v == xAutoArchive(peer) {
		delete(b.inbox.Archive, peer)
	} else {
		b.inbox.Archive[peer] = v
	}
	b.dirty = true
	if err := b.flush(); err != nil {
		if had {
			b.inbox.Archive[peer] = prior
		} else {
			delete(b.inbox.Archive, peer)
		}
		b.dirty = wasDirty
		return err
	}
	return nil
}
func xInboxMessage(m native.Message) bool {
	return visibleChatMessage(m) && !m.Deleted && !m.Outgoing && m.Type != 10000 && m.Type != 10002
}
func (b *xBook) seed(legacy map[string]int) {
	b.inbox = xInbox{Owner: b.owner, Read: map[string]xAnchor{}, Archive: map[string]bool{}}
	for id, t := range b.threads {
		// On upgrade, carry over the old full-screen unread counts. Do not label
		// every old message as newly received if no earlier state exists.
		skip := max(0, legacy[id])
		for i := len(t.list) - 1; i >= 0; i-- {
			v := t.list[i]
			if !xInboxMessage(v) {
				continue
			}
			if skip > 0 {
				skip--
				continue
			}
			b.inbox.Read[id] = xAnchor{v.ID, v.Timestamp}
			break
		}
		b.recount(id)
	}
	b.dirty = true
}
func (b *xBook) recount(id string) {
	t := b.threads[id]
	if t == nil {
		return
	}
	marker, exists := b.inbox.Read[id]
	idx, found := t.index[marker.ID]
	t.unread = 0
	for i := len(t.list) - 1; i >= 0; i-- {
		if found && i <= idx {
			break
		}
		v := t.list[i]
		if exists && !found && v.Timestamp <= marker.Timestamp {
			continue
		}
		if xInboxMessage(v) {
			t.unread++
		}
	}
}
func (b *xBook) markSeen(id string) {
	t := b.threads[id]
	if t == nil {
		return
	}
	for i := len(t.list) - 1; i >= 0; i-- {
		v := t.list[i]
		if !xInboxMessage(v) {
			continue
		}
		latest := xAnchor{v.ID, v.Timestamp}
		if b.inbox.Read[id] != latest {
			b.inbox.Read[id] = latest
			b.dirty = true
		}
		break
	}
	t.unread = 0
}
func (b *xBook) flush() error {
	if !b.dirty || b.writeInbox == nil {
		return nil
	}
	if err := b.writeInbox(b.inbox); err != nil {
		return err
	}
	b.dirty = false
	return nil
}
func (b *xBook) restore(store nativeStore, writable bool) error {
	var state xInbox
	err := store.load("inbox.json", &state)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err == nil && state.Owner == b.owner {
		if state.Read == nil || state.Archive == nil {
			return errors.New("invalid private inbox record")
		}
		b.inbox = state
		for id := range b.threads {
			b.recount(id)
		}
		b.dirty = false
	} else {
		var old chatDraftState
		if store.load("drafts.json", &old) == nil && old.Owner == b.owner {
			b.seed(old.Unread)
		}
	}
	if writable {
		before := maps.Clone(b.inbox.Archive)
		base := maps.Clone(b.inbox.Read)
		b.writeInbox = func(i xInbox) error {
			guard := wxGuard(store, "inbox")
			defer guard.Close()
			if err := guard.Lock(); err != nil {
				return err
			}
			var latest xInbox
			err := store.load("inbox.json", &latest)
			if err != nil && !os.IsNotExist(err) {
				return err
			}
			if err == nil && latest.Owner == i.Owner {
				if latest.Read == nil || latest.Archive == nil {
					return errors.New("invalid private inbox record")
				}
				// Merge just this window's changes. A stale window must not
				// roll back another window's read or archive decisions.
				for id, mark := range i.Read {
					if mark != base[id] && mark.Timestamp >= latest.Read[id].Timestamp {
						if mark.Timestamp == latest.Read[id].Timestamp {
							if t := b.threads[id]; t != nil {
								old, ok := t.index[latest.Read[id].ID]
								cur, exists := t.index[mark.ID]
								if ok && (!exists || cur < old) {
									continue
								}
							}
						}
						latest.Read[id] = mark
					}
				}
				for id := range before {
					if _, ok := i.Archive[id]; !ok {
						delete(latest.Archive, id)
					}
				}
				for id, v := range i.Archive {
					if old, ok := before[id]; !ok || old != v {
						latest.Archive[id] = v
					}
				}
				i = latest
			}
			if err := store.save("inbox.json", i); err != nil {
				return err
			}
			before = maps.Clone(i.Archive)
			base = maps.Clone(i.Read)
			b.inbox = i
			return nil
		}
		return b.flush()
	}
	return nil
}
func (b *xBook) unreadCount() (chats, messages int) {
	for id, t := range b.threads {
		if t.unread > 0 && !b.archived(id) {
			chats++
			messages += t.unread
		}
	}
	return
}
func (b *xBook) archiveCount() int {
	count := 0
	for id, t := range b.threads {
		if t.visible > 0 && b.archived(id) {
			count++
		}
	}
	return count
}
