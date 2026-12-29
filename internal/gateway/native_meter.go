package gateway

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/fishioon/aicat/internal/config"
	"github.com/fishioon/aicat/internal/gateway/requestmeta"
	"github.com/fishioon/aicat/internal/traffic"
	"github.com/fishioon/aicat/internal/usage"
	"github.com/lqqyt2423/go-mitmproxy/proxy"
)

type nativeMeter struct {
	proxy.BaseAddon
	tunnels sync.Map // *proxy.ClientConn -> Agent ID from CONNECT
	owner   *AgentProxy
	sockets sync.Map
	mu      sync.Mutex
	closed  bool
	wait    sync.WaitGroup
}

// Serve can return while a hijacked CONNECT is still dispatching callbacks.
func (a *nativeMeter) track() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed {
		return false
	}
	a.wait.Add(1)
	return true
}

func (a *nativeMeter) stop() {
	a.mu.Lock()
	a.closed = true
	a.mu.Unlock()
	a.wait.Wait()
}

func (a *nativeMeter) protocol(f *proxy.Flow) string {
	u := f.Request.URL
	if requestmeta.Agent(f.Request.Raw()) == "" || u.Host == a.owner.GatewayAddr || u.Scheme == "http" {
		return ""
	}
	switch strings.TrimSuffix(u.Path, "/") {
	case "/v1/chat/completions", "/v2/chat/completions", "/chat/completions":
		return "chat"
	case "/v1/messages", "/anthropic/v1/messages", "/anthropic/messages":
		return "anthropic"
	case "/backend-api/codex/responses", "/responses", "/v1/responses":
		return "responses"
	}
	return ""
}

// Native calls are also made during sign-in. Only show model operations in
// traffic, never credentials, query strings, user messages or login bodies.
type nativeCall struct {
	meter    *usage.Meter
	recorder *traffic.Recorder
	id       traffic.ID
}

func (a *nativeMeter) start(f *proxy.Flow, method, api, model string, at time.Time) *nativeCall {
	u := f.Request.URL
	host := config.Host(u.Host)
	agent := requestmeta.Agent(f.Request.Raw())
	c := &nativeCall{meter: a.owner.Calls.Begin(usage.Record{Agent: agent, Provider: host, Model: model, API: api}, at)}
	if a.owner.Recorder != nil && a.owner.Recording != nil && a.owner.Recording() {
		c.recorder = a.owner.Recorder
		c.id, _ = c.recorder.Begin(traffic.Start{At: at, ClientApp: traffic.ClientApp{Name: agent}, Request: traffic.Request{Method: method, URL: u.Scheme + "://" + u.Host + u.Path, Proto: f.Request.Proto, Header: http.Header{}}})
	}
	return c
}

func (c *nativeCall) finish(status int, failed bool) {
	if c.id == 0 {
		return
	}
	state := traffic.Completed
	if failed {
		state = traffic.Failed
	}
	_ = c.recorder.Update(c.id, traffic.Observation{Point: traffic.ResponseReceived, Response: &traffic.Response{StatusCode: status, Header: http.Header{}}})
	_ = c.recorder.Finish(c.id, traffic.Completion{State: state})
}

func (a *nativeMeter) ClientDisconnected(c *proxy.ClientConn) {
	a.tunnels.Delete(c)
}

func (a *nativeMeter) Requestheaders(f *proxy.Flow) {
	r, c := f.Request.Raw(), f.ConnContext.ClientConn
	// CONNECT contains the label just once. Bind it to this tunnel, including
	// all its HTTP/2 streams and upgraded WebSocket messages, never to a host.
	if f.Request.Method == http.MethodConnect {
		if id := requestmeta.Agent(r); id != "" && f.ConnContext.Intercept {
			a.tunnels.Store(c, id)
		}
		return
	}
	if id, ok := a.tunnels.Load(c); ok {
		requestmeta.MarkAgent(r, id.(string))
		f.Request.Header.Del("Proxy-Authorization")
	}

	if f.Request.Method == "POST" && a.protocol(f) != "" {
		// Ask only the model endpoint for an uncompressed body. Do not rewrite JSON or stream options.
		f.Request.Header.Set("Accept-Encoding", "identity")
	}
}

func (a *nativeMeter) RequestError(f *proxy.Flow, _ error) {
	if api := a.protocol(f); api != "" && f.Request.Method == "POST" && f.Response == nil && a.track() {
		defer a.wait.Done()
		c := a.start(f, "POST", api, "", f.StartTime)
		c.meter.Complete(http.StatusBadGateway)
		c.finish(http.StatusBadGateway, true)
	}
}

