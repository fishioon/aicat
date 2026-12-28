package messages

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/fishioon/aicat/internal/channelhost"
	"github.com/fishioon/aicat/internal/channelplugin"
)

type ProcessPool struct {
	groups sync.Map
}

type accountGroup struct {
	mu           sync.Mutex
	process      *channelhost.Process
	refs         int
	owner, probe *managedProcess
	target       string
	changed      chan struct{}
}

type managedProcess struct {
	*channelhost.Process
	group   *accountGroup
	session string
}

func (pool *ProcessPool) start(ctx context.Context, dir string, plugin channelplugin.Resolved, extra map[string]string) (*managedProcess, error) {
	if !plugin.Manifest.SharedProcess {
		proc, err := channelhost.Start(ctx, dir, plugin, extra)
		if err != nil {
			return nil, err
		}
		return &managedProcess{Process: proc}, nil
	}
	delete(extra, "AICAT_ACCOUNT_ID")
	extra["AICAT_SHARED_PROCESS"] = "1"
	g := &accountGroup{}
	if pool != nil {
		value, _ := pool.groups.LoadOrStore(dir, g)
		g = value.(*accountGroup)
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.process != nil {
		select {
		case <-g.process.Done():
			g.process.Close()
			g.process = nil
			g.owner, g.probe, g.target = nil, nil, ""
			g.notify()
		default:
		}
	}
	if g.process == nil {
		proc, err := channelhost.Start(ctx, dir, plugin, extra)
		if err != nil {
			return nil, err
		}
		g.process = proc
		if g.changed == nil {
			g.changed = make(chan struct{})
		}
	}
	g.refs++
	return &managedProcess{Process: g.process, group: g}, nil
}

func (g *accountGroup) notify() {
	close(g.changed)
	g.changed = make(chan struct{})
}

func (p *managedProcess) connect(ctx context.Context, client *httpSourceClient, req httpConnectRequest) (httpConnectResponse, error) {
	if p == nil || p.group == nil {
		return client.Connect(ctx, req)
	}
	g := p.group
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.process != p.Process {
		return httpConnectResponse{}, errors.New("渠道进程已退出")
	}
	info, err := client.Connect(ctx, req)
	if req.Probe {
		return info, err
	}
	if err == nil {
		g.owner, g.probe = p, nil
		p.session = info.Token
		g.target = info.AccountID
		g.notify()
	} else if e, ok := errors.AsType[*httpAPIError](err); ok && e.Status == http.StatusConflict && g.owner == nil && g.target != e.ActiveAccountID {
		if e.ActiveAccountID == req.AccountID {
			return httpConnectResponse{}, errors.New("渠道报告的非当前账号与当前账号相同")
		}
		g.target = e.ActiveAccountID
		g.notify()
	}
	return info, err
}

func (p *managedProcess) waitAccount(ctx context.Context, id string) error {
	if p == nil || p.group == nil {
		if !waitDuration(ctx, time.Second) {
			return ctx.Err()
		}
		return nil
	}
	g := p.group
	for {
		g.mu.Lock()
		if g.owner == nil && g.target == id {
			g.mu.Unlock()
			return nil
		}
		var retry <-chan time.Time
		if g.owner == nil && (g.probe == nil || g.probe == p) {
			g.probe = p
			retry = time.After(5 * time.Second)
		}
		wake := g.changed
		g.mu.Unlock()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-p.Done():
			return errors.New("渠道进程已退出")
		case <-retry:
			return nil
		case <-wake:
			g.mu.Lock()
			if g.owner == nil && g.target == "" && g.probe == nil {
				g.probe = p
				g.mu.Unlock()
				return nil
			}
			g.mu.Unlock()
		}
	}
}

func (p *managedProcess) releaseSession() {
	g := p.group
	if g == nil {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.owner != p {
		return
	}
	client, err := newHTTPSourceClient(p.Endpoint, p.Token)
	if err == nil {
		client.sessionToken = p.session
		_, err = client.doJSON(context.Background(), time.Second, http.MethodPost, "/v1/disconnect", nil, nil, nil)
	}
	if err != nil {
		p.Process.Close()
	}
	g.owner, g.target, p.session = nil, "", ""
	g.notify()
}

func (p *managedProcess) Close() {
	g := p.group
	if g == nil {
		p.Process.Close()
		return
	}
	p.releaseSession()
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.probe == p {
		g.probe = nil
		g.notify()
	}
	g.refs--
	if g.refs == 0 {
		g.process.Close()
		g.process = nil
		g.target = ""
	}
}
