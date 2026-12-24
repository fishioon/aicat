package codex

import (
	"errors"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"sync"

	"github.com/fishioon/aicat/internal/extension"
	"github.com/lqqyt2423/go-mitmproxy/proxy"
)

type Gateway struct {
	proxy.BaseAddon
	Extension *extension.Item
	h         *Handler
	authority string
}

func NewGateway(home string, options Options) (*Gateway, error) {
	options.Backend = backendOrigin()
	options.Catalog = OpenCatalog(filepath.Join(home, "cache", "models-dev.json"), modelsDevURL())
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
	writeError(w, http.StatusServiceUnavailable, "aicat 的 codex 扩展未启用；在 aicat 的扩展里启用后再试")
}

func (a *Gateway) Intercepts(r *http.Request) bool {
	return a.Extension.Enabled() && authority(r.Host, "https") == a.authority
}

func (a *Gateway) mine(f *proxy.Flow) bool {
	u := f.Request.URL
	return a.Extension.Enabled() && strings.HasPrefix(u.Path, Path+"/") && authority(u.Host, u.Scheme) == a.authority
}

func (a *Gateway) Requestheaders(f *proxy.Flow) {
	if !a.mine(f) {
		return
	}
	r := f.Request.Raw()
	if webSocket(r.Header) {
		f.Response = &proxy.Response{StatusCode: http.StatusUpgradeRequired,
			Header: http.Header{"Content-Type": {"text/plain; charset=utf-8"}}, Body: []byte("aicat serves Codex over plain HTTP\n")}
		return
	}
	// Use the same streaming transport for native and provider turns. A
	// closing upstream connection must not end the client stream early.
	rest := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, Path), "/")
	if (r.Method == http.MethodGet && rest == "/models") ||
		(r.Method == http.MethodPost && (rest == "/responses" || rest == "/responses/compact")) {
		f.Response = serve(f, a.h, r)
	}
}

func (a *Gateway) Responseheaders(f *proxy.Flow) {
	if a.mine(f) && f.Response != nil {
		a.h.retag(f.Response.Header)
	}
}

var errFlowDone = errors.New("codex: flow ended")

func serve(f *proxy.Flow, h *Handler, r *http.Request) *proxy.Response {
	pr, pw := io.Pipe()
	w := &pipeWriter{header: http.Header{}, ready: make(chan struct{}), body: pw}
	go func() {
		defer func() {
			if v := recover(); v != nil && !w.wrote {
				w.WriteHeader(http.StatusBadGateway)
			}
			w.WriteHeader(http.StatusOK)
			_ = pw.Close()
		}()
		h.ServeHTTP(w, r)
	}()
	go func() { <-f.Done(); _ = pr.CloseWithError(errFlowDone) }()
	<-w.ready
	return &proxy.Response{StatusCode: w.status, Header: w.sent, BodyReader: pr}
}

type pipeWriter struct {
	header, sent http.Header
	status       int
	wrote        bool
	once         sync.Once
	ready        chan struct{}
	body         *io.PipeWriter
}

func (w *pipeWriter) Header() http.Header { return w.header }
func (w *pipeWriter) Flush()              {}
func (w *pipeWriter) WriteHeader(status int) {
	if status < 200 {
		return
	}
	w.once.Do(func() {
		w.wrote, w.status, w.sent = true, status, w.header.Clone()
		close(w.ready)
	})
}
func (w *pipeWriter) Write(p []byte) (int, error) {
	w.WriteHeader(http.StatusOK)
	return w.body.Write(p)
}

func authority(host, scheme string) string {
	name, port, err := net.SplitHostPort(host)
	if err != nil {
		name, port = host, ""
	}
	if port == "" {
		port = "443"
		if scheme == "http" {
			port = "80"
		}
	}
	return strings.ToLower(net.JoinHostPort(strings.TrimSuffix(name, "."), port))
}