func (a *nativeMeter) Responseheaders(f *proxy.Flow) {
	if f.Request.Method == "POST" && a.protocol(f) != "" {
		f.Stream = true
	}
}

func (a *nativeMeter) StreamResponseModifier(f *proxy.Flow, src io.Reader) io.Reader {
	api := a.protocol(f)
	if f.Request.Method != "POST" || api == "" || src == nil || !a.track() {
		return src
	}
	var request struct{ Model string }
	_ = json.Unmarshal(f.Request.Body, &request)
	c := a.start(f, "POST", api, request.Model, f.StartTime)
	status := f.Response.StatusCode
	reader := c.meter.Response(&http.Response{StatusCode: status, Header: f.Response.Header, Body: io.NopCloser(src)})
	out := &observedBody{Reader: reader}
	// go-mitmproxy stops reading on client disconnect and never calls Close on modifiers.
	go func() {
		defer a.wait.Done()
		<-f.Done()
		if !out.eof {
			c.meter.Fail(io.ErrUnexpectedEOF)
		}
		reader.Close()
		c.finish(status, !out.eof || status >= 400 || c.meter.Failed())
	}()
	return out
}

// StreamResponseModifier already parses the wire data with bounded buffers.
func (*nativeMeter) SSEMessage(f *proxy.Flow) {
	if requestmeta.Agent(f.Request.Raw()) != "" {
		f.SSE.Events = nil
	}
}

type observedBody struct {
	io.Reader
	eof bool
}

func (b *observedBody) Read(p []byte) (int, error) {
	n, err := b.Reader.Read(p)
	if err == io.EOF {
		b.eof = true
	}
	return n, err
}

// A Responses connection can serve multiple turns. Only a create frame starts
// a request. The handshake and duplicate terminal events are not model calls.
type responseSocket struct {
	pending []*nativeCall
	active  map[string]*nativeCall
	lastID  string
}

func (a *nativeMeter) WebSocketStart(f *proxy.Flow) {
	if a.protocol(f) == "responses" && a.track() {
		a.sockets.Store(f, &responseSocket{active: map[string]*nativeCall{}})
	}
}

func (a *nativeMeter) WebSocketMessage(f *proxy.Flow) {
	if requestmeta.Agent(f.Request.Raw()) == "" {
		return
	}
	messages := f.WebSocket.Messages
	msg := messages[len(messages)-1]
	// The meter is the only frame consumer for managed Agents. The upstream library otherwise
	// keeps every prompt and generated delta until the socket is closed.
	f.WebSocket.Messages = nil
	state, ok := a.sockets.Load(f)
	if !ok {
		return
	}
	s := state.(*responseSocket)
	var e struct {
		Type, Model string
		ResponseID  string `json:"response_id"`
		Response    struct{ ID string }
	}
	if json.Unmarshal(msg.Content, &e) != nil {
		return
	}
	if msg.FromClient {
		if e.Type == "response.create" {
			s.pending = append(s.pending, a.start(f, "WS", "responses", e.Model, time.Now()))
		}
		return
	}
	id := e.Response.ID
	if id == "" {
		id = e.ResponseID
	}
	if id != "" && id == s.lastID {
		return
	}
	if id == "" && len(s.active) == 1 {
		for key := range s.active {
			id = key
		}
	}
	c := s.active[id]
	if c == nil && id != "" && s.active[""] != nil {
		c = s.active[""]
		delete(s.active, "")
		s.active[id] = c
	}
	if c == nil && len(s.pending) > 0 && (e.Type == "response.created" || e.Type == "error" || strings.HasPrefix(e.Type, "response.") && len(s.active) == 0) {
		c = s.pending[0]
		s.pending[0] = nil
		s.pending = s.pending[1:]
		s.active[id] = c
	}
	if c == nil {
		return
	}
	c.meter.ObserveEvent(msg.Content)
	var status int
	switch e.Type {
	case "response.completed":
		status = http.StatusOK
	case "response.failed", "response.incomplete", "response.cancelled", "error":
		status = http.StatusBadGateway
	default:
		return
	}
	delete(s.active, id)
	s.lastID = id
	c.meter.Complete(status)
	c.finish(status, status >= 400)
}

func (a *nativeMeter) WebSocketEnd(f *proxy.Flow) {
	state, ok := a.sockets.LoadAndDelete(f)
	if !ok {
		return
	}
	defer a.wait.Done()
	s := state.(*responseSocket)
	for _, c := range s.active {
		s.pending = append(s.pending, c)
	}
	for _, c := range s.pending {
		c.meter.Fail(io.ErrUnexpectedEOF)
		c.finish(0, true)
	}
}
