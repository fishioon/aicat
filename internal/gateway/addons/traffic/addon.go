package traffic

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/fishioon/aicat/internal/gateway/requestmeta"
	store "github.com/fishioon/aicat/internal/traffic"
	"github.com/lqqyt2423/go-mitmproxy/proxy"
)

type flowState struct {
	mu                      sync.Mutex
	id                      store.ID
	req, sent               store.Request
	res, sentRes            *store.Response
	err                     error
	requestEOF, responseEOF bool
	lastReqEmit             time.Time
	lastResEmit             time.Time
}

type Addon struct {
	proxy.BaseAddon
	recording      atomic.Bool
	r              *store.Recorder
	flows, clients sync.Map
	clientApps     clientAppLookup
	wg             sync.WaitGroup
}

func New(r *store.Recorder) *Addon {
	a := &Addon{r: r}
	a.recording.Store(true)
	return a
}

func (a *Addon) Wait()                               { a.wg.Wait() }
func (a *Addon) Recording() bool                     { return a.recording.Load() }
func (a *Addon) SetRecording(enabled bool)           { a.recording.Store(enabled) }
func (a *Addon) ClientConnected(c *proxy.ClientConn) { a.clients.Store(c, newClientState(c)) }
func (a *Addon) ClientDisconnected(c *proxy.ClientConn) {
	if client, ok := a.clients.LoadAndDelete(c); ok {
		close(client.(*clientState).done)
	}
}

func (a *Addon) state(f *proxy.Flow) *flowState {
	if v, ok := a.flows.Load(f); ok {
		return v.(*flowState)
	}
	return nil
}

func (a *Addon) report(err error) {
	if err != nil && !errors.Is(err, store.ErrNotFound) && !errors.Is(err, store.ErrClosed) {
		slog.Warn("traffic capture failed", "err", err)
	}
}

func request(f *proxy.Flow) store.Request {
	r := store.Request{Method: f.Request.Method, URL: f.Request.URL.String(), Proto: f.Request.Proto, Header: f.Request.Header.Clone()}
	if r.Method == http.MethodConnect {
		r.URL = "https://" + f.Request.URL.Host
	}
	return r
}

func response(f *proxy.Flow) *store.Response {
	if f.Response == nil {
		return nil
	}
	return &store.Response{StatusCode: f.Response.StatusCode, Header: f.Response.Header.Clone()}
}

func (a *Addon) Requestheaders(f *proxy.Flow) {
	if requestmeta.Agent(f.Request.Raw()) != "" || requestmeta.IsControl(f.Request.Raw()) || (f.Request.Method == http.MethodConnect && f.ConnContext.Intercept) || !a.recording.Load() {
		return
	}
	st := &flowState{req: request(f)}
	id, err := a.begin(f.ConnContext.ClientConn, store.Start{At: f.StartTime, Request: st.req, Tunnel: f.Request.Method == http.MethodConnect})
	a.report(err)
	if err == nil {
		st.id = id
		st.req.Body, err = a.r.NewBody(id)
		a.report(err)
	}
	a.flows.Store(f, st)
	st.mu.Lock()
	st.sent = request(f)
	st.sent.Body = st.req.Body
	a.emitReq(st)
	st.mu.Unlock()
	var disconnected <-chan struct{}
	if f.Request.Method == http.MethodConnect {
		if client, ok := a.clients.Load(f.ConnContext.ClientConn); ok {
			disconnected = client.(*clientState).done
		}
	}
	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		select {
		case <-f.Done():
		case <-disconnected:
		}
		a.finish(f, st)
		a.flows.Delete(f)
	}()
}

func (a *Addon) emitReq(st *flowState) {
	if st.id != 0 {
		a.report(a.r.Update(st.id, store.Observation{Point: store.RequestReceived, Request: &st.req}))
		a.report(a.r.Update(st.id, store.Observation{Point: store.RequestSent, Request: &st.sent}))
	}
}

func (a *Addon) emitRes(st *flowState) {
	if st.id != 0 && st.res != nil {
		a.report(a.r.Update(st.id, store.Observation{Point: store.ResponseReceived, Response: st.res}))
		a.report(a.r.Update(st.id, store.Observation{Point: store.ResponseSent, Response: st.sentRes}))
	}
}

func (a *Addon) appendBody(id store.BodyID, p []byte, done bool, err error) store.BodyInfo {
	info, e := a.r.AppendBody(id, p, done, err)
	a.report(e)
	return info
}

