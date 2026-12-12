package codex

import (
	"errors"
	"io"
	"net"
	"net/http"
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

func (a *Gateway) Intercepts(r *http.Request) bool {
	if !a.Extension.Enabled() {
		return false
	}
	return authority(r.Host, "https") == a.authority
}

func (a *Gateway) mine(f *proxy.Flow) bool {
	if !a.Extension.Enabled() {
		return false
	}
	u := f.Request.URL
	return strings.HasPrefix(u.Path, Path+"/") && authority(u.Host, u.Scheme) == a.authority
}

func (a *Gateway) Requestheaders(f *proxy.Flow) {
	if !a.mine(f) {
		return
	}
	// The proxy reads the original request's body only after this hook, so
	// the handler may read it to find the model and put it back.
	r := f.Request.Raw()
	if !a.h.Takes(r) {
		return
	}
	if strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		// a WebSocket handshake is answered from Body alone
		f.Response = &proxy.Response{StatusCode: http.StatusUpgradeRequired,
			Header: http.Header{"Content-Type": {"text/plain; charset=utf-8"}}, Body: []byte("aicat serves Codex over plain HTTP\n")}
		return
	}
	f.Response = serve(f, a.h, r)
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

// Flush has nothing to do: every write goes straight to the proxy, which
// flushes each chunk it copies.
func (w *pipeWriter) Flush() {}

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
