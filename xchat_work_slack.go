package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	slack "github.com/kevmo314/wechat-cli/internal/xslack"
	keyring "github.com/zalando/go-keyring"
	"golang.org/x/term"
	"html"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

type workSpace struct {
	Alias string             `json:"alias"`
	Team  string             `json:"team_id"`
	MCP   *slack.MCPMentions `json:"mcp_mentions,omitempty"`
}

func (w workSpace) variable() string { return "X_SLACK_TOKEN_" + strings.ToUpper(w.Alias) }

var workAlias = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_]{0,39}$`)
var workTeam = regexp.MustCompile(`^T[A-Z0-9]{2,31}$`)

func loadWorkSpaces() ([]workSpace, error) {
	data := []byte(os.Getenv("X_SLACK_WORKSPACES"))
	if len(data) == 0 {
		path, err := os.Executable()
		if err != nil {
			return nil, err
		}
		data, err = os.ReadFile(filepath.Join(filepath.Dir(path), "x_slack.workspaces.json"))
		if os.IsNotExist(err) {
			return nil, errors.New("set X_SLACK_WORKSPACES or put x_slack.workspaces.json beside the executable; try --demo offline")
		}
		if err != nil {
			return nil, err
		}
	}
	return parseWorkSpaces(data)
}

func parseWorkSpaces(data []byte) ([]workSpace, error) {
	var items []workSpace
	if err := json.Unmarshal(data, &items); err != nil || len(items) == 0 || len(items) > 2 {
		return nil, errors.New("expected one or two workspaces with alias and team_id")
	}
	aliases, teams := map[string]bool{}, map[string]bool{}
	for _, w := range items {
		alias := strings.ToLower(w.Alias)
		if !workAlias.MatchString(w.Alias) || !workTeam.MatchString(w.Team) {
			return nil, errors.New("invalid workspace alias or team ID")
		}
		if w.MCP != nil && !w.MCP.Valid() {
			return nil, errors.New("mcp_mentions requires a channel ID, sender ID and explicit user IDs")
		}
		if aliases[alias] || teams[w.Team] {
			return nil, errors.New("duplicate workspace alias or team ID")
		}
		aliases[alias], teams[w.Team] = true, true
	}
	return items, nil
}

// Background reads use a separate client so a slow directory request cannot
// mutate the foreground conversation cache or the MCP session during a send.
type workSlack struct {
	workSpace
	api, poll         *slack.Client
	names             map[string]string
	refs              map[string]string
	channels          map[string]slack.Channel
	history           map[string][]slack.Message
	cursors           map[string]string
	seen              map[string]string
	partial, searchOK bool
	self              string
	checked           time.Time
	rotate            int
	hint              string
	demo              bool
	localIndex        string
	dirty             bool
}

func makeSlack(w workSpace, demo, offline bool) *workSlack {
	s := &workSlack{workSpace: w, demo: demo, names: map[string]string{}, refs: map[string]string{}, channels: map[string]slack.Channel{}, history: map[string][]slack.Message{}, cursors: map[string]string{}, seen: map[string]string{}}
	if demo {
		s.api = slack.Demo(w.Team, w.Alias)
		s.poll = s.api
		return s
	}
	secret := strings.TrimSpace(os.Getenv(w.variable()))
	if secret == "" {
		secret, _ = keyring.Get("x_slack", w.Team)
	}
	if strings.TrimSpace(secret) == "" {
		s.hint = "x_chat -w " + w.Alias + " login"
		return s
	}
	if root, e := os.UserCacheDir(); e == nil {
		key := sha256.Sum256([]byte("x_chat/1/" + w.Team + "\x00" + strings.TrimSpace(secret)))
		s.localIndex = filepath.Join(root, "X_work", "chat", fmt.Sprintf("%x.slack", key))
		s.loadIndex()
	}
	if offline {
		if s.self == "" {
			s.hint = "此工作区还没有本机索引"
		}
		return s
	}
	s.api = slack.New(w.Team, strings.TrimSpace(secret), nil)
	s.api.MCP = w.MCP
	s.poll = slack.New(w.Team, strings.TrimSpace(secret), nil)
	return s
}
func workSlackLogin(ctx context.Context, w workSpace) error {
	if !term.IsTerminal(int(os.Stdin.Fd())) || os.Getenv(w.variable()) != "" {
		return errors.New("use a terminal without a workspace token override")
	}
	fmt.Fprintf(os.Stderr, "%s · Slack token (hidden) > ", w.Alias)
	secret, e := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Fprintln(os.Stderr)
	defer clear(secret)
	if e != nil || len(secret) == 0 {
		return errors.New("login canceled")
	}
	token := strings.TrimSpace(string(secret))
	c := slack.New(w.Team, token, nil)
	if e = c.Verify(ctx); e != nil {
		return e
	}
	if keyring.Set("x_slack", w.Team, token) != nil {
		return errors.New("could not save Slack credentials")
	}
	fmt.Println(w.Alias + " · identity verified")
	return nil
}

type slackUpdate struct {
	channels        []slack.Channel
	people          []slack.User
	groups          []slack.Group
	pages           map[string]slack.Page
	infos           map[string]slack.Channel
	self            string
	search, partial bool
	scanned         int
	err             error
}

func slackInbox(ctx context.Context, c *slack.Client, directory bool, ids []string, rotate int, demo bool) slackUpdate {
	p := slackUpdate{pages: map[string]slack.Page{}, infos: map[string]slack.Channel{}}
	scopes, e := c.Permissions(ctx)
	if e != nil {
		p.err = e
		return p
	}
	p.self = c.Self()
	p.search = slices.Contains(scopes, "search:read")
	if directory {
		p.channels, e = c.Joined(ctx)
		if e != nil {
			// Some older workspace tokens only support conversations.list.
			q := slack.Query{Kind: "channels", Types: "public_channel,private_channel,im", Limit: 200}
			page, err := c.Read(ctx, q, true)
			if err != nil {
				p.err = e
				return p
			}
			p.partial = true
			p.channels = []slack.Channel{}
			for _, ch := range page.Channels {
				if ch.Member || ch.Private || strings.HasPrefix(ch.ID, "D") {
					p.channels = append(p.channels, ch)
				}
			}
		}
		p.people, e = c.People(ctx, false)
		if e != nil {
			p.partial = true
		}
		if slices.Contains(scopes, "usergroups:read") {
			p.groups, _ = c.Groups(ctx)
		}
		sort.SliceStable(p.channels, func(i, j int) bool { return p.channels[i].Updated > p.channels[j].Updated })
		available := []string{}
		for _, v := range p.channels {
			available = append(available, v.ID)
		}
		if len(available) > 0 {
			start := rotate % len(available)
			ids = append(ids, available[start:]...)
			ids = append(ids, available[:start]...)
		}
	}
	for _, id := range ids {
		if _, ok := p.infos[id]; ok {
			continue
		}
		if p.scanned >= 4 {
			break
		}
		p.scanned++
		if !demo {
			if info, err := c.Info(ctx, id); err == nil {
				p.infos[id] = info
			} else {
				p.partial = true
				if strings.Contains(err.Error(), "rate limited") {
					break
				}
			}
		} else {
			p.infos[id] = slack.Channel{ID: id}
		}
		page, err := c.Read(ctx, slack.Query{Kind: "history", Channel: id, Limit: 24}, true)
		if err != nil {
			p.partial = true
			if strings.Contains(err.Error(), "rate limited") || ctx.Err() != nil {
				break
			}
			continue
		}
		p.pages[id] = page
	}
	return p
}
func (s *workSlack) marker(id string) string {
	if s.demo || s.self == "" {
		return ""
	}
	dir, e := os.UserCacheDir()
	if e != nil {
		return ""
	}
	return filepath.Join(dir, "X_work", "chat", fmt.Sprintf("%x.seen", sha256.Sum256([]byte(s.Team+"\x00"+s.self+"\x00"+id))))
}
func (s *workSlack) remember(peer, ts string) {
	if ts == "" || s.seen[peer] >= ts {
		return
	}
	s.seen[peer] = ts
	if path := s.marker(peer); path != "" && os.MkdirAll(filepath.Dir(path), 0700) == nil {
		_ = os.WriteFile(path, []byte(ts), 0600)
	}
}
func (s *workSlack) receive(p slackUpdate) {
	if p.err != nil {
		s.hint = p.err.Error()
		return
	}
	s.hint = ""
	if s.self != "" && s.self != p.self {
		s.hint = "identity changed · restart x_chat"
		s.localIndex = ""
		s.names = map[string]string{}
		s.refs = map[string]string{}
		s.history = map[string][]slack.Message{}
		s.channels = map[string]slack.Channel{}
		s.api = nil
		s.poll = nil
		return
	}
	s.self = p.self
	s.dirty = true
	s.searchOK = p.search
	if p.channels != nil {
		s.checked = time.Now()
		s.channels = map[string]slack.Channel{}
		s.refs = map[string]string{}
		for _, ch := range p.channels {
			s.channels[ch.ID] = ch
			if ch.Name != "" {
				s.refs["#"+strings.ToLower(ch.Name)] = ch.ID
			}
			if _, ok := s.seen[ch.ID]; !ok {
				s.seen[ch.ID] = ""
				if path := s.marker(ch.ID); path != "" {
					if data, e := os.ReadFile(path); e == nil && len(data) < 30 {
						s.seen[ch.ID] = string(data)
					}
				}
			}
		}
		for id := range s.history {
			if _, ok := s.channels[id]; !ok {
				delete(s.history, id)
			}
		}
		for _, u := range p.people {
			if u.Deleted {
				continue
			}
			name := u.Name
			if name == "" {
				name = u.Profile.Display
			}
			if name == "" {
				name = u.RealName
			}
			s.names[u.ID] = xClean(name)
			if u.Name != "" {
				s.refs["@"+strings.ToLower(u.Name)] = u.ID
			}
		}
		for _, g := range p.groups {
			key := "@" + strings.ToLower(g.Handle)
			if _, ok := s.refs[key]; !ok {
				s.refs[key] = g.ID
			}
		}
	}
	s.partial = p.partial
	for id, ch := range p.infos {
		old := s.channels[id]
		if ch.Name == "" {
			ch.Name = old.Name
		}
		if ch.User == "" {
			ch.User = old.User
		}
		s.channels[id] = ch
	}
	for id, page := range p.pages {
		s.merge(id, page.Messages)
		if _, ok := s.cursors[id]; !ok {
			s.cursors[id] = page.Next
		}
	}
	s.rotate += max(1, p.scanned-1)
}
func (s *workSlack) merge(peer string, more []slack.Message) {
	s.dirty = true
	latest := map[string]slack.Message{}
	for _, m := range s.history[peer] {
		latest[m.TS] = m
	}
	for _, m := range more {
		if m.TS != "" {
			latest[m.TS] = m
		}
	}
	sorted := make([]slack.Message, 0, len(latest))
	for _, m := range latest {
		sorted = append(sorted, m)
	}
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].TS < sorted[j].TS })
	s.history[peer] = sorted
}
func (s *workSlack) name(id string) string {
	if n := s.names[id]; n != "" {
		return n
	}
	return id
}
func (s *workSlack) label(id string) string {
	ch := s.channels[id]
	if ch.User != "" {
		return "@" + s.name(ch.User)
	}
	if ch.Name != "" {
		return "#" + xClean(ch.Name)
	}
	return id
}
func (s *workSlack) user(m slack.Message) string {
	if m.User == s.self && m.User != "" {
		return "我"
	}
	if n := s.names[m.User]; n != "" {
		return "@" + n
	}
	if m.Username != "" {
		return "@" + xClean(m.Username)
	}
	if m.BotProfile != nil && m.BotProfile.Name != "" {
		return "@" + xClean(m.BotProfile.Name)
	}
	if m.User != "" {
		return "@" + m.User
	}
	return m.Bot
}

var workMention = regexp.MustCompile(`<@([UW][A-Z0-9]+)>`)

func (s *workSlack) text(m slack.Message) string {
	v := workMention.ReplaceAllStringFunc(m.Text, func(raw string) string { return "@" + s.name(raw[2:len(raw)-1]) })
	v = html.UnescapeString(v)
	if v == "" && len(m.Blocks) > 0 {
		v = "[Slack 卡片]"
	}
	for _, r := range m.Reactions {
		v += fmt.Sprintf(" :%s:×%d", r.Name, r.Count)
	}
	if m.Replies > 0 {
		v += fmt.Sprintf("  ↳ %d", m.Replies)
	}
	return xClean(v)
}
func (s *workSlack) unread(id string) int {
	ch := s.channels[id]
	cutoff := max(s.seen[id], ch.LastRead)
	list := s.history[id]
	if len(list) == 0 || cutoff == "" {
		return ch.Unread
	}
	n := 0
	for _, v := range list {
		if v.TS > cutoff && v.User != s.self {
			n++
		}
	}
	if cutoff == ch.LastRead {
		return max(n, ch.Unread)
	}
	return n
}
func workUnix(ts string) int64 {
	v, _, _ := strings.Cut(ts, ".")
	n, _ := strconv.ParseInt(v, 10, 64)
	return n
}
func (s *workSlack) ids() []string {
	var ids []string
	for id := range s.channels {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool {
		a, b := s.history[ids[i]], s.history[ids[j]]
		if len(a) == 0 && len(b) == 0 {
			return s.label(ids[i]) < s.label(ids[j])
		}
		if len(a) == 0 || len(b) == 0 {
			return len(a) > 0
		}
		return a[len(a)-1].TS > b[len(b)-1].TS
	})
	return ids
}
