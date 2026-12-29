package mcphub

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	layout "github.com/fishioon/aicat/internal/home"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	upstreamStartupTimeout = 10 * time.Second
	httpToolCatalogTimeout = 60 * time.Second
)

var (
	targetNamePattern = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$`)
	toolNamePattern   = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,128}$`)
	slugSeparator     = regexp.MustCompile(`[^a-z0-9.]+`)
)

func validTargetName(name string) bool {
	return len(name) <= 253 && targetNamePattern.MatchString(name)
}

type MCPServiceProbe struct {
	Tailnet *TailnetRoute `json:"tailnet,omitempty"`
	Name    string        `json:"name"`
	Title   string        `json:"title"`
	Tools   []string      `json:"tools"`
}

type MCPServiceState struct {
	Target
	HasToken bool   `json:"hasToken"`
	Ready    bool   `json:"ready"`
	Error    string `json:"error"`
}

type publishedTarget struct {
	network *tailnetPool

	lifetime           context.Context
	cancel             context.CancelFunc
	target             savedTarget
	tools              map[string]*mcp.Tool
	resources          []*mcp.Resource
	instructions       string
	published          []string
	publishedResources []string
	enabled            atomic.Bool
}

type upstreamConn struct {
	allowURL bool
	pub      *publishedTarget
	session  *mcp.ClientSession
	close    func()
}

type targetSlot struct {
	mu   sync.Mutex
	conn *upstreamConn
}

type clientPool struct {
	mu     sync.Mutex
	closed bool
	slots  map[string]*targetSlot
}

type Gateway struct {
	// PresentURL is set before Start. Only authenticated private calls have a presenter.
	PresentURL  func(context.Context) func(string) error
	home        string
	sshRoot     string
	mu          sync.Mutex
	ctx         context.Context
	server      *mcp.Server
	reserved    map[string]bool
	published   map[string]*publishedTarget
	clients     map[*mcp.ServerSession]*clientPool
	failures    map[string]string
	roomHeaders func(context.Context) map[string]string
}

func (g *Gateway) SetRoomHeaders(fn func(context.Context) map[string]string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.roomHeaders = fn
}

func New(home string) *Gateway {
	return &Gateway{
		home:      home,
		sshRoot:   filepath.Join(layout.Cache(home), "ssh-"+rand.Text()),
		published: map[string]*publishedTarget{},
		clients:   map[*mcp.ServerSession]*clientPool{},
		failures:  map[string]string{},
		reserved:  map[string]bool{},
	}
}

func (g *Gateway) Attach(server *mcp.Server, reserved ...string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.server = server
	for _, name := range reserved {
		g.reserved[name] = true
	}
}

func (g *Gateway) Start(ctx context.Context) {
	g.mu.Lock()
	g.ctx = ctx
	targets, err := readTargets(g.home)
	g.mu.Unlock()
	if err != nil {
		return
	}
	var wg sync.WaitGroup
	for _, target := range targets {
		if !target.Enabled || ctx.Err() != nil {
			continue
		}
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			g.mu.Lock()
			if g.ctx != ctx || g.published[name] != nil {
				g.mu.Unlock()
				return
			}
			current, i, err := g.targetsFor(name)
			if err != nil || i < 0 || !current[i].Enabled {
				g.mu.Unlock()
				return
			}
			t := current[i]
			g.mu.Unlock()

			next, err := g.prepare(ctx, ctx, t, "")
			defer next.discard()
			g.mu.Lock()
			defer g.mu.Unlock()
			latest, idx, readErr := g.targetsFor(name)
			if readErr != nil || idx < 0 || !reflect.DeepEqual(latest[idx], t) || g.ctx != ctx || g.published[name] != nil {
				return
			}
			if err != nil {
				g.failures[name] = err.Error()
			} else {
				g.publish(name, next)
			}
		}(target.Name)
	}
	wg.Wait()
}

func (g *Gateway) Stop() {
	g.mu.Lock()
	g.ctx = nil
	for name := range g.published {
		g.withdrawLocked(name)
	}
	pools := make([]*clientPool, 0, len(g.clients))
	for cs, pool := range g.clients {
		pools = append(pools, pool)
		delete(g.clients, cs)
	}
	clear(g.failures)
	g.mu.Unlock()
	_ = os.RemoveAll(g.sshRoot)
	for _, pool := range pools {
		closeClientPool(pool)
	}
}

func (g *Gateway) Run(ctx context.Context) {
	g.Start(ctx)
	<-ctx.Done()
	g.Stop()
}