func (a *Addon) Request(f *proxy.Flow) {
	st := a.state(f)
	if st == nil {
		return
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	st.requestEOF = true
	if st.id != 0 {
		st.req.Body = a.appendBody(st.req.Body.ID, f.Request.Body, true, nil)
		st.sent = request(f)
		st.sent.Body = st.req.Body
		a.emitReq(st)
	}
}

func (a *Addon) Responseheaders(f *proxy.Flow) {
	st := a.state(f)
	if st == nil {
		return
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	st.res = response(f)
	if st.res == nil {
		return
	}
	if strings.Contains(strings.ToLower(f.Response.Header.Get("Content-Type")), "text/event-stream") {
		f.Stream = true
	}
	if st.id != 0 {
		var err error
		st.res.Body, err = a.r.NewBody(st.id)
		a.report(err)
	}
	st.sentRes = response(f)
	st.sentRes.Body = st.res.Body
	a.emitRes(st)
}

func (a *Addon) Response(f *proxy.Flow) {
	st := a.state(f)
	if st == nil {
		return
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.res == nil {
		return
	}
	st.responseEOF = true
	if st.id != 0 {
		st.res.Body = a.appendBody(st.res.Body.ID, f.Response.Body, true, nil)
		st.sentRes = response(f)
		st.sentRes.Body = st.res.Body
		a.emitRes(st)
	}
}

func (a *Addon) streamBody(f *proxy.Flow, r io.Reader, req bool) io.Reader {
	st := a.state(f)
	if st == nil || !f.Stream {
		return r
	}
	st.mu.Lock()
	if req {
		a.emitReq(st)
	} else {
		a.emitRes(st)
	}
	record := st.id != 0
	st.mu.Unlock()
	if !record || r == nil {
		return r
	}
	return &reader{Reader: r, save: func(p []byte, e error) { a.capture(st, req, p, e) }}
}

func (a *Addon) StreamRequestModifier(f *proxy.Flow, r io.Reader) io.Reader {
	return a.streamBody(f, r, true)
}
func (a *Addon) StreamResponseModifier(f *proxy.Flow, r io.Reader) io.Reader {
	return a.streamBody(f, r, false)
}

func (a *Addon) capture(st *flowState, req bool, p []byte, e error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	info := st.req.Body
	if !req {
		if st.res == nil {
			return
		}
		info = st.res.Body
	}
	failure := e
	if errors.Is(e, io.EOF) {
		failure = nil
	}
	if failure != nil {
		st.err = failure
	}
	info = a.appendBody(info.ID, p, e != nil, failure)
	now := time.Now()
	const streamEmitInterval = 100 * time.Millisecond
	if req {
		st.req.Body, st.sent.Body, st.requestEOF = info, info, e == io.EOF
		if e != nil || now.Sub(st.lastReqEmit) >= streamEmitInterval {
			st.lastReqEmit = now
			a.emitReq(st)
		}
	} else {
		st.res.Body, st.sentRes.Body, st.responseEOF = info, info, e == io.EOF
		if e != nil || now.Sub(st.lastResEmit) >= streamEmitInterval {
			st.lastResEmit = now
			a.emitRes(st)
		}
	}
}

func (a *Addon) RequestError(f *proxy.Flow, err error) {
	if st := a.state(f); st != nil {
		st.mu.Lock()
		st.err = err
		st.mu.Unlock()
	}
}

func (a *Addon) HTTPConnectError(f *proxy.Flow, err error) { a.RequestError(f, err) }

func (a *Addon) finish(f *proxy.Flow, st *flowState) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.id == 0 {
		return
	}
	tunnel := st.req.Method == http.MethodConnect
	if tunnel {
		st.req.Body = a.appendBody(st.req.Body.ID, nil, true, nil)
		st.sent.Body = st.req.Body
		a.emitReq(st)
		if st.res != nil {
			st.res.Body = a.appendBody(st.res.Body.ID, nil, true, nil)
			st.sentRes.Body = st.res.Body
			a.emitRes(st)
		}
	}
	state, message := store.Completed, ""
	if st.err != nil {
		state, message = store.Failed, st.err.Error()
		if errors.Is(st.err, context.Canceled) {
			state = store.Canceled
		}
	} else if st.res == nil || (!tunnel && !st.responseEOF) {
		state, message = store.Failed, "exchange ended before response body completed"
		if f.Request.Raw().Context().Err() != nil {
			state = store.Canceled
		}
	}
	if !tunnel {
		if !st.requestEOF {
			st.req.Body = a.appendBody(st.req.Body.ID, nil, true, io.ErrUnexpectedEOF)
			st.sent.Body = st.req.Body
			a.emitReq(st)
		}
		if st.res != nil && !st.responseEOF {
			st.res.Body = a.appendBody(st.res.Body.ID, nil, true, io.ErrUnexpectedEOF)
			st.sentRes.Body = st.res.Body
			a.emitRes(st)
		}
	}
	a.report(a.r.Finish(st.id, store.Completion{At: time.Now(), State: state, Error: message}))
}

type reader struct {
	io.Reader
	save func([]byte, error)
}

func (r *reader) Read(p []byte) (int, error) { n, e := r.Reader.Read(p); r.save(p[:n], e); return n, e }
