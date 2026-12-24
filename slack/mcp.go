package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
)

const Version = "0.5.0"
const mcpEndpoint = "https://mcp.slack.com/mcp"
const mcpProtocol = "2025-06-18"

// MCPMentions belongs to a single verified workspace. There are no wildcards.
type MCPMentions struct {
	Channel string   `json:"channel_id"`
	Sender  string   `json:"sender_id"`
	Users   []string `json:"user_ids"`
}

func (m *MCPMentions) Valid() bool {
	if m == nil || !channelID.MatchString(m.Channel) || strings.HasPrefix(m.Channel, "D") ||
		!userID.MatchString(m.Sender) || len(m.Users) == 0 {
		return false
	}
	for _, id := range m.Users {
		if !userID.MatchString(id) || id == m.Sender {
			return false
		}
	}
	return true
}

var mcpTag = regexp.MustCompile("<@([UW][A-Z0-9]{2,31})>|\x60+")

func (m *MCPMentions) Matches(p Post) bool {
	if m == nil || p.Task != nil || m.Channel != p.Channel || !m.Valid() {
		return false
	}
	// The composer has already resolved names. Skip quoted code and escaped tags.
	code := ""
	for _, match := range mcpTag.FindAllStringSubmatch(p.Text, -1) {
		if match[1] == "" {
			if code == "" {
				code = match[0]
			} else if code == match[0] {
				code = ""
			}
		} else if code == "" && slices.Contains(m.Users, match[1]) {
			return true
		}
	}
	return false
}

// Each client owns its negotiated session. A failed call is never replayed.
type mcpSession struct {
	id, version string
	next        int
}

type rpcResult struct {
	Protocol string `json:"protocolVersion"`
	IsError  bool   `json:"isError"`
	Content  []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
}

func (c *Client) rpc(ctx context.Context, method string, params any) (rpcResult, error) {
	c.session.next++
	req := map[string]any{"jsonrpc": "2.0", "id": c.session.next, "method": method, "params": params}
	var resp struct {
		JSONRPC string     `json:"jsonrpc"`
		ID      int        `json:"id"`
		Result  *rpcResult `json:"result"`
		Error   *struct{}  `json:"error"`
	}
	if err := c.exchange(ctx, http.MethodPost, mcpEndpoint, req, &resp, &c.session); err != nil {
		return rpcResult{}, err
	}
	if resp.JSONRPC != "2.0" || resp.ID != c.session.next || resp.Error != nil || resp.Result == nil || resp.Result.IsError {
		return rpcResult{}, errors.New("Slack MCP rejected the request or returned an invalid response")
	}
	return *resp.Result, nil
}

func (c *Client) startMCP(ctx context.Context) error {
	r, err := c.rpc(ctx, "initialize", map[string]any{
		"protocolVersion": mcpProtocol, "capabilities": struct{}{},
		"clientInfo": map[string]string{"name": "x_slack", "version": Version},
	})
	if err != nil {
		return err
	}
	if r.Protocol != mcpProtocol {
		return errors.New("unsupported MCP protocol")
	}
	c.session.version = r.Protocol
	notification := map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized", "params": struct{}{}}
	return c.exchange(ctx, http.MethodPost, mcpEndpoint, notification, nil, &c.session)
}

func (c *Client) sendMCP(ctx context.Context, p Post) (string, error) {
	if c.bot || c.self != c.MCP.Sender {
		return "", errors.New("Slack MCP needs the configured user account for this workspace")
	}
	if c.session.version == "" {
		if err := c.startMCP(ctx); err != nil {
			c.session = mcpSession{}
			return "", fmt.Errorf("Slack MCP setup failed before sending: %w", err)
		}
	}
	args := map[string]any{"channel_id": p.Channel, "message": p.Text, "unfurl_app_links": false}
	if p.TS != "" {
		args["thread_ts"] = p.TS
		args["reply_broadcast"] = false
	}
	clear(c.reads.items)
	r, err := c.rpc(ctx, "tools/call", map[string]any{"name": "slack_send_message", "arguments": args})
	if err != nil {
		c.session = mcpSession{}
		return "", fmt.Errorf("Slack MCP send unconfirmed. Check Slack before resending: %w", err)
	}
	for _, part := range r.Content {
		var receipt struct {
			Context struct {
				Channel string `json:"channel_id"`
				TS      string `json:"message_ts"`
			} `json:"message_context"`
		}
		if part.Type == "text" && json.Unmarshal([]byte(part.Text), &receipt) == nil &&
			receipt.Context.Channel == p.Channel && timestamp.MatchString(receipt.Context.TS) && receipt.Context.TS != p.TS {
			return receipt.Context.TS, nil
		}
	}
	return "", errors.New("Slack MCP receipt missing or mismatched. Check Slack before resending")
}
