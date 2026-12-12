package mcphub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

var targetNamePattern = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$`)
var toolNamePattern = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,128}$`)
var slugSeparator = regexp.MustCompile(`[^a-z0-9.]+`)

func validTargetName(name string) bool {
	return len(name) <= 253 && targetNamePattern.MatchString(name)
}

type MCPServiceProbe struct {
	Name  string   `json:"name"`
	Title string   `json:"title"`
	Tools []string `json:"tools"`
}

type MCPServiceState struct {
	Target
	HasToken bool   `json:"hasToken"`
	Ready    bool   `json:"ready"`
	Error    string `json:"error"`
}

type upstream struct {
	session   *mcp.ClientSession
	close     func()
	tools     map[string]*mcp.Tool
	published []string
	enabled   atomic.Bool
}

type Gateway struct {
	home     string
	mu       sync.Mutex
	ctx      context.Context
	server   *mcp.Server
	reserved map[string]bool
	live     map[string]*upstream
	failures map[string]string
}

func New(home string) *Gateway {
	return &Gateway{home: home, live: map[string]*upstream{}, failures: map[string]string{}, reserved: map[string]bool{}}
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
	for _, target := range targets {
		if !target.Enabled || ctx.Err() != nil {
			continue
		}
		g.mu.Lock()
		if g.ctx == ctx && g.live[target.Name] == nil {
			current, err := readTargets(g.home)
			if err == nil {
				if i := targetIndex(current, target.Name); i >= 0 && current[i].Enabled {
					next, err := g.prepare(ctx, current[i], "")
					if err != nil {
						g.failures[target.Name] = err.Error()
					} else {
						g.publish(target.Name, next)
					}
				}
			}
		}
		g.mu.Unlock()
	}
}

func (g *Gateway) Stop() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ctx = nil
	for name := range g.live {
		g.withdraw(name)
	}
	clear(g.failures)
}

func (g *Gateway) Run(ctx context.Context) {
	g.Start(ctx)
	<-ctx.Done()
	g.Stop()
}

func targetIndex(targets []savedTarget, name string) int {
	return slices.IndexFunc(targets, func(t savedTarget) bool { return t.Name == name })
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
		out = append(out, MCPServiceState{Target: t.Target, HasToken: t.Credential != "", Ready: g.live[t.Name] != nil, Error: g.failures[t.Name]})
	}
	return out, nil
}

const (
	upstreamStartupTimeout = 10 * time.Second
	httpToolCatalogTimeout = 60 * time.Second
)

func connectAndListTools(ctx context.Context, in MCPServiceInput) (*mcp.ClientSession, func(), map[string]*mcp.Tool, error) {
	startupCtx, cancelStartup := context.WithTimeout(ctx, upstreamStartupTimeout)
	defer cancelStartup()
	session, closeSession, err := connect(startupCtx, in)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("connect to MCP upstream: %w", err)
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
			return nil, nil, nil, fmt.Errorf("list MCP tools: %w", err)
		}
		if tool != nil {
			tools[tool.Name] = tool
		}
	}
	return session, closeSession, tools, nil
}

func (g *Gateway) Probe(ctx context.Context, in MCPServiceInput) (MCPServiceProbe, error) {
	g.mu.Lock()
	targets, err := readTargets(g.home)
	g.mu.Unlock()
	if err != nil {
		return MCPServiceProbe{}, err
	}
	if i := targetIndex(targets, in.Previous); i >= 0 && in.Token == "" && in.URL == targets[i].URL {
		in.Token, err = readToken(g.home, targets[i].Credential)
		if err != nil {
			return MCPServiceProbe{}, err
		}
	}
	session, closeSession, tools, err := connectAndListTools(ctx, in)
	if err != nil {
		return MCPServiceProbe{}, err
	}
	defer closeSession()
	result := MCPServiceProbe{Tools: make([]string, 0, len(tools))}
	info := session.InitializeResult().ServerInfo
	if info != nil {
		result.Title = info.Title
		if result.Title == "" {
			result.Title = info.Name
		}
		result.Name = slugSeparator.ReplaceAllString(strings.ToLower(info.Name), "-")
		result.Name = strings.Trim(result.Name, "-.")
		if !validTargetName(result.Name) {
			result.Name = ""
		}
	}
	if result.Name != "" {
		base := result.Name
		for n := 2; ; n++ {
			i := targetIndex(targets, result.Name)
			if i < 0 || targets[i].Name == in.Previous {
				break
			}
			result.Name = fmt.Sprintf("%s-%d", base, n)
		}
	}
	for name := range tools {
		result.Tools = append(result.Tools, name)
	}
	slices.Sort(result.Tools)
	return result, nil
}

