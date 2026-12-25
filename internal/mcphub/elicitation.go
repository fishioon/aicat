package mcphub

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"unicode"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func (g *Gateway) presentInput(ctx context.Context, name string, result *mcp.CallToolResult) (*mcp.CallToolResult, error) {
	if g.PresentURL == nil || len(result.InputRequests) == 0 || len(result.Content) != 0 || result.IsError {
		return nil, errors.New("unsupported MCP input request")
	}
	send := g.PresentURL(ctx)
	if send == nil {
		return nil, errors.New("URL elicitation requires a private Room")
	}
	var text strings.Builder
	fmt.Fprintf(&text, "来自 MCP 服务 %s 的请求", name)
	for _, input := range result.InputRequests {
		p, ok := input.(*mcp.ElicitParams)
		if !ok || p == nil || p.Mode != "url" || p.RequestedSchema != nil || !validPrompt(p) {
			return nil, errors.New("invalid MCP URL elicitation")
		}
		fmt.Fprintf(&text, "\n%s\n%s", p.Message, p.URL)
	}
	text.WriteString("\n请核对地址，完成后回复继续，或忽略此请求。")
	if text.Len() > 2000 {
		return nil, errors.New("MCP URL elicitation exceeds message limit")
	}
	if err := send(text.String()); err != nil {
		return nil, err
	}
	// Delivery is not consent. End this invocation without echoing the URL
	// to the model or synthesizing an accept response.
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{
		Text: "已在本次私聊展示授权请求。等待用户回复，勿重复发送或自动重试，写入结果不明时先查回。",
	}}}, nil
}

func validPrompt(p *mcp.ElicitParams) bool {
	u, err := url.Parse(p.URL)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil ||
		strings.TrimSpace(p.Message) == "" || strings.Contains(strings.ToLower(p.Message), "://") {
		return false
	}
	return strings.IndexFunc(p.URL, func(c rune) bool { return c < 33 || c > 126 || strings.ContainsRune("\\<>\"\u0060", c) }) < 0 &&
		strings.IndexFunc(p.Message, func(c rune) bool { return unicode.IsControl(c) || unicode.Is(unicode.Cf, c) }) < 0
}
