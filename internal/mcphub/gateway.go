package mcphub

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	upstreamStartupTimeout   = 10 * time.Second
	httpToolCatalogTimeout   = 60 * time.Second
	interactiveOAuthTimeout  = 2 * time.Minute
	pendingOAuthTTL          = 15 * time.Minute
)

var targetNamePattern = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$`)
var toolNamePattern = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,128}$`)
var slugSeparator = regexp.MustCompile(`[^a-z0-9.]+`)

func validTargetName(name string) bool {
	return len(name) <= 253 && targetNamePattern.MatchString(name)
}

func suggestTargetName(title, fallback string) string {
	raw := strings.ToLower(strings.TrimSpace(title))
	if raw == "" {
		raw = strings.ToLower(strings.TrimSpace(fallback))
	}
	slug := strings.Trim(slugSeparator.ReplaceAllString(raw, "-"), "-.")
	for strings.Contains(slug, "..") {
		slug = strings.ReplaceAll(slug, "..", ".")
	}
	slug = strings.Trim(slug, "-.")
	if len(slug) > 64 {
		slug = strings.Trim(slug[:64], "-.")
	}
	if validTargetName(slug) {
		return slug
	}
	return "mcp"
}

type MCPServiceProbe struct {
	Name           string   `json:"name"`
	Title          string   `json:"title"`
	Tools          []string `json:"tools"`
	Auth           string   `json:"auth"`
	OAuthSessionID string   `json:"oauthSessionId,omitempty"`
}

type MCPServiceState struct {
	Target
	HasToken    bool     `json:"hasToken"`
	HasOAuth    bool     `json:"hasOAuth"`
	EnvKeys     []string `json:"envKeys"`
	Ready       bool     `json:"ready"`
	NeedsReauth bool     `json:"needsReauth"`
	Error       string   `json:"error"`
}

type pendingOAuthEntry struct {
	state     *OAuthState
	createdAt time.Time
}

type upstream struct {
	session   *mcp.ClientSession
	close     func()
	tools     map[string]*mcp.Tool
	catalog   []string
	published []string
	enabled   atomic.Bool
}

type reconnectCall struct {
	done chan struct{}
	up   *upstream
	err  error
}

type Gateway struct {
	home         string
	mu           sync.Mutex
	ctx          context.Context
	server       *mcp.Server
	reserved     map[string]bool
	live         map[string]*upstream
	failures     map[string]string
	needsReauth  map[string]bool
	reconnecting map[string]*reconnectCall
	pendingOAuth map[string]pendingOAuthEntry
	onChange     func()
}

func New(home string) *Gateway {
	return &Gateway{
		home:         home,
		live:         map[string]*upstream{},
		failures:     map[string]string{},
		needsReauth:  map[string]bool{},
		reconnecting: map[string]*reconnectCall{},
		pendingOAuth: map[string]pendingOAuthEntry{},
		reserved:     map[string]bool{},
	}
}

func (g *Gateway) OnChange(fn func()) {
	g.mu.Lock()
	g.onChange = fn
	g.mu.Unlock()
}

func (g *Gateway) notifyChange() {
	g.mu.Lock()
	fn := g.onChange
	g.mu.Unlock()
	if fn != nil {
		fn()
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
		t := target.clone()
		wg.Add(1)
		go func() {
			defer wg.Done()
			next, err := g.prepareTarget(ctx, t, false)
			g.mu.Lock()
			if g.ctx != ctx || ctx.Err() != nil {
				g.mu.Unlock()
				if next != nil {
					next.close()
				}
				return
			}
			if g.live[t.Name] != nil {
				g.mu.Unlock()
				if next != nil {
					next.close()
				}
				return
			}
			if err != nil {
				g.setFailureLocked(t.Name, err)
			} else if conflictErr := g.checkPublishedConflictLocked(t.Name, next.tools); conflictErr != nil {
				next.close()
				g.setFailureLocked(t.Name, conflictErr)
			} else {
				g.publishLocked(t.Name, next)
			}
			g.mu.Unlock()
			g.notifyChange()
		}()
	}
	wg.Wait()
}

