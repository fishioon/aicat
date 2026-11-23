package app

import (
	"github.com/fishioon/aicat/internal/codex"
	"github.com/fishioon/aicat/internal/extension"
)

var builtins = []extension.Extension{
	trafficExtension,
	codex.Extension,
}

var trafficExtension = extension.Extension{
	ID:         "traffic",
	Name:       "流量",
	Summary:    "检查经过网关的 HTTP 和 HTTPS 请求与响应",
	Lede:       "检查经过网关的 HTTP 和 HTTPS 请求与响应。",
	Categories: []string{"网络", "调试"},
	Build:      func(extension.Env) (extension.Parts, error) { return extension.Parts{}, nil },
}