func targetIndex(targets []savedTarget, name string) int {
	return slices.IndexFunc(targets, func(t savedTarget) bool { return t.Name == name })
}

func (g *Gateway) targetsFor(name string) ([]savedTarget, int, error) {
	targets, err := readTargets(g.home)
	return targets, targetIndex(targets, name), err
}

func (g *Gateway) List() ([]MCPServiceState, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	targets, err := readTargets(g.home)
	if err != nil {
		return nil, err
	}
	out := make([]MCPServiceState, 0, len(targets))
	for _, t := range targets {
		out = append(out, MCPServiceState{Target: t.Target, HasToken: t.Credential != "", Ready: g.published[t.Name] != nil, Error: g.failures[t.Name]})
	}
	return out, nil
}

func (g *Gateway) Instructions() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	names := slices.Sorted(maps.Keys(g.published))
	var parts []string
	for _, name := range names {
		if pub := g.published[name]; pub != nil && pub.enabled.Load() {
			if text := strings.TrimSpace(pub.instructions); text != "" {
				parts = append(parts, "["+name+"]\n"+text)
			}
		}
	}
	return strings.Join(parts, "\n\n")
}

func connectAndDiscover(ctx context.Context, in MCPServiceInput) (*mcp.ClientSession, func(), map[string]*mcp.Tool, []*mcp.Resource, string, error) {
	startupCtx, cancelStartup := context.WithTimeout(ctx, upstreamStartupTimeout)
	defer cancelStartup()
	session, closeSession, err := connect(startupCtx, in, enrollmentHeaders, false)
	if err != nil {
		return nil, nil, nil, nil, "", fmt.Errorf("connect to MCP upstream: %w", err)
	}
	listCtx := startupCtx
	if in.URL != "" {
		var cancelList context.CancelFunc
		listCtx, cancelList = context.WithTimeout(ctx, httpToolCatalogTimeout)
		defer cancelList()
	}
	tools := map[string]*mcp.Tool{}
	for tool, err := range session.Tools(listCtx, nil) {
		if err != nil {
			closeSession()
			return nil, nil, nil, nil, "", fmt.Errorf("list MCP tools: %w", err)
		}
		if tool != nil {
			tools[tool.Name] = tool
		}
	}
	var resources []*mcp.Resource
	var instructions string
	if initRes := session.InitializeResult(); initRes != nil {
		instructions = strings.TrimSpace(initRes.Instructions)
		if initRes.Capabilities != nil && initRes.Capabilities.Resources != nil {
			for res, err := range session.Resources(listCtx, nil) {
				if err != nil {
					break
				}
				if res != nil && res.URI != "" {
					copied := *res
					resources = append(resources, &copied)
				}
			}
		}
	}
	return session, closeSession, tools, resources, instructions, nil
}

func (g *Gateway) Probe(ctx context.Context, in MCPServiceInput) (MCPServiceProbe, error) {
	g.mu.Lock()
	targets, i, err := g.targetsFor(in.Previous)
	g.mu.Unlock()
	if err != nil {
		return MCPServiceProbe{}, err
	}
	if i >= 0 && in.Token == "" && in.URL == targets[i].URL {
		if in.Token, err = readToken(g.home, targets[i].Credential); err != nil {
			return MCPServiceProbe{}, err
		}
	}
	session, closeSession, tools, _, _, err := connectAndDiscover(ctx, in)
	if err != nil {
		return MCPServiceProbe{}, err
	}
	defer closeSession()
	toolsList := slices.Sorted(maps.Keys(tools))
	if toolsList == nil {
		toolsList = []string{}
	}
	route, err := discoverRoute(in.URL, session)
	if err != nil {
		return MCPServiceProbe{}, err
	}
	result := MCPServiceProbe{Tools: toolsList, Tailnet: route}
	if info := session.InitializeResult().ServerInfo; info != nil {
		if result.Title = info.Title; result.Title == "" {
			result.Title = info.Name
		}
		if name := strings.Trim(slugSeparator.ReplaceAllString(strings.ToLower(info.Name), "-"), "-."); validTargetName(name) {
			result.Name = name
			for n := 2; ; n++ {
				if idx := targetIndex(targets, result.Name); idx < 0 || targets[idx].Name == in.Previous {
					break
				}
				result.Name = fmt.Sprintf("%s-%d", name, n)
			}
		}
	}
	return result, nil
}