func (g *Gateway) Stop() {
	g.mu.Lock()
	g.ctx = nil
	for name := range g.live {
		g.withdrawLocked(name)
	}
	clear(g.failures)
	clear(g.needsReauth)
	g.mu.Unlock()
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
		hasOAuth := t.OAuth != nil && (t.OAuth.AccessToken != "" || t.OAuth.RefreshToken != "")
		out = append(out, MCPServiceState{
			Target:      t.Target,
			HasToken:    t.Token != "",
			HasOAuth:    hasOAuth,
			EnvKeys:     envKeys(t.Env),
			Ready:       g.live[t.Name] != nil && g.failures[t.Name] == "",
			NeedsReauth: g.needsReauth[t.Name],
			Error:       g.failures[t.Name],
		})
	}
	return out, nil
}

func connectAndListTools(ctx context.Context, spec connectSpec) (*mcp.ClientSession, func(), map[string]*mcp.Tool, error) {
	startupTimeout := upstreamStartupTimeout
	if spec.Interactive && spec.Auth == AuthOAuth {
		startupTimeout = interactiveOAuthTimeout
	}
	startupCtx, cancelStartup := context.WithTimeout(ctx, startupTimeout)
	defer cancelStartup()
	session, closeSession, err := connect(startupCtx, spec)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("connect to MCP upstream: %w", err)
	}
	listCtx := startupCtx
	if spec.URL != "" {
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

func (g *Gateway) mergeEnv(existing map[string]string, patch map[string]string, removeKeys []string) map[string]string {
	merged := map[string]string{}
	maps.Copy(merged, existing)
	for _, key := range removeKeys {
		delete(merged, strings.TrimSpace(key))
	}
	for k, v := range patch {
		k = strings.TrimSpace(k)
		if k == "" {
			continue
		}
		merged[k] = v
	}
	return cleanEnv(merged)
}

func (g *Gateway) storePendingOAuth(state *OAuthState) string {
	if state == nil {
		return ""
	}
	var b [16]byte
	_, _ = rand.Read(b[:])
	id := hex.EncodeToString(b[:])
	now := time.Now()
	g.mu.Lock()
	for k, v := range g.pendingOAuth {
		if now.Sub(v.createdAt) > pendingOAuthTTL {
			delete(g.pendingOAuth, k)
		}
	}
	g.pendingOAuth[id] = pendingOAuthEntry{state: state.clone(), createdAt: now}
	g.mu.Unlock()
	return id
}

func (g *Gateway) takePendingOAuth(id string) *OAuthState {
	if id == "" {
		return nil
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	entry, ok := g.pendingOAuth[id]
	if !ok {
		return nil
	}
	delete(g.pendingOAuth, id)
	if time.Since(entry.createdAt) > pendingOAuthTTL {
		return nil
	}
	return entry.state.clone()
}

func (g *Gateway) peekPendingOAuth(id string) *OAuthState {
	if id == "" {
		return nil
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	entry, ok := g.pendingOAuth[id]
	if !ok || time.Since(entry.createdAt) > pendingOAuthTTL {
		return nil
	}
	return entry.state.clone()
}

func (g *Gateway) persistOAuthUpdate(name string, nextState *OAuthState) {
	if name == "" || nextState == nil {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	targets, err := readTargets(g.home)
	if err != nil {
		return
	}
	i := targetIndex(targets, name)
	if i < 0 {
		return
	}
	targets[i].OAuth = nextState.clone()
	_ = writeTargets(g.home, targets)
}

func (g *Gateway) Probe(ctx context.Context, in MCPServiceInput) (MCPServiceProbe, error) {
	g.mu.Lock()
	targets, err := readTargets(g.home)
	g.mu.Unlock()
	if err != nil {
		return MCPServiceProbe{}, err
	}
	var existing *savedTarget
	if i := targetIndex(targets, in.Previous); i >= 0 {
		cp := targets[i].clone()
		existing = &cp
	}
	token := in.Token
	if existing != nil && token == "" && !in.ClearToken && in.URL == existing.URL {
		token = existing.Token
	}
	var oauthState *OAuthState
	if in.OAuthSessionID != "" {
		oauthState = g.peekPendingOAuth(in.OAuthSessionID)
	}
	if oauthState == nil && existing != nil && in.URL == existing.URL {
		oauthState = existing.OAuth.clone()
	}
	authMode := normalizeAuth(in.Auth, in.URL, token, oauthState)
	var env map[string]string
	if existing != nil && in.Command != "" {
		env = g.mergeEnv(existing.Env, in.Env, in.RemoveEnvKeys)
	} else {
		env = cleanEnv(in.Env)
	}
	var capturedOAuth *OAuthState
	var captureMu sync.Mutex
	spec := connectSpec{
		URL:         in.URL,
		Command:     in.Command,
		Args:        in.Args,
		Auth:        authMode,
		Token:       token,
		Env:         env,
		OAuth:       oauthState,
		Interactive: authMode == AuthOAuth,
		OnOAuthUpdate: func(s *OAuthState) {
			captureMu.Lock()
			capturedOAuth = s.clone()
			captureMu.Unlock()
		},
	}
	session, closeSession, tools, err := connectAndListTools(ctx, spec)
	if err != nil {
		return MCPServiceProbe{}, err
	}
	defer closeSession()
	result := MCPServiceProbe{
		Tools: make([]string, 0, len(tools)),
		Auth:  authMode,
	}
	if initRes := session.InitializeResult(); initRes != nil && initRes.ServerInfo != nil {
		info := initRes.ServerInfo
		result.Title = info.Title
		if result.Title == "" {
			result.Title = info.Name
		}
		result.Name = suggestTargetName(info.Name, info.Title)
	} else {
		result.Name = suggestTargetName(in.Name, in.Command)
	}
	for name := range tools {
		result.Tools = append(result.Tools, name)
	}
	sort.Strings(result.Tools)
	captureMu.Lock()
	finalOAuth := capturedOAuth
	captureMu.Unlock()
	if finalOAuth != nil {
		result.OAuthSessionID = g.storePendingOAuth(finalOAuth)
	} else if in.OAuthSessionID != "" {
		result.OAuthSessionID = in.OAuthSessionID
	}
	return result, nil
}

func (g *Gateway) Save(ctx context.Context, in MCPServiceInput) error {
	if !validTargetName(in.Name) {
		return errors.New("invalid MCP target name")
	}
	selectedTools := dedupeSorted(in.Tools)
	if len(selectedTools) == 0 {
		return errors.New("select at least one MCP tool")
	}
	g.mu.Lock()
	targets, err := readTargets(g.home)
	runningCtx := g.ctx
	g.mu.Unlock()
	if err != nil {
		return err
	}
	index := -1
	if in.Previous != "" {
		index = targetIndex(targets, in.Previous)
		if index < 0 {
			return errors.New("MCP target no longer exists")
		}
	}
	for i, existing := range targets {
		if i != index && existing.Name == in.Name {
			return errors.New("duplicate MCP target name")
		}
	}
	var prev *savedTarget
	if index >= 0 {
		cp := targets[index].clone()
		prev = &cp
	}
	token := in.Token
	if prev != nil && token == "" && !in.ClearToken && in.URL == prev.URL {
		token = prev.Token
	}
	if in.URL == "" {
		token = ""
	}
	var oauthState *OAuthState
	if pending := g.takePendingOAuth(in.OAuthSessionID); pending != nil {
		oauthState = pending
	} else if prev != nil && in.URL == prev.URL {
		oauthState = prev.OAuth.clone()
	}
	authMode := normalizeAuth(in.Auth, in.URL, token, oauthState)
	if authMode != AuthBearer {
		token = ""
	}
	if authMode != AuthOAuth {
		oauthState = nil
	}
	var env map[string]string
	if in.Command != "" {
		var prevEnv map[string]string
		if prev != nil {
			prevEnv = prev.Env
		}
		env = g.mergeEnv(prevEnv, in.Env, in.RemoveEnvKeys)
	}
	catalog := dedupeSorted(in.CatalogTools)
	if len(catalog) == 0 && prev != nil && prev.URL == in.URL && prev.Command == in.Command && slices.Equal(prev.Args, in.Args) {
		catalog = slices.Clone(prev.CatalogTools)
	}
	if len(catalog) == 0 {
		catalog = slices.Clone(selectedTools)
	}
	candidate := savedTarget{
		Target: Target{
			Name:         in.Name,
			URL:          in.URL,
			Command:      in.Command,
			Args:         slices.Clone(in.Args),
			Auth:         authMode,
			Tools:        selectedTools,
			CatalogTools: catalog,
			Enabled:      in.Enabled,
		},
		Token: token,
		Env:   env,
		OAuth: oauthState,
	}
	if err := validateConnection(connectSpec{
		URL:     candidate.URL,
		Command: candidate.Command,
		Args:    candidate.Args,
		Auth:    candidate.Auth,
		Token:   candidate.Token,
		Env:     candidate.Env,
		OAuth:   candidate.OAuth,
	}); err != nil {
		return err
	}
	var next *upstream
	if candidate.Enabled && runningCtx != nil && runningCtx.Err() == nil {
		var err error
		next, err = g.prepareTarget(ctx, candidate, false)
		if err != nil {
			return err
		}
		if len(next.catalog) > 0 {
			candidate.CatalogTools = slices.Clone(next.catalog)
		}
	}
	g.mu.Lock()
	defer func() {
		g.mu.Unlock()
		g.notifyChange()
	}()
	targets, err = readTargets(g.home)
	if err != nil {
		if next != nil {
			next.close()
		}
		return err
	}
	index = -1
	if in.Previous != "" {
		index = targetIndex(targets, in.Previous)
	}
	for i, existing := range targets {
		if i != index && existing.Name == in.Name {
			if next != nil {
				next.close()
			}
			return errors.New("duplicate MCP target name")
		}
	}
	if next != nil {
		exclude := in.Name
		if in.Previous != "" {
			exclude = in.Previous
		}
		if err := g.checkPublishedConflictLocked(exclude, next.tools); err != nil {
			next.close()
			return err
		}
	}
	if index >= 0 {
		targets[index] = candidate
	} else {
		targets = append(targets, candidate)
	}
	if err := writeTargets(g.home, targets); err != nil {
		if next != nil {
			next.close()
		}
		return err
	}
	if in.Previous != "" && in.Previous != in.Name {
		g.withdrawLocked(in.Previous)
	}
	g.withdrawLocked(in.Name)
	if next != nil {
		g.publishLocked(in.Name, next)
	}
	return nil
}

func (g *Gateway) SetEnabled(ctx context.Context, name string, enabled bool) error {
	g.mu.Lock()
	targets, err := readTargets(g.home)
	runningCtx := g.ctx
	g.mu.Unlock()
	if err != nil {
		return err
	}
	i := targetIndex(targets, name)
	if i < 0 {
		return errors.New("MCP target no longer exists")
	}
	var next *upstream
	if enabled && runningCtx != nil && runningCtx.Err() == nil {
		next, err = g.prepareTarget(ctx, targets[i].clone(), false)
		if err != nil {
			g.mu.Lock()
			g.setFailureLocked(name, err)
			g.mu.Unlock()
			g.notifyChange()
			return err
		}
	}
	g.mu.Lock()
	defer func() {
		g.mu.Unlock()
		g.notifyChange()
	}()
	targets, err = readTargets(g.home)
	if err != nil {
		if next != nil {
			next.close()
		}
		return err
	}
	i = targetIndex(targets, name)
	if i < 0 {
		if next != nil {
			next.close()
		}
		return errors.New("MCP target no longer exists")
	}
	if next != nil {
		if err := g.checkPublishedConflictLocked(name, next.tools); err != nil {
			next.close()
			return err
		}
	}
	targets[i].Enabled = enabled
	if err := writeTargets(g.home, targets); err != nil {
		if next != nil {
			next.close()
		}
		return err
	}
	g.withdrawLocked(name)
	if next != nil {
		g.publishLocked(name, next)
	}
	return nil
}

func (g *Gateway) Delete(name string) error {
	g.mu.Lock()
	defer func() {
		g.mu.Unlock()
		g.notifyChange()
	}()
	targets, err := readTargets(g.home)
	if err != nil {
		return err
	}
	i := targetIndex(targets, name)
	if i < 0 {
		return nil
	}
	if err := writeTargets(g.home, slices.Delete(targets, i, i+1)); err != nil {
		return err
	}
	g.withdrawLocked(name)
	return nil
}

func (g *Gateway) prepareTarget(ctx context.Context, target savedTarget, interactive bool) (*upstream, error) {
	if len(target.Tools) == 0 {
		return nil, errors.New("select at least one MCP tool")
	}
	g.mu.Lock()
	server := g.server
	runningCtx := g.ctx
	reserved := maps.Clone(g.reserved)
	g.mu.Unlock()
	if server == nil {
		return nil, errors.New("local MCP endpoint is unavailable")
	}
	reqCtx, cancel := context.WithCancel(ctx)
	var stop func() bool
	if runningCtx != nil {
		stop = context.AfterFunc(runningCtx, cancel)
	}
	defer func() {
		if stop != nil {
			stop()
		}
		cancel()
	}()
	spec := connectSpec{
		URL:         target.URL,
		Command:     target.Command,
		Args:        target.Args,
		Auth:        target.Auth,
		Token:       target.Token,
		Env:         target.Env,
		OAuth:       target.OAuth.clone(),
		Interactive: interactive && target.Auth == AuthOAuth,
		OnOAuthUpdate: func(s *OAuthState) {
			g.persistOAuthUpdate(target.Name, s)
		},
	}
	s, closeSession, tools, err := connectAndListTools(reqCtx, spec)
	if err != nil {
		return nil, err
	}
	catalog := make([]string, 0, len(tools))
	for orig := range tools {
		catalog = append(catalog, orig)
	}
	sort.Strings(catalog)
	next := &upstream{session: s, close: closeSession, tools: map[string]*mcp.Tool{}, catalog: catalog}
	for _, original := range target.Tools {
		fullName := target.Name + "_" + original
		tool := tools[original]
		if tool == nil || !toolNamePattern.MatchString(fullName) || reserved[fullName] {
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

func (g *Gateway) checkPublishedConflictLocked(excludeTarget string, tools map[string]*mcp.Tool) error {
	used := map[string]bool{}
	for name := range g.reserved {
		used[name] = true
	}
	for targetName, up := range g.live {
		if targetName == excludeTarget {
			continue
		}
		for _, fullName := range up.published {
			used[fullName] = true
		}
	}
	for _, tool := range tools {
		if used[tool.Name] {
			return fmt.Errorf("MCP tool name conflict: %q", tool.Name)
		}
		used[tool.Name] = true
	}
	return nil
}

func (g *Gateway) setFailureLocked(name string, err error) {
	if err == nil {
		delete(g.failures, name)
		delete(g.needsReauth, name)
		return
	}
	g.failures[name] = err.Error()
	if errors.Is(err, ErrReauthRequired) {
		g.needsReauth[name] = true
	} else {
		delete(g.needsReauth, name)
	}
}

func (g *Gateway) reconnect(ctx context.Context, name string, failed *upstream) (*upstream, error) {
	g.mu.Lock()
	if current := g.live[name]; current != nil && current != failed && current.enabled.Load() {
		g.mu.Unlock()
		return current, nil
	}
	if call := g.reconnecting[name]; call != nil {
		g.mu.Unlock()
		select {
		case <-call.done:
			return call.up, call.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	targets, err := readTargets(g.home)
	if err != nil {
		g.mu.Unlock()
		return nil, err
	}
	i := targetIndex(targets, name)
	if i < 0 || !targets[i].Enabled || g.ctx == nil || g.ctx.Err() != nil {
		g.mu.Unlock()
		return nil, errors.New("MCP target is disabled")
	}
	target := targets[i].clone()
	call := &reconnectCall{done: make(chan struct{})}
	g.reconnecting[name] = call
	g.mu.Unlock()

	next, err := g.prepareTarget(ctx, target, false)

	g.mu.Lock()
	delete(g.reconnecting, name)
	if err != nil {
		g.setFailureLocked(name, err)
		call.err = err
		close(call.done)
		g.mu.Unlock()
		g.notifyChange()
		return nil, err
	}
	if g.ctx == nil || g.ctx.Err() != nil {
		next.close()
		call.err = errors.New("MCP target is disabled")
		close(call.done)
		g.mu.Unlock()
		return nil, call.err
	}
	g.withdrawLocked(name)
	if conflictErr := g.checkPublishedConflictLocked(name, next.tools); conflictErr != nil {
		next.close()
		g.setFailureLocked(name, conflictErr)
		call.err = conflictErr
		close(call.done)
		g.mu.Unlock()
		g.notifyChange()
		return nil, conflictErr
	}
	g.publishLocked(name, next)
	call.up = next
	close(call.done)
	g.mu.Unlock()
	g.notifyChange()
	return next, nil
}

func (g *Gateway) callTool(ctx context.Context, name, original string, current *upstream, args any) (*mcp.CallToolResult, error) {
	if !current.enabled.Load() {
		return nil, errors.New("MCP target is disabled")
	}
	res, err := current.session.CallTool(ctx, &mcp.CallToolParams{Name: original, Arguments: args})
	if err == nil || ctx.Err() != nil {
		return res, err
	}
	if errors.Is(err, ErrReauthRequired) {
		g.mu.Lock()
		g.setFailureLocked(name, err)
		g.mu.Unlock()
		g.notifyChange()
		return nil, err
	}
	reconnected, rerr := g.reconnect(ctx, name, current)
	if rerr != nil {
		return nil, err
	}
	if !reconnected.enabled.Load() {
		return nil, errors.New("MCP target is disabled")
	}
	return reconnected.session.CallTool(ctx, &mcp.CallToolParams{Name: original, Arguments: args})
}

func (g *Gateway) publishLocked(name string, next *upstream) {
	next.enabled.Store(true)
	g.live[name] = next
	delete(g.failures, name)
	delete(g.needsReauth, name)
	for original, tool := range next.tools {
		origName := original
		g.server.AddTool(tool, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return g.callTool(ctx, name, origName, next, req.Params.Arguments)
		})
		next.published = append(next.published, tool.Name)
	}
	go func() {
		_ = next.session.Wait()
		g.mu.Lock()
		changed := false
		if g.live[name] == next && next.enabled.Load() {
			g.failures[name] = "MCP connection closed"
			changed = true
		}
		g.mu.Unlock()
		if changed {
			g.notifyChange()
		}
	}()
}

func (g *Gateway) withdrawLocked(name string) {
	delete(g.failures, name)
	delete(g.needsReauth, name)
	if old := g.live[name]; old != nil {
		old.enabled.Store(false)
		if g.server != nil {
			g.server.RemoveTools(old.published...)
		}
		delete(g.live, name)
		old.close()
	}
}

func dedupeSorted(items []string) []string {
	if len(items) == 0 {
		return []string{}
	}
	seen := make(map[string]bool, len(items))
	out := make([]string, 0, len(items))
	for _, item := range items {
		item = strings.TrimSpace(item)
		if item == "" || seen[item] {
			continue
		}
		seen[item] = true
		out = append(out, item)
	}
	sort.Strings(out)
	return out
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
