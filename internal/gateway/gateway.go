package gateway

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/fishioon/aicat/internal/gateway/requestmeta"
	"github.com/fishioon/aicat/internal/kit"
	"github.com/fishioon/aicat/internal/listenaddr"
	"github.com/lqqyt2423/go-mitmproxy/cert"
	"github.com/lqqyt2423/go-mitmproxy/proxy"
)

type Options struct {
	Agents            *AgentProxy
	HandleConnect     func(http.ResponseWriter, *http.Request) bool
	Addr              string
	CA                cert.CA
	ShouldIntercept   func(*http.Request) bool
	BufferedBodyLimit int64
	Addons            []proxy.Addon
}

type Status struct {
	State string `json:"state"`
	Addr  string `json:"addr"`
	Error string `json:"error,omitempty"`
}

type Gateway struct {
	p       *proxy.Proxy
	meter   *nativeMeter
	mu      sync.Mutex
	status  Status
	ready   chan struct{}
	tracker *connections
	probe   string
}

func New(o Options) (*Gateway, error) {
	if err := listenaddr.Validate(o.Addr); err != nil {
		return nil, err
	}
	if o.CA == nil || o.BufferedBodyLimit <= 0 {
		return nil, fmt.Errorf("gateway: CA and positive body buffer limit required")
	}
	p, err := proxy.NewProxy(&proxy.Options{Addr: o.Addr, StreamLargeBodies: o.BufferedBodyLimit, NewCaFunc: func() (cert.CA, error) { return o.CA, nil }})
	if err != nil {
		return nil, err
	}
	p.SetShouldInterceptRule(func(r *http.Request) bool {
		return (o.Agents != nil && o.Agents.intercept(r)) || (o.ShouldIntercept != nil && o.ShouldIntercept(r))
	})
	p.SetAuthProxy(func(w http.ResponseWriter, r *http.Request) (bool, error) {
		if r.Method == http.MethodConnect && requestmeta.IsLocalAuthority(r.Host) {
			return false, errors.New("ai.cat uses local HTTP")
		}
		if r.Method == http.MethodConnect && o.HandleConnect != nil && o.HandleConnect(w, r) {
			// The handler took ownership of the stream. Neither the default
			// forwarding path nor the proxy's automatic 407 may run.
			panic(http.ErrAbortHandler)
		}
		if o.Agents != nil {
			o.Agents.identify(r)
		}
		if r.URL.IsAbs() && requestmeta.IsLocalAuthority(r.URL.Host) {
			if r.URL.Scheme != "http" || r.URL.User != nil {
				return false, errors.New("ai.cat requires an HTTP URL without userinfo")
			}
			r.Host, r.URL.Scheme, r.URL.Host = r.URL.Host, "", ""
		}
		return true, nil
	})
	p.SetUpstreamProxy(func(*http.Request) (*url.URL, error) { return nil, nil })
	token := make([]byte, 24)
	if _, err = rand.Read(token); err != nil {
		return nil, err
	}
	tracker, probe := &connections{conns: map[*proxy.ClientConn]struct{}{}}, fmt.Sprintf("/__aicat_ready_%x", token)
	p.AddAddon(&httpTransport{})
	p.AddAddon(tracker)
	p.AddAddon(&readiness{path: probe})
	var meter *nativeMeter
	if o.Agents != nil {
		meter = &nativeMeter{owner: o.Agents}
		p.AddAddon(meter)
	}
	for _, a := range o.Addons {
		if a == nil {
			return nil, fmt.Errorf("gateway: nil addon")
		}
		p.AddAddon(a)
	}
	return &Gateway{p: p, meter: meter, status: Status{State: "new", Addr: o.Addr}, ready: make(chan struct{}), tracker: tracker, probe: probe}, nil
}

func (g *Gateway) Ready() <-chan struct{} { return g.ready }
func (g *Gateway) ResetConnections()      { g.tracker.closeAll() }
func (g *Gateway) Status() Status         { g.mu.Lock(); defer g.mu.Unlock(); return g.status }

