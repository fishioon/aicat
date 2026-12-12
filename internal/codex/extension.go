package codex

import (
	"encoding/json"
	"net/http"
	"path/filepath"

	"github.com/fishioon/aicat/internal/codex/catalog"
	"github.com/fishioon/aicat/internal/extension"
)

func NewGateway(home string, options Options) (*Gateway, error) {
	options.Backend = backendOrigin()
	options.Catalog = catalog.Open(filepath.Join(home, "cache", "models-dev.json"), modelsDevURL())
	h, err := New(options)
	if err != nil {
		return nil, err
	}
	it := &extension.Item{
		Extension: extension.Extension{
			ID: "codex", Name: "Codex",
			Summary:    "把已接入供应商的模型加入 Codex 的模型列表",
			Lede:       "把已接入供应商的模型加入 Codex 的模型列表，Codex 保留自己的 ChatGPT 登录。",
			Categories: []string{"Agent", "模型"},
			NeedsTrust: true,
			Restart:    "已在运行的 Codex 需要重新启动",
		},
		Run: options.Catalog.KeepFresh,
	}
	return &Gateway{Extension: it, h: h, authority: authority(h.backend.Host, h.backend.Scheme)}, nil
}

func (a *Gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if a.Extension.Enabled() {
		a.h.ServeHTTP(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusServiceUnavailable)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{
		"type": "aicat_error", "message": "aicat 的 codex 扩展未启用；在 aicat 的扩展里启用后再试",
	}})
}
