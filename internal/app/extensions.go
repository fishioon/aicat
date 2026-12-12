package app

import (
	"github.com/fishioon/aicat/internal/extension"
	"github.com/fishioon/aicat/internal/mcphub"
)

const trafficID = "traffic"

func builtinExtensions(gateway *mcphub.Gateway, codex *extension.Item) []*extension.Item {
	return []*extension.Item{
		{Extension: extension.Extension{
			ID: trafficID, Name: "流量",
			Summary:    "检查经过网关的 HTTP 和 HTTPS 请求与响应",
			Lede:       "检查经过网关的 HTTP 和 HTTPS 请求与响应。",
			Categories: []string{"网络", "调试"},
		}},
		codex,
		{Extension: extension.Extension{
			ID: mcphub.ID, Name: "MCP 服务",
			Summary:    "将外部工具提供给已接入的 Agent",
			Lede:       "将外部工具提供给已接入的 Agent",
			Categories: []string{"AI"},
		}, Run: gateway.Run},
	}
}