func (g *Gateway) Save(ctx context.Context, in MCPServiceInput) error {
	if err := validateConnection(in); err != nil {
		return err
	}
	if !validTargetName(in.Name) {
		return errors.New("invalid MCP target name")
	}
	if len(in.Tools) == 0 && in.Tailnet == nil && in.Enabled {
		return errors.New("select at least one MCP tool")
	}
	g.mu.Lock()
	targets, index, err := g.targetsFor(in.Previous)
	baseCtx := g.ctx
	g.mu.Unlock()
	if err != nil {
		return err
	}
	if in.Previous != "" && index < 0 {
		return errors.New("MCP target no longer exists")
	}
	if i := targetIndex(targets, in.Name); i >= 0 && i != index {
		return errors.New("MCP target name is already in use")
	}
	target := savedTarget{Target: Target{Name: in.Name, URL: in.URL, Command: in.Command, Args: in.Args, Tools: in.Tools, Tailnet: in.Tailnet, Enabled: in.Enabled}}
	if index >= 0 && targets[index].URL == in.URL {
		target.Credential = targets[index].Credential
	}
	var next *publishedTarget
	if target.Enabled && baseCtx != nil && baseCtx.Err() == nil {
		if next, err = g.prepare(ctx, baseCtx, target, in.Token); err != nil {
			return err
		}
	}
	defer next.discard()
	var cleanup func()
	defer func() {
		if cleanup != nil {
			cleanup()
		}
	}()
	g.mu.Lock()
	defer g.mu.Unlock()
	targets, index, err = g.targetsFor(in.Previous)
	if err != nil {
		return err
	}
	if in.Previous != "" && index < 0 {
		return errors.New("MCP target no longer exists")
	}
	if i := targetIndex(targets, in.Name); i >= 0 && i != index {
		return errors.New("MCP target name is already in use")
	}
	if index >= 0 && targets[index].URL == in.URL {
		target.Credential = targets[index].Credential
	}
	if g.ctx == nil || g.ctx.Err() != nil {
		next = nil
	}
	cleanup, err = g.commitTargetLocked(targets, index, target, in.Token, next)
	return err
}

func (g *Gateway) commitTargetLocked(targets []savedTarget, index int, target savedTarget, token string, next *publishedTarget) (func(), error) {
	var old savedTarget
	if index >= 0 {
		old = targets[index]
	}
	created := ""
	var err error
	if token != "" {
		if created, err = storeToken(g.home, token); err != nil {
			return nil, err
		}
		target.Credential = created
	}
	if next != nil {
		next.target = target
	}
	if index >= 0 {
		targets[index] = target
	} else {
		targets = append(targets, target)
	}
	if err = writeTargets(g.home, targets); err != nil {
		removeToken(g.home, created)
		return nil, err
	}
	if old.Credential != target.Credential {
		removeToken(g.home, old.Credential)
	}
	cleanup := g.withdrawLocked(old.Name)
	if next != nil {
		g.publish(target.Name, next)
	}
	return cleanup, nil
}

func (g *Gateway) SetEnabled(ctx context.Context, name string, enabled bool) error {
	g.mu.Lock()
	targets, i, err := g.targetsFor(name)
	baseCtx := g.ctx
	alreadyLive := g.published[name] != nil
	g.mu.Unlock()
	if err != nil {
		return err
	}
	if i < 0 {
		return errors.New("MCP target no longer exists")
	}
	target := targets[i]
	target.Enabled = enabled
	var next *publishedTarget
	if enabled && !alreadyLive && baseCtx != nil && baseCtx.Err() == nil {
		if next, err = g.prepare(ctx, baseCtx, target, ""); err != nil {
			return err
		}
	}
	defer next.discard()
	var cleanup func()
	defer func() {
		if cleanup != nil {
			cleanup()
		}
	}()
	g.mu.Lock()
	defer g.mu.Unlock()
	targets, i, err = g.targetsFor(name)
	if err != nil {
		return err
	}
	if i < 0 {
		return errors.New("MCP target no longer exists")
	}
	targets[i].Enabled = enabled
	if enabled && !reflect.DeepEqual(targets[i], target) {
		return errors.New("MCP target changed")
	}
	if enabled && g.published[name] != nil {
		return writeTargets(g.home, targets)
	}
	if g.ctx == nil || g.ctx.Err() != nil {
		next = nil
	}
	cleanup, err = g.commitTargetLocked(targets, i, targets[i], "", next)
	return err
}

func (g *Gateway) Delete(name string) error {
	var cleanup func()
	defer func() {
		if cleanup != nil {
			cleanup()
		}
	}()
	g.mu.Lock()
	defer g.mu.Unlock()
	targets, i, err := g.targetsFor(name)
	if err != nil || i < 0 {
		return err
	}
	ref := targets[i].Credential
	if err = writeTargets(g.home, slices.Delete(targets, i, i+1)); err != nil {
		return err
	}
	cleanup = g.withdrawLocked(name)
	removeToken(g.home, ref)
	return nil
}

