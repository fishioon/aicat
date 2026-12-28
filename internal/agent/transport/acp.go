package transport

import (
	"context"
	"encoding/json"
	"errors"
)

type AuthMethod struct {
	ID          string `json:"id"`
	Type        string `json:"type"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}
type ACPInfo struct {
	ProtocolVersion   int
	AuthMethods       []AuthMethod
	AgentCapabilities struct {
		Auth                struct{ Status, Logout *struct{} }
		LoadSession         bool
		MCPCapabilities     struct{ HTTP bool }
		SessionCapabilities struct{ Resume *struct{} }
	}
	ResumeMethod string `json:"-"`
}

func (c *Client) InitializeACP(ctx context.Context, requireHTTP bool) (ACPInfo, error) {
	var init ACPInfo
	raw, err := c.Request(ctx, "initialize", map[string]any{"protocolVersion": 1, "clientCapabilities": struct{}{}, "clientInfo": map[string]string{"name": "aicat", "version": "1"}})
	if err != nil {
		return init, err
	}
	if json.Unmarshal(raw, &init) != nil || init.ProtocolVersion != 1 {
		return init, errors.New("Agent 未协商 ACP v1")
	}
	if requireHTTP && !init.AgentCapabilities.MCPCapabilities.HTTP {
		return init, errors.New("该 Agent 缺少 Room 回复需要的 HTTP MCP 能力")
	}
	switch {
	case init.AgentCapabilities.SessionCapabilities.Resume != nil:
		init.ResumeMethod = "session/resume"
	case init.AgentCapabilities.LoadSession:
		init.ResumeMethod = "session/load"
	default:
		return init, errors.New("该 Agent 缺少 Room 多轮对话需要的会话恢复能力")
	}
	return init, nil
}