func (g *Gateway) Save(ctx context.Context, in MCPServiceInput) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if err := validateConnection(in); err != nil {
		return err
	}
	if !validTargetName(in.Name) {
		return errors.New("invalid MCP target name")
	}
	if len(in.Tools) == 0 && in.Enabled {
		return errors.New("select at least one MCP tool")
	}
	targets, index, err := g.targetsFor(in.Previous)
	if err != nil {
		return err
	}
	if in.Previous != "" && index < 0 {
		return errors.New("MCP target no longer exists")
	}
	if i := targetIndex(targets, in.Name); i >= 0 && i != index {
		return errors.New("MCP target name is already in use")
	}
	target := savedTarget{Target: in.target()}
	if index >= 0 && targets[index].URL == in.URL {
		target.Credential = targets[index].Credential
	}
	return g.saveTarget(ctx, targets, index, target, in.Token)
}

func (g *Gateway) targetsFor(name string) ([]savedTarget, int, error) {
	targets, err := readTargets(g.home)
	return targets, targetIndex(targets, name), err
}

// The old connection and credential stay in use until the new configuration is saved.
func (g *Gateway) saveTarget(ctx context.Context, targets []savedTarget, index int, target savedTarget, token string) error {
	var next *upstream
	var err error
	if target.Enabled && g.ctx != nil && g.ctx.Err() == nil {
		next, err = g.prepare(ctx, target, token)
		if err != nil {
			return err
		}
	}
	var old savedTarget
	if index >= 0 {
		old = targets[index]
	}
	created := ""
	if token != "" {
		created, err = storeToken(g.home, token)
		if err != nil {
			if next != nil {
				next.close()
			}
			return err
		}
		target.Credential = created
	}
	if index >= 0 {
		targets[index] = target
	} else {
		targets = append(targets, target)
	}
	if err = writeTargets(g.home, targets); err != nil {
		if next != nil {
			next.close()
		}
		removeToken(g.home, created)
		return err
	}
	if old.Credential != target.Credential {
		removeToken(g.home, old.Credential)
	}
	g.withdraw(old.Name)
	if next != nil {
		g.publish(target.Name, next)
	}
	return nil
}

func (g *Gateway) SetEnabled(ctx context.Context, name string, enabled bool) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	targets, i, err := g.targetsFor(name)
	if err != nil {
		return err
	}
	if i < 0 {
		return errors.New("MCP target no longer exists")
	}
	targets[i].Enabled = enabled
	if enabled && g.live[name] != nil {
		return writeTargets(g.home, targets)
	}
	return g.saveTarget(ctx, targets, i, targets[i], "")
}

func (g *Gateway) Delete(name string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	targets, i, err := g.targetsFor(name)
	if err != nil {
		return err
	}
	if i < 0 {
		return nil
	}
	ref := targets[i].Credential
	if err = writeTargets(g.home, slices.Delete(targets, i, i+1)); err != nil {
		return err
	}
	g.withdraw(name)
	removeToken(g.home, ref)
	return nil
}

func (g *Gateway) prepare(ctx context.Context, target savedTarget, token string) (*upstream, error) {
	if len(target.Tools) == 0 {
		return nil, errors.New("select at least one MCP tool")
	}
	if g.server == nil {
		return nil, errors.New("local MCP endpoint is unavailable")
	}
	var err error
	if token == "" {
		token, err = readToken(g.home, target.Credential)
		if err != nil {
			return nil, err
		}
	}
	ctx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(g.ctx, cancel)
	defer func() { stop(); cancel() }()
	t := target.Target
	s, closeSession, tools, err := connectAndListTools(ctx, MCPServiceInput{URL: t.URL, Command: t.Command, Args: t.Args, Token: token})
	if err != nil {
		return nil, err
	}
	next := &upstream{session: s, close: closeSession, tools: map[string]*mcp.Tool{}}
	for _, original := range t.Tools {
		fullName := t.Name + "_" + original
		tool := tools[original]
		if tool == nil || !toolNamePattern.MatchString(fullName) || g.reserved[fullName] {
			closeSession()
			return nil, fmt.Errorf("cannot expose MCP tool %q", fullName)
		}
		exported := *tool
		exported.Name = fullName
		schema, err := publicSchema(tool.InputSchema)
		if err != nil {
			closeSession()
			return nil, fmt.Errorf("MCP tool %q: %w", fullName, err)
		}
		exported.InputSchema = schema
		next.tools[original] = &exported
	}
	return next, nil
}

func (g *Gateway) publish(name string, next *upstream) {
	next.enabled.Store(true)
	g.live[name] = next
	delete(g.failures, name)
	for original, tool := range next.tools {
		g.server.AddTool(tool, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			if !next.enabled.Load() {
				return nil, errors.New("MCP target is disabled")
			}
			return next.session.CallTool(ctx, &mcp.CallToolParams{Name: original, Arguments: req.Params.Arguments})
		})
		next.published = append(next.published, tool.Name)
	}
	go func() {
		_ = next.session.Wait()
		g.mu.Lock()
		defer g.mu.Unlock()
		if g.live[name] == next {
			g.withdraw(name)
			g.failures[name] = "MCP connection closed"
		}
	}()
}

func (g *Gateway) withdraw(name string) {
	delete(g.failures, name)
	if old := g.live[name]; old != nil {
		old.enabled.Store(false)
		g.server.RemoveTools(old.published...)
		delete(g.live, name)
		old.close()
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