func (g *Gateway) prepare(ctx, baseCtx context.Context, target savedTarget, token string) (*publishedTarget, error) {
	if len(target.Tools) == 0 && target.Tailnet == nil {
		return nil, errors.New("select at least one MCP tool")
	}
	g.mu.Lock()
	hasServer := g.server != nil
	reserved := maps.Clone(g.reserved)
	g.mu.Unlock()
	if !hasServer {
		return nil, errors.New("local MCP endpoint is unavailable")
	}
	var err error
	if token == "" {
		if token, err = readToken(g.home, target.Credential); err != nil {
			return nil, err
		}
	}
	ctx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(baseCtx, cancel)
	defer func() { stop(); cancel() }()
	t := target.Target
	session, closeSession, tools, resources, instructions, err := connectAndDiscover(ctx, MCPServiceInput{URL: t.URL, Command: t.Command, Args: t.Args, Token: token})
	if err != nil {
		return nil, err
	}
	keep := false
	defer func() {
		if !keep {
			closeSession()
		}
	}()
	if t.Tailnet != nil {
		route, err := discoverRoute(t.URL, session)
		if err != nil || !reflect.DeepEqual(route, t.Tailnet) {
			return nil, errors.New("MCP tailnet changed, test and confirm its route again")
		}
	}
	next := &publishedTarget{target: target, tools: map[string]*mcp.Tool{}, resources: resources, instructions: instructions}
	for _, original := range t.Tools {
		fullName := t.Name + "_" + original
		tool := tools[original]
		if tool == nil || !toolNamePattern.MatchString(fullName) || reserved[fullName] {
			return nil, fmt.Errorf("cannot expose MCP tool %q", fullName)
		}
		exported := *tool
		exported.Name = fullName
		schema, err := publicSchema(tool.InputSchema)
		if err != nil {
			return nil, fmt.Errorf("MCP tool %q: %w", fullName, err)
		}
		exported.InputSchema = schema
		next.tools[original] = &exported
	}
	if t.Tailnet != nil {
		keep = true
		next.network = &tailnetPool{session: session, closeSession: closeSession, control: t.Tailnet.ControlURL, root: layout.Tailnet(g.home), service: t.Name + "\x00" + t.URL}
	}
	return next, nil
}

func (p *publishedTarget) discard() {
	if p != nil && p.lifetime == nil && p.network != nil {
		p.network.closeSession()
	}
}

func (g *Gateway) publish(name string, next *publishedTarget) {
	next.lifetime, next.cancel = context.WithCancel(g.ctx)
	next.enabled.Store(true)
	g.published[name] = next
	delete(g.failures, name)
	for original, tool := range next.tools {
		g.server.AddTool(tool, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			if !next.enabled.Load() {
				return nil, errors.New("MCP target is disabled")
			}
			conn, err := g.getOrConnect(ctx, req.Session, name, next)
			if err != nil {
				return nil, err
			}
			result, err := conn.session.CallTool(ctx, &mcp.CallToolParams{Name: original, Arguments: req.Params.Arguments})
			if err != nil || result == nil || (!result.NeedsInput() && result.InputRequests == nil) {
				return result, err
			}
			return g.presentInput(ctx, name, result)
		})
		next.published = append(next.published, tool.Name)
	}
	for _, res := range next.resources {
		uri := res.URI
		g.server.AddResource(res, func(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
			if !next.enabled.Load() {
				return nil, errors.New("MCP target is disabled")
			}
			conn, err := g.getOrConnect(ctx, req.Session, name, next)
			if err != nil {
				return nil, err
			}
			return conn.session.ReadResource(ctx, &mcp.ReadResourceParams{URI: uri})
		})
		next.publishedResources = append(next.publishedResources, uri)
	}
}

