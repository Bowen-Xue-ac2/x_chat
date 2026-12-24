package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
)

// Directory lookup is explicit. A normal cross-space search never forwards
// the search term or imports system contacts into either service.
func (d *deviceRunner) contacts(ctx context.Context, q string) (map[string]mobileContact, error) {
	if _, err := d.verify(ctx); err != nil {
		return nil, err
	}
	hits := map[string]mobileContact{}
	if d.n == telegramSlot {
		raw, err := d.run(ctx, "contacts", "list")
		if err != nil {
			return nil, err
		}
		var data struct{ Peers []tgPeer }
		if json.Unmarshal(raw, &data) != nil {
			return nil, errors.New("Telegram 联系人格式不符")
		}
		words := xTokens(q)
		for _, p := range data.Peers {
			if p.Type != "user" || p.ID <= 0 {
				continue
			}
			id := fmt.Sprint(p.ID)
			name := cmp.Or(xClean(p.Name), p.label())
			handle := ""
			if p.Username != "" {
				handle = "@" + xClean(p.Username)
			}
			if !xContains(name+" "+handle+" "+id, words) {
				continue
			}
			hits[id] = mobileContact{ID: id, Name: name, Handle: handle, Kind: "user"}
		}
		return hits, nil
	}
	// wacli requires a non-empty argument and matches the full JID. All
	// WhatsApp contact IDs contain an @, including linked identities.
	raw, err := d.run(ctx, "--read-only", "contacts", "search", "--limit", "5000", "--", cmp.Or(q, "@"))
	if err != nil {
		return nil, err
	}
	var data []struct {
		JID, Name, Alias string
		SystemName       string `json:"system_name"`
	}
	if json.Unmarshal(raw, &data) != nil {
		return nil, errors.New("WhatsApp 联系人格式不符")
	}
	for _, p := range data {
		number, domain, ok := strings.Cut(p.JID, "@")
		if !ok || number == "" || strings.Trim(number, "0123456789") != "" || (domain != "s.whatsapp.net" && domain != "lid") {
			continue
		}
		name := cmp.Or(xClean(p.Alias), xClean(p.Name), xClean(p.SystemName), p.JID)
		hits[p.JID] = mobileContact{ID: p.JID, Name: name, Kind: "dm"}
	}
	return hits, nil
}

func (m *workChat) browseMobileContacts(q string) tea.Cmd {
	n := m.ws
	s := m.mobile[n]
	m.navigate(n, "contacts", q)
	if m.demo || m.offline || s == nil || s.device == nil {
		return nil
	}
	d := s.device
	return m.action(func(ctx context.Context) (func(), error) {
		hits, err := d.contacts(ctx, q)
		if err != nil {
			return nil, err
		}
		return func() {
			if m.ws != n || m.view != "contacts" || m.query != q {
				return
			}
			s.contacts = hits
			m.rebuild()
			m.notice = fmt.Sprintf("通讯录 · %d · open N 进入私聊", len(m.rows))
		}, nil
	})
}
