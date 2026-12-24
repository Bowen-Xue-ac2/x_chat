package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/kevmo314/wechat-cli/internal/xslack"
)

type Workspace struct {
	Alias string           `json:"alias"`
	Team  string           `json:"team_id"`
	MCP   *api.MCPMentions `json:"mcp_mentions,omitempty"`
}

func (w Workspace) variable() string { return "X_SLACK_TOKEN_" + strings.ToUpper(w.Alias) }

var validAlias = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_]{0,39}$`)
var validTeam = regexp.MustCompile(`^T[A-Z0-9]{2,31}$`)

func loadWorkspaces() ([]Workspace, error) {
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
	return parseWorkspaces(data)
}

func parseWorkspaces(data []byte) ([]Workspace, error) {
	var items []Workspace
	if err := json.Unmarshal(data, &items); err != nil || len(items) == 0 {
		return nil, errors.New("expected a JSON array of workspaces with alias and team_id")
	}
	aliases, teams := map[string]bool{}, map[string]bool{}
	for _, w := range items {
		alias := strings.ToLower(w.Alias)
		if !validAlias.MatchString(w.Alias) || !validTeam.MatchString(w.Team) {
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

type session struct {
	Workspace
	client   *api.Client
	channels map[string]string
	last     *api.Query
	next     string
	previous *api.Query
	listing  *api.Query
	page     api.Page
	people   []api.User
	custom   []string
}

func (a *App) configure(demo bool, alias string) error {
	if a.loop && demo != a.demo {
		return errors.New("restart x_slack to change demo mode")
	}
	if a.active == nil || a.demo != demo {
		var workspaces []Workspace
		if demo {
			workspaces = []Workspace{{Alias: "blue", Team: "T01"}, {Alias: "green", Team: "T02"}}
		} else {
			var err error
			workspaces, err = a.Workspaces()
			if err != nil {
				return err
			}
		}
		if len(workspaces) == 0 {
			return errors.New("no workspaces configured")
		}
		a.sessions = nil
		for _, w := range workspaces {
			a.sessions = append(a.sessions, &session{Workspace: w, channels: map[string]string{}})
		}
		a.active = a.sessions[0]
		a.explicit = len(a.sessions) == 1
		a.demo = demo
	}
	if alias != "" {
		return a.choose(alias)
	}
	return nil
}

func (a *App) lookup(alias string) (*session, error) {
	for i, s := range a.sessions {
		if alias == strconv.Itoa(i+1) || strings.EqualFold(alias, s.Alias) || strings.EqualFold(alias, s.Team) {
			return s, nil
		}
	}
	return nil, errors.New("unknown workspace; run workspaces for numbers and aliases")
}
func (a *App) choose(alias string) error {
	s, err := a.lookup(alias)
	if err != nil {
		return err
	}
	a.active = s
	a.explicit = true
	return nil
}

func (a *App) service() (*api.Client, error) {
	s := a.active
	if s.client != nil {
		return s.client, nil
	}
	if a.demo {
		s.client = api.Demo(s.Team, s.Alias)
		return s.client, nil
	}
	secret, err := a.Credentials.Token(s.Team, s.variable())
	if err != nil {
		return nil, fmt.Errorf("%s: %w", s.Alias, err)
	}
	s.client = api.New(s.Team, secret, a.Transport)
	s.client.MCP = s.MCP
	return s.client, nil
}

func (s *session) channel(raw string) (string, error) {
	if !strings.HasPrefix(raw, "#") {
		return raw, nil
	}
	id, ok := s.channels[raw]
	if !ok {
		return "", errors.New("unknown channel; run channels first or supply a conversation ID")
	}
	return id, nil
}
