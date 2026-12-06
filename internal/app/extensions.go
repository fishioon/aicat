package app

import (
	"github.com/fishioon/aicat/internal/codex"
	"github.com/fishioon/aicat/internal/extension"
	"github.com/fishioon/aicat/internal/mcpaggregate"
)

func builtinExtensions(gateway *mcpaggregate.Gateway) []extension.Extension {
	return []extension.Extension{
		trafficExtension, codex.Extension,
		{
			ID:         mcpaggregate.ID,
			Name:       "MCP 服务",
			Summary:    "将外部工具提供给已接入的 Agent",
			Lede:       "将外部工具提供给已接入的 Agent",
			Categories: []string{"AI"},
			Build:      func(extension.Env) (extension.Parts, error) { return extension.Parts{Run: gateway.Run}, nil },
		},
	}
}

var trafficExtension = extension.Extension{
	ID:         "traffic",
	Name:       "流量",
	Summary:    "检查经过网关的 HTTP 和 HTTPS 请求与响应",
	Lede:       "检查经过网关的 HTTP 和 HTTPS 请求与响应。",
	Categories: []string{"网络", "调试"},
	Build:      func(extension.Env) (extension.Parts, error) { return extension.Parts{}, nil },
}