func (g *Gateway) Run(ctx context.Context) error {
	g.mu.Lock()
	if g.status.State != "new" {
		g.mu.Unlock()
		return fmt.Errorf("gateway: instance can run only once")
	}
	if g.meter != nil {
		defer g.meter.stop()
	}
	g.status.State = "starting"
	g.mu.Unlock()
	done := make(chan error, 1)
	go func() { done <- g.p.Start() }()
	tr := kit.DirectTransport()
	tr.DisableKeepAlives = true
	defer tr.CloseIdleConnections()
	client, ticker := &http.Client{Transport: tr, Timeout: 150 * time.Millisecond}, time.NewTicker(25*time.Millisecond)
	defer ticker.Stop()
	probeURL := (&url.URL{Scheme: "http", Host: listenaddr.ClientAddress(g.status.Addr), Path: g.probe}).String()
	startup := time.NewTimer(10 * time.Second)
	defer startup.Stop()
	for {
		select {
		case <-startup.C:
			return errors.Join(errors.New("gateway startup timed out"), g.stop())
		case err := <-done:
			if errors.Is(err, http.ErrServerClosed) {
				err = fmt.Errorf("gateway: unexpected listener closure")
			}
			g.mu.Lock()
			g.status.State = "failed"
			if err != nil {
				g.status.Error = err.Error()
			}
			g.mu.Unlock()
			_ = g.p.Close()
			g.tracker.closeAll()
			return err
		case <-ctx.Done():
			return g.stop()
		case <-ticker.C:
			req, _ := http.NewRequestWithContext(ctx, http.MethodGet, probeURL, nil)
			res, err := client.Do(req)
			if err != nil {
				continue
			}
			_, _ = io.Copy(io.Discard, res.Body)
			res.Body.Close()
			if res.StatusCode == 204 && res.Header.Get("X-Aicat-Instance") == g.probe {
				g.mu.Lock()
				g.status.State = "ready"
				close(g.ready)
				g.mu.Unlock()
				startup.Stop()
				ticker.Stop()
			}
		}
	}
}

func (g *Gateway) stop() error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	err := g.p.Shutdown(ctx)
	g.tracker.closeAll()
	err = errors.Join(err, g.p.Close())
	g.mu.Lock()
	defer g.mu.Unlock()
	g.status.State = "stopped"
	if err != nil {
		g.status.Error = err.Error()
	}
	return err
}

type httpTransport struct{ proxy.BaseAddon }

func (*httpTransport) Requestheaders(flow *proxy.Flow) {
	if !flow.ConnContext.ClientConn.Tls && flow.Request.Method != http.MethodConnect {
		flow.UseSeparateClient = true
	}
}

type readiness struct {
	proxy.BaseAddon
	path string
}

func (a *readiness) AccessProxyServer(r *http.Request, w http.ResponseWriter) {
	if r.URL.Path == a.path {
		w.Header().Set("X-Aicat-Instance", a.path)
		w.WriteHeader(204)
	}
}

type connections struct {
	proxy.BaseAddon
	mu    sync.Mutex
	conns map[*proxy.ClientConn]struct{}
}

func (c *connections) ClientConnected(conn *proxy.ClientConn) {
	c.mu.Lock()
	c.conns[conn] = struct{}{}
	c.mu.Unlock()
}

func (c *connections) ClientDisconnected(conn *proxy.ClientConn) {
	c.mu.Lock()
	delete(c.conns, conn)
	c.mu.Unlock()
}

func (c *connections) closeAll() {
	c.mu.Lock()
	conns := make([]*proxy.ClientConn, 0, len(c.conns))
	for conn := range c.conns {
		conns = append(conns, conn)
	}
	c.mu.Unlock()
	for _, conn := range conns {
		_ = conn.Conn.Close()
	}
}
