package publicfiles

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/fishioon/aicat/internal/gateway/requestmeta"
	"github.com/lqqyt2423/go-mitmproxy/proxy"
)

const prefix = "/public/"

type Addon struct {
	proxy.BaseAddon
	directory string
}

func New(directory string) (*Addon, error) {
	if !filepath.IsAbs(directory) {
		return nil, fmt.Errorf("gateway.publicFiles.directory must be an absolute directory path")
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return nil, fmt.Errorf("gateway.publicFiles.directory: %w", err)
	}
	if err := root.Close(); err != nil {
		return nil, err
	}
	return &Addon{directory: directory}, nil
}

func (a *Addon) AccessProxyServer(r *http.Request, w http.ResponseWriter) {
	if !requestmeta.IsLocalAuthority(r.Host) || !strings.HasPrefix(r.URL.Path, prefix) {
		return
	}
	requestmeta.MarkOriginHandled(r)
	a.ServeHTTP(w, r)
}

func (a *Addon) ListenLoopback(ctx context.Context, port uint16) error {
	ln, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return err
	}
	server := &http.Server{Handler: a, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second}
	go func() {
		stop := context.AfterFunc(ctx, func() { server.Close() })
		defer stop()
		if err := server.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("public file listener stopped", "err", err)
		}
	}()
	return nil
}

func (a *Addon) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !strings.HasPrefix(r.URL.Path, prefix) {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "sandbox allow-scripts allow-downloads")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	name := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, prefix), "/")
	if name == "" {
		name = "."
	}
	if !fs.ValidPath(name) || strings.Contains(name, "\\") {
		http.NotFound(w, r)
		return
	}
	root, err := os.OpenRoot(a.directory)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer root.Close()
	info, err := root.Stat(name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	directory := info.IsDir()
	if directory {
		name = path.Join(name, "index.html")
		info, err = root.Stat(name)
	}
	if err != nil || !info.Mode().IsRegular() || (!directory && strings.HasSuffix(r.URL.Path, "/")) {
		http.NotFound(w, r)
		return
	}
	if directory && !strings.HasSuffix(r.URL.Path, "/") {
		location := r.URL.EscapedPath() + "/"
		if r.URL.RawQuery != "" {
			location += "?" + r.URL.RawQuery
		}
		http.Redirect(w, r, location, http.StatusMovedPermanently)
		return
	}
	file, err := root.Open(name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer file.Close()
	info, err = file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	http.ServeContent(w, r, info.Name(), info.ModTime(), file)
}