func (g *Gateway) getOrConnect(callCtx context.Context, cs *mcp.ServerSession, name string, pub *publishedTarget) (*upstreamConn, error) {
	if cs == nil {
		return nil, errors.New("MCP client session is required")
	}
	g.mu.Lock()
	baseCtx := g.ctx
	roomHeaders := g.roomHeaders
	if baseCtx == nil || baseCtx.Err() != nil || !pub.enabled.Load() || g.published[name] != pub {
		g.mu.Unlock()
		return nil, errors.New("MCP target is disabled")
	}
	pool := g.clients[cs]
	if pool == nil {
		pool = &clientPool{slots: map[string]*targetSlot{}}
		g.clients[cs] = pool
		go g.watchClient(cs)
	}
	target := pub.target
	g.mu.Unlock()

	pool.mu.Lock()
	if pool.closed {
		pool.mu.Unlock()
		return nil, errors.New("MCP client session is closed")
	}
	slot := pool.slots[name]
	if slot == nil {
		slot = &targetSlot{}
		pool.slots[name] = slot
	}
	pool.mu.Unlock()

	slot.mu.Lock()
	defer slot.mu.Unlock()
	allowURL := g.PresentURL != nil && g.PresentURL(callCtx) != nil
	if slot.conn != nil {
		if slot.conn.pub == pub && slot.conn.allowURL == allowURL {
			return slot.conn, nil
		}
		old := slot.conn
		slot.conn = nil
		go old.close()
	}
	token, err := readToken(g.home, target.Credential)
	if err != nil {
		return nil, err
	}
	startupCtx, cancel := context.WithTimeout(context.WithoutCancel(callCtx), upstreamStartupTimeout)
	stop := context.AfterFunc(baseCtx, cancel)
	defer func() { stop(); cancel() }()
	session, closeSession, err := connect(startupCtx, MCPServiceInput{
		URL:     target.URL,
		Command: target.Command,
		Args:    target.Args,
		Token:   token,
	}, roomHeaders, allowURL)
	if err != nil {
		return nil, fmt.Errorf("connect to MCP upstream: %w", err)
	}
	var closeOnce sync.Once
	closeFn := func() { closeOnce.Do(closeSession) }
	pool.mu.Lock()
	closed := pool.closed
	pool.mu.Unlock()
	if closed || !pub.enabled.Load() {
		closeFn()
		return nil, errors.New("MCP target is disabled")
	}
	conn := &upstreamConn{allowURL: allowURL, pub: pub, session: session, close: closeFn}
	slot.conn = conn
	go watchUpstream(slot, conn)
	return conn, nil
}

func (g *Gateway) watchClient(cs *mcp.ServerSession) {
	_ = cs.Wait()
	g.mu.Lock()
	pool := g.clients[cs]
	delete(g.clients, cs)
	g.mu.Unlock()
	if pool != nil {
		closeClientPool(pool)
	}
}

func watchUpstream(slot *targetSlot, conn *upstreamConn) {
	_ = conn.session.Wait()
	slot.mu.Lock()
	if slot.conn == conn {
		slot.conn = nil
	}
	slot.mu.Unlock()
	conn.close()
}

func closeClientPool(pool *clientPool) {
	pool.mu.Lock()
	pool.closed = true
	slots := make([]*targetSlot, 0, len(pool.slots))
	for name, slot := range pool.slots {
		slots = append(slots, slot)
		delete(pool.slots, name)
	}
	pool.mu.Unlock()
	for _, slot := range slots {
		slot.mu.Lock()
		conn := slot.conn
		slot.conn = nil
		slot.mu.Unlock()
		if conn != nil {
			conn.close()
		}
	}
}

func (g *Gateway) withdrawLocked(name string) func() {
	delete(g.failures, name)
	old := g.published[name]
	if old == nil {
		return nil
	}
	old.enabled.Store(false)
	old.cancel()
	if old.network != nil {
		old.network.close()
	}
	g.server.RemoveTools(old.published...)
	if len(old.publishedResources) > 0 {
		g.server.RemoveResources(old.publishedResources...)
	}
	delete(g.published, name)
	pools := make([]*clientPool, 0, len(g.clients))
	for _, pool := range g.clients {
		pools = append(pools, pool)
	}
	return func() {
		for _, pool := range pools {
			pool.mu.Lock()
			slot := pool.slots[name]
			pool.mu.Unlock()
			if slot == nil {
				continue
			}
			slot.mu.Lock()
			conn := slot.conn
			if conn != nil && conn.pub == old {
				slot.conn = nil
			} else {
				conn = nil
			}
			slot.mu.Unlock()
			if conn != nil {
				conn.close()
			}
		}
	}
}

func publicSchema(value any) (map[string]any, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	var schema map[string]any
	if err = json.Unmarshal(raw, &schema); err != nil {
		return nil, err
	}
	if schema["type"] != "object" {
		return nil, errors.New("input schema must be an object")
	}
	stripHeaderAnnotations(schema)
	return schema, nil
}

func stripHeaderAnnotations(schema map[string]any) {
	delete(schema, "x-mcp-header")
	if properties, ok := schema["properties"].(map[string]any); ok {
		for _, property := range properties {
			if child, ok := property.(map[string]any); ok {
				stripHeaderAnnotations(child)
			}
		}
	}
}
