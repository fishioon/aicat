package mcphub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestStdioHelperProcess(t *testing.T) {
	if os.Getenv("AICAT_MCPHUB_STDIO_HELPER") != "1" {
		return
	}
	server := mcp.NewServer(&mcp.Implementation{Name: "stdio-helper", Version: "1"}, nil)
	type echoIn struct {
		Key string `json:"key"`
	}
	type echoOut struct {
		Value string `json:"value"`
	}
	mcp.AddTool(server, &mcp.Tool{Name: "read_env", Description: "Read an environment variable"}, func(_ context.Context, _ *mcp.CallToolRequest, in echoIn) (*mcp.CallToolResult, echoOut, error) {
		return nil, echoOut{Value: os.Getenv(in.Key)}, nil
	})
	_ = server.Run(context.Background(), &mcp.StdioTransport{})
	os.Exit(0)
}

func newTestUpstream(t *testing.T, serverName, expectedBearer, label string) *httptest.Server {
	t.Helper()
	s := mcp.NewServer(&mcp.Implementation{Name: serverName, Version: "1"}, nil)
	type pingIn struct {
		Msg string `json:"msg"`
	}
	type pingOut struct {
		Reply string `json:"reply"`
	}
	mcp.AddTool(s, &mcp.Tool{Name: "ping", Description: "Ping upstream"}, func(_ context.Context, _ *mcp.CallToolRequest, in pingIn) (*mcp.CallToolResult, pingOut, error) {
		return nil, pingOut{Reply: label + ":" + in.Msg}, nil
	})
	mcp.AddTool(s, &mcp.Tool{Name: "extra", Description: "Extra tool"}, func(_ context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, pingOut, error) {
		return nil, pingOut{Reply: label + ":extra"}, nil
	})
	h := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if expectedBearer != "" && r.Header.Get("Authorization") != "Bearer "+expectedBearer {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(ts.Close)
	return ts
}

func connectLocalServer(t *testing.T, server *mcp.Server) (*mcp.ClientSession, func()) {
	t.Helper()
	h := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	ts := httptest.NewServer(h)
	t.Cleanup(ts.Close)
	c := mcp.NewClient(&mcp.Implementation{Name: "test-agent", Version: "1"}, nil)
	session, err := c.Connect(context.Background(), &mcp.StreamableClientTransport{Endpoint: ts.URL, DisableStandaloneSSE: true, MaxRetries: -1}, nil)
	if err != nil {
		t.Fatalf("connect local server: %v", err)
	}
	return session, func() { _ = session.Close() }
}

func TestGatewayAggregateBearerAndEdit(t *testing.T) {
	home := t.TempDir()
	upA := newTestUpstream(t, "Alpha Server", "tok-a", "alpha")
	upB := newTestUpstream(t, "Beta Server", "tok-b", "beta")

	local := mcp.NewServer(&mcp.Implementation{Name: "aicat", Version: "1"}, nil)
	gw := New(home)
	gw.Attach(local, "rooms_list")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	gw.Start(ctx)
	defer gw.Stop()

	probeA, err := gw.Probe(ctx, MCPServiceInput{URL: upA.URL, Auth: AuthBearer, Token: "tok-a"})
	if err != nil {
		t.Fatalf("probe A: %v", err)
	}
	if probeA.Name != "alpha-server" || len(probeA.Tools) != 2 {
		t.Fatalf("unexpected probeA: %+v", probeA)
	}

	if err := gw.Save(ctx, MCPServiceInput{
		Name:         "alpha",
		URL:          upA.URL,
		Auth:         AuthBearer,
		Token:        "tok-a",
		Tools:        []string{"ping"},
		CatalogTools: probeA.Tools,
		Enabled:      true,
	}); err != nil {
		t.Fatalf("save alpha: %v", err)
	}
	if err := gw.Save(ctx, MCPServiceInput{
		Name:         "beta",
		URL:          upB.URL,
		Auth:         AuthBearer,
		Token:        "tok-b",
		Tools:        []string{"ping"},
		CatalogTools: []string{"ping", "extra"},
		Enabled:      true,
	}); err != nil {
		t.Fatalf("save beta: %v", err)
	}

	info, err := os.Stat(configPath(home))
	if err != nil {
		t.Fatalf("stat config: %v", err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("expected 0600 permissions, got %o", info.Mode().Perm())
	}

	agent, closeAgent := connectLocalServer(t, local)
	defer closeAgent()

	resA, err := agent.CallTool(ctx, &mcp.CallToolParams{Name: "alpha_ping", Arguments: map[string]any{"msg": "hi"}})
	if err != nil || resA.IsError {
		t.Fatalf("call alpha_ping: %v %+v", err, resA)
	}
	resB, err := agent.CallTool(ctx, &mcp.CallToolParams{Name: "beta_ping", Arguments: map[string]any{"msg": "yo"}})
	if err != nil || resB.IsError {
		t.Fatalf("call beta_ping: %v %+v", err, resB)
	}
	rawA, _ := json.Marshal(resA)
	rawB, _ := json.Marshal(resB)
	if !strings.Contains(string(rawA), "alpha:hi") || !strings.Contains(string(rawB), "beta:yo") {
		t.Fatalf("unexpected replies: A=%s B=%s", rawA, rawB)
	}

	if err := gw.Save(ctx, MCPServiceInput{
		Name:     "alpha2",
		Previous: "alpha",
		URL:      upA.URL,
		Auth:     AuthBearer,
		Tools:    []string{"ping", "extra"},
		Enabled:  true,
	}); err != nil {
		t.Fatalf("edit alpha without re-entering token: %v", err)
	}
	resA2, err := agent.CallTool(ctx, &mcp.CallToolParams{Name: "alpha2_extra", Arguments: map[string]any{}})
	if err != nil || resA2.IsError {
		t.Fatalf("call alpha2_extra: %v %+v", err, resA2)
	}

	if err := gw.SetEnabled(ctx, "alpha2", false); err != nil {
		t.Fatalf("disable alpha2: %v", err)
	}
	if _, err := agent.CallTool(ctx, &mcp.CallToolParams{Name: "alpha2_extra", Arguments: map[string]any{}}); err == nil {
		t.Fatalf("expected disabled tool call to fail")
	}
	if resB2, err := agent.CallTool(ctx, &mcp.CallToolParams{Name: "beta_ping", Arguments: map[string]any{"msg": "ok"}}); err != nil || resB2.IsError {
		t.Fatalf("beta_ping should still work: %v", err)
	}
}

func TestGatewayStdioEnv(t *testing.T) {
	home := t.TempDir()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	local := mcp.NewServer(&mcp.Implementation{Name: "aicat", Version: "1"}, nil)
	gw := New(home)
	gw.Attach(local)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	gw.Start(ctx)
	defer gw.Stop()

	if err := gw.Save(ctx, MCPServiceInput{
		Name:    "localenv",
		Command: exe,
		Args:    []string{"-test.run=^TestStdioHelperProcess$"},
		Env: map[string]string{
			"AICAT_MCPHUB_STDIO_HELPER": "1",
			"CUSTOM_SECRET_KEY":         "secret-42",
		},
		Tools:   []string{"read_env"},
		Enabled: true,
	}); err != nil {
		t.Fatalf("save stdio target: %v", err)
	}

	states, err := gw.List()
	if err != nil || len(states) != 1 {
		t.Fatalf("list: %v %+v", err, states)
	}
	if len(states[0].EnvKeys) != 2 {
		t.Fatalf("expected 2 env keys, got %+v", states[0].EnvKeys)
	}

	agent, closeAgent := connectLocalServer(t, local)
	defer closeAgent()
	res, err := agent.CallTool(ctx, &mcp.CallToolParams{Name: "localenv_read_env", Arguments: map[string]any{"key": "CUSTOM_SECRET_KEY"}})
	if err != nil || res.IsError {
		t.Fatalf("call read_env: %v %+v", err, res)
	}
	raw, _ := json.Marshal(res)
	if !strings.Contains(string(raw), "secret-42") {
		t.Fatalf("expected secret-42 in result, got %s", raw)
	}
}

func TestGatewayReconnectOnDisconnect(t *testing.T) {
	home := t.TempDir()
	up := newTestUpstream(t, "Flaky", "", "flaky")
	local := mcp.NewServer(&mcp.Implementation{Name: "aicat", Version: "1"}, nil)
	gw := New(home)
	gw.Attach(local)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	gw.Start(ctx)
	defer gw.Stop()

	if err := gw.Save(ctx, MCPServiceInput{
		Name:    "flaky",
		URL:     up.URL,
		Auth:    AuthNone,
		Tools:   []string{"ping"},
		Enabled: true,
	}); err != nil {
		t.Fatalf("save flaky: %v", err)
	}

	gw.mu.Lock()
	gw.live["flaky"].close()
	gw.mu.Unlock()

	agent, closeAgent := connectLocalServer(t, local)
	defer closeAgent()
	res, err := agent.CallTool(ctx, &mcp.CallToolParams{Name: "flaky_ping", Arguments: map[string]any{"msg": "back"}})
	if err != nil || res.IsError {
		t.Fatalf("expected auto-reconnect call to succeed, got err=%v res=%+v", err, res)
	}
	raw, _ := json.Marshal(res)
	if !strings.Contains(string(raw), "flaky:back") {
		t.Fatalf("unexpected reply: %s", raw)
	}
}

func TestGatewayOAuthLoginRefreshAndReauth(t *testing.T) {
	home := t.TempDir()

	var mu sync.Mutex
	validAccess := "access-1"
	validRefresh := "refresh-1"
	revokeRefresh := false
	var refreshCount atomic.Int32

	s := mcp.NewServer(&mcp.Implementation{Name: "OAuth MCP", Version: "1"}, nil)
	type out struct {
		Who string `json:"who"`
	}
	mcp.AddTool(s, &mcp.Tool{Name: "whoami", Description: "Who am I"}, func(_ context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, out, error) {
		return nil, out{Who: "oauth-user"}, nil
	})
	mcpHandler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})

	var ts *httptest.Server
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/oauth-protected-resource", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"resource":              ts.URL + "/mcp",
			"authorization_servers": []string{ts.URL},
			"scopes_supported":      []string{"read"},
		})
	})
	mux.HandleFunc("/.well-known/oauth-authorization-server", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer":                                ts.URL,
			"authorization_endpoint":                ts.URL + "/authorize",
			"token_endpoint":                        ts.URL + "/token",
			"registration_endpoint":                 ts.URL + "/register",
			"response_types_supported":              []string{"code"},
			"grant_types_supported":                 []string{"authorization_code", "refresh_token"},
			"code_challenge_methods_supported":      []string{"S256"},
			"scopes_supported":                      []string{"read", "offline_access"},
			"token_endpoint_auth_methods_supported": []string{"none"},
		})
	})
	mux.HandleFunc("/register", func(w http.ResponseWriter, r *http.Request) {
		var req map[string]any
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"client_id":                  "dyn-client-1",
			"redirect_uris":              req["redirect_uris"],
			"grant_types":                []string{"authorization_code", "refresh_token"},
			"response_types":             []string{"code"},
			"token_endpoint_auth_method": "none",
		})
	})
	mux.HandleFunc("/authorize", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		redirectURI := q.Get("redirect_uri")
		state := q.Get("state")
		target, _ := url.Parse(redirectURI)
		vals := target.Query()
		vals.Set("code", "auth-code-1")
		vals.Set("state", state)
		vals.Set("iss", ts.URL)
		target.RawQuery = vals.Encode()
		http.Redirect(w, r, target.String(), http.StatusFound)
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		grantType := r.FormValue("grant_type")
		w.Header().Set("Content-Type", "application/json")
		mu.Lock()
		defer mu.Unlock()
		switch grantType {
		case "authorization_code":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token":  validAccess,
				"token_type":    "Bearer",
				"expires_in":    1,
				"refresh_token": validRefresh,
			})
		case "refresh_token":
			if revokeRefresh || r.FormValue("refresh_token") != validRefresh {
				w.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(w).Encode(map[string]any{"error": "invalid_grant"})
				return
			}
			n := refreshCount.Add(1)
			validAccess = fmt.Sprintf("access-refreshed-%d", n)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token":  validAccess,
				"token_type":    "Bearer",
				"expires_in":    3600,
				"refresh_token": validRefresh,
			})
		default:
			http.Error(w, "unsupported grant", http.StatusBadRequest)
		}
	})
	mux.HandleFunc("/mcp", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		expected := "Bearer " + validAccess
		mu.Unlock()
		if r.Header.Get("Authorization") != expected {
			w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer resource_metadata="%s/.well-known/oauth-protected-resource"`, ts.URL))
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		mcpHandler.ServeHTTP(w, r)
	})
	ts = httptest.NewServer(mux)
	defer ts.Close()

	origOpen := openBrowser
	var browserOpens atomic.Int32
	openBrowser = func(rawURL string) error {
		browserOpens.Add(1)
		go func() {
			resp, err := http.Get(rawURL)
			if err == nil {
				_ = resp.Body.Close()
			}
		}()
		return nil
	}
	defer func() { openBrowser = origOpen }()

	local := mcp.NewServer(&mcp.Implementation{Name: "aicat", Version: "1"}, nil)
	gw := New(home)
	gw.Attach(local)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	gw.Start(ctx)

	probe, err := gw.Probe(ctx, MCPServiceInput{URL: ts.URL + "/mcp", Auth: AuthOAuth})
	if err != nil {
		t.Fatalf("oauth probe: %v", err)
	}
	if probe.OAuthSessionID == "" || len(probe.Tools) != 1 || probe.Tools[0] != "whoami" {
		t.Fatalf("unexpected oauth probe: %+v", probe)
	}
	if browserOpens.Load() != 1 {
		t.Fatalf("expected 1 browser open, got %d", browserOpens.Load())
	}

	if err := gw.Save(ctx, MCPServiceInput{
		Name:           "linear",
		URL:            ts.URL + "/mcp",
		Auth:           AuthOAuth,
		Tools:          []string{"whoami"},
		CatalogTools:   probe.Tools,
		Enabled:        true,
		OAuthSessionID: probe.OAuthSessionID,
	}); err != nil {
		t.Fatalf("save oauth target: %v", err)
	}
	gw.Stop()

	targets, err := readTargets(home)
	if err != nil || len(targets) != 1 || targets[0].OAuth == nil {
		t.Fatalf("expected persisted oauth target: %v %+v", err, targets)
	}
	targets[0].OAuth.Expiry = time.Now().Add(-time.Minute)
	if err := writeTargets(home, targets); err != nil {
		t.Fatalf("expire oauth token: %v", err)
	}

	local2 := mcp.NewServer(&mcp.Implementation{Name: "aicat", Version: "1"}, nil)
	gw2 := New(home)
	gw2.Attach(local2)
	gw2.Start(ctx)
	defer gw2.Stop()

	if browserOpens.Load() != 1 {
		t.Fatalf("background startup must not open browser, opens=%d", browserOpens.Load())
	}
	if refreshCount.Load() < 1 {
		t.Fatalf("expected background refresh token exchange")
	}

	agent, closeAgent := connectLocalServer(t, local2)
	defer closeAgent()
	res, err := agent.CallTool(ctx, &mcp.CallToolParams{Name: "linear_whoami", Arguments: map[string]any{}})
	if err != nil || res.IsError {
		t.Fatalf("call linear_whoami after refresh: %v %+v", err, res)
	}

	gw2.Stop()
	mu.Lock()
	revokeRefresh = true
	validAccess = "access-revoked"
	mu.Unlock()
	targets, _ = readTargets(home)
	targets[0].OAuth.Expiry = time.Now().Add(-time.Minute)
	_ = writeTargets(home, targets)

	gw3 := New(home)
	gw3.Attach(local2)
	gw3.Start(ctx)
	defer gw3.Stop()
	if browserOpens.Load() != 1 {
		t.Fatalf("revoked refresh must not open browser, opens=%d", browserOpens.Load())
	}
	states, err := gw3.List()
	if err != nil || len(states) != 1 {
		t.Fatalf("list gw3: %v %+v", err, states)
	}
	if !states[0].NeedsReauth || states[0].Ready {
		t.Fatalf("expected NeedsReauth=true Ready=false, got %+v", states[0])
	}
	if !errors.Is(ErrReauthRequired, ErrReauthRequired) {
		t.Fatal("sanity")
	}
}
