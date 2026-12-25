package mcphub

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fishioon/aicat/internal/config"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func echoUpstream(t *testing.T, name, token string) string {
	t.Helper()
	s := mcp.NewServer(&mcp.Implementation{Name: name, Title: "Echo server", Version: "1"}, nil)
	s.AddTool(&mcp.Tool{Name: "echo", InputSchema: json.RawMessage(`{"type":"object"}`)}, func(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: name + ":" + string(req.Params.Arguments)}}}, nil
	})
	h := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			http.Error(w, "wrong upstream credential", 401)
			return
		}
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(upstream.Close)
	return upstream.URL
}

func TestStreamToMultiplex(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	gateway := New(t.TempDir())
	server := mcp.NewServer(&mcp.Implementation{Name: "aicat", Version: "1"}, nil)
	gateway.Attach(server)
	gateway.Start(ctx)
	defer gateway.Stop()
	a := echoUpstream(t, "Echo Work", "key-work")
	b := echoUpstream(t, "Echo Personal", "key-personal")
	probe, err := gateway.Probe(ctx, MCPServiceInput{URL: a, Token: "key-work"})
	if err != nil || probe.Name != "echo-work" || probe.Title != "Echo server" || !reflect.DeepEqual(probe.Tools, []string{"echo"}) {
		t.Fatalf("probe = %+v, %v", probe, err)
	}
	for _, in := range []MCPServiceInput{{Name: "work", URL: a, Token: "key-work", Tools: []string{"echo"}, Enabled: true}, {Name: "personal", URL: b, Token: "key-personal", Tools: []string{"echo"}, Enabled: true}} {
		if err := gateway.Save(ctx, in); err != nil {
			t.Fatal(err)
		}
	}
	clientTransport, serverTransport := mcp.NewInMemoryTransports()
	if _, err = server.Connect(ctx, serverTransport, nil); err != nil {
		t.Fatal(err)
	}
	client, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	list, err := client.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range list.Tools {
		names = append(names, tool.Name)
	}
	slices.Sort(names)
	if !reflect.DeepEqual(names, []string{"personal_echo", "work_echo"}) {
		t.Fatalf("tools = %v", names)
	}
	for _, tc := range []struct{ name, want string }{{"work_echo", "Echo Work"}, {"personal_echo", "Echo Personal"}} {
		got, err := client.CallTool(ctx, &mcp.CallToolParams{Name: tc.name, Arguments: json.RawMessage(`{"hi":"world"}`)})
		if err != nil || got.IsError || got.Content[0].(*mcp.TextContent).Text != tc.want+`:{"hi":"world"}` {
			t.Fatalf("%s: %v %v", tc.name, got, err)
		}
	}
	if err := gateway.SetEnabled(ctx, "work", false); err != nil {
		t.Fatal(err)
	}
	if out, err := client.CallTool(ctx, &mcp.CallToolParams{Name: "work_echo"}); err == nil && !out.IsError {
		t.Fatal("disabled tool still callable")
	}
	list, err = client.ListTools(ctx, nil)
	if err != nil || len(list.Tools) != 1 || list.Tools[0].Name != "personal_echo" {
		t.Fatalf("remaining tools: %v %v", list, err)
	}
}

func TestLegacyMCPSettings(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		t.Run(fmt.Sprintf("enabled=%t", enabled), func(t *testing.T) {
			home := t.TempDir()
			url := echoUpstream(t, "Work", "test-key")
			ref, err := storeToken(home, "test-key")
			if err != nil {
				t.Fatal(err)
			}
			legacy := fmt.Sprintf(`extensions:
  traffic: {enabled: false}
  mcp:
    enabled: %t
    targets:
      - {name: work, enabled: true, url: %q, tools: [echo], credential: %q}
      - {name: local, enabled: false, command: unused, tools: [echo]}
`, enabled, url, ref)
			if err := os.WriteFile(filepath.Join(home, "aicat.yaml"), []byte(legacy), 0600); err != nil {
				t.Fatal(err)
			}
			g := New(home)
			g.Attach(mcp.NewServer(&mcp.Implementation{Name: "aicat", Version: "1"}, nil))
			g.Start(t.Context())
			defer g.Stop()
			states, err := g.List()
			if err != nil || len(states) != 2 || states[0].Ready != enabled || states[0].Enabled != enabled || !states[0].HasToken || states[1].Enabled || states[1].Error != "" {
				t.Fatalf("legacy states: %+v, %v", states, err)
			}

			// Changing a different service must not reactivate a previously disabled one.
			if err := g.Delete("local"); err != nil {
				t.Fatal(err)
			}
			cfg, err := config.Load(home)
			if err != nil {
				t.Fatal(err)
			}
			if _, found := cfg.Extensions["mcp"]; found || cfg.Extensions["traffic"].Enabled {
				t.Fatal("legacy extension still present or unrelated settings changed")
			}
			saved, err := readTargets(home)
			if err != nil || len(saved) != 1 || saved[0].Enabled != enabled || saved[0].Credential != ref || !slices.Equal(saved[0].Tools, []string{"echo"}) {
				t.Fatalf("migrated targets: %+v, %v", saved, err)
			}
			if err := g.SetEnabled(t.Context(), "work", true); err != nil {
				t.Fatal(err)
			}
			if states, err = g.List(); err != nil || len(states) != 1 || !states[0].Ready {
				t.Fatalf("explicitly enabled states: %+v, %v", states, err)
			}
		})
	}
}

func TestTargetNames(t *testing.T) {
	for _, v := range []string{"github-work", "github.work", "a", "123"} {
		if !validTargetName(v) {
			t.Errorf("rejected %q", v)
		}
	}
	for _, v := range []string{"GitHub", "a_b", "a+b", "a..b", "a-", "-a", ""} {
		if validTargetName(v) {
			t.Errorf("accepted %q", v)
		}
	}
}

func TestSetupPartialSuccessWithFailedStdio(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "aicat.yaml"), []byte("{}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	healthy := echoUpstream(t, "Healthy", "key")
	ref, err := storeToken(home, "key")
	if err != nil {
		t.Fatal(err)
	}
	if err = writeTargets(home, []savedTarget{
		{Target: Target{Name: "bad", Command: "aicat-test-command-that-does-not-exist", Tools: []string{"echo"}, Enabled: true}},
		{Target: Target{Name: "healthy", URL: healthy, Tools: []string{"echo"}, Enabled: true}, Credential: ref},
	}); err != nil {
		t.Fatal(err)
	}
	gateway := New(home)
	server := mcp.NewServer(&mcp.Implementation{Name: "aicat", Version: "1"}, nil)
	gateway.Attach(server)
	gateway.Start(ctx)
	defer gateway.Stop()
	states, err := gateway.List()
	if err != nil || len(states) != 2 || states[0].Ready || states[0].Error == "" || !states[1].Ready {
		t.Fatalf("states: %+v %v", states, err)
	}
}

func TestCannotShadowBuiltinOrPublishUnselectedTool(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	gateway := New(t.TempDir())
	gateway.Attach(mcp.NewServer(&mcp.Implementation{Name: "aicat", Version: "1"}, nil), "builtin_echo")
	gateway.Start(ctx)
	defer gateway.Stop()
	url := echoUpstream(t, "External", "key")
	for _, in := range []MCPServiceInput{
		{Name: "builtin", URL: url, Token: "key", Tools: []string{"echo"}, Enabled: true},
		{Name: "allowed", URL: url, Token: "key", Tools: []string{"missing"}, Enabled: true},
	} {
		if err := gateway.Save(ctx, in); err == nil {
			t.Fatalf("accepted %s", in.Name)
		}
	}
	states, err := gateway.List()
	if err != nil || len(states) != 0 {
		t.Fatalf("states: %+v %v", states, err)
	}
}

func TestClientSessionIsolationHTTP(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	var mu sync.Mutex
	pages := map[string]string{}
	var closedSessions atomic.Int32

	upServer := mcp.NewServer(&mcp.Implementation{Name: "Stateful Browser", Version: "1"}, &mcp.ServerOptions{Instructions: "Read skill://browser/guide.md first."})
	upServer.AddResource(&mcp.Resource{URI: "skill://browser/guide.md", Name: "guide", MIMEType: "text/markdown"}, func(_ context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{URI: req.Params.URI, MIMEType: "text/markdown", Text: "browser-skill-body"}}}, nil
	})
	upServer.AddTool(&mcp.Tool{Name: "set_page", InputSchema: json.RawMessage(`{"type":"object","properties":{"url":{"type":"string"}}}`)}, func(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var args struct {
			URL string `json:"url"`
		}
		_ = json.Unmarshal(req.Params.Arguments, &args)
		sid := req.Session.ID()
		mu.Lock()
		if _, seen := pages[sid]; !seen {
			pages[sid] = ""
			go func(s *mcp.ServerSession) {
				_ = s.Wait()
				closedSessions.Add(1)
			}(req.Session)
		}
		pages[sid] = args.URL
		mu.Unlock()
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: sid + ":" + args.URL}}}, nil
	})
	upServer.AddTool(&mcp.Tool{Name: "get_page", InputSchema: json.RawMessage(`{"type":"object"}`)}, func(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		sid := req.Session.ID()
		mu.Lock()
		val := pages[sid]
		mu.Unlock()
		roomHdr := ""
		if req.Extra != nil && req.Extra.Header != nil {
			roomHdr = req.Extra.Header.Get("X-Aicat-Room")
		}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: sid + ":" + val + "|" + roomHdr}}}, nil
	})
	upHTTP := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return upServer }, &mcp.StreamableHTTPOptions{JSONResponse: true}))
	defer upHTTP.Close()

	gateway := New(t.TempDir())
	gateway.SetRoomHeaders(func(ctx context.Context) map[string]string {
		return map[string]string{"X-Aicat-Room": "room-from-gateway"}
	})
	gwServer := mcp.NewServer(&mcp.Implementation{Name: "aicat", Version: "1"}, nil)
	gateway.Attach(gwServer)
	gateway.Start(ctx)
	defer gateway.Stop()

	if err := gateway.Save(ctx, MCPServiceInput{
		Name:    "browser",
		URL:     upHTTP.URL,
		Tools:   []string{"set_page", "get_page"},
		Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	if instr := gateway.Instructions(); instr != "[browser]\nRead skill://browser/guide.md first." {
		t.Fatalf("Instructions() = %q", instr)
	}

	gwHTTP := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return gwServer }, &mcp.StreamableHTTPOptions{JSONResponse: true}))
	defer gwHTTP.Close()

	connectClient := func(name string) *mcp.ClientSession {
		t.Helper()
		c, err := mcp.NewClient(&mcp.Implementation{Name: name, Version: "1"}, nil).Connect(ctx, &mcp.StreamableClientTransport{
			Endpoint:             gwHTTP.URL,
			DisableStandaloneSSE: true,
			MaxRetries:           -1,
		}, nil)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}

	clientA := connectClient("room-a")
	clientB := connectClient("room-b")
	defer clientB.Close()

	call := func(c *mcp.ClientSession, tool string, args string) string {
		t.Helper()
		res, err := c.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: json.RawMessage(args)})
		if err != nil || res.IsError {
			t.Fatalf("%s failed: %v %v", tool, res, err)
		}
		return res.Content[0].(*mcp.TextContent).Text
	}

	setA := call(clientA, "browser_set_page", `{"url":"https://a.example"}`)
	setB := call(clientB, "browser_set_page", `{"url":"https://b.example"}`)
	gotA := call(clientA, "browser_get_page", `{}`)
	gotB := call(clientB, "browser_get_page", `{}`)

	resList, err := clientA.ListResources(ctx, nil)
	if err != nil || len(resList.Resources) != 1 || resList.Resources[0].URI != "skill://browser/guide.md" {
		t.Fatalf("ListResources = %+v, %v", resList, err)
	}
	resRead, err := clientA.ReadResource(ctx, &mcp.ReadResourceParams{URI: "skill://browser/guide.md"})
	if err != nil || len(resRead.Contents) != 1 || resRead.Contents[0].Text != "browser-skill-body" {
		t.Fatalf("ReadResource = %+v, %v", resRead, err)
	}

	if gotA != setA+"|room-from-gateway" {
		t.Fatalf("client A lost or mixed state: got %q, want %q", gotA, setA+"|room-from-gateway")
	}
	if gotB != setB+"|room-from-gateway" {
		t.Fatalf("client B lost or mixed state: got %q, want %q", gotB, setB+"|room-from-gateway")
	}
	if setA == setB {
		t.Fatalf("clients unexpectedly shared upstream session: %q", setA)
	}

	if err := clientA.Close(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for closedSessions.Load() < 1 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if closedSessions.Load() < 1 {
		t.Fatalf("expected client A upstream session to be closed on disconnect")
	}

	if gotB2 := call(clientB, "browser_get_page", `{}`); gotB2 != setB+"|room-from-gateway" {
		t.Fatalf("client B broken after client A closed: got %q, want %q", gotB2, setB+"|room-from-gateway")
	}
}

func TestStdioMCPHelper(t *testing.T) {
	if os.Getenv("AICAT_TEST_STDIO_MCP") != "1" {
		return
	}
	var state string
	pid := os.Getpid()
	s := mcp.NewServer(&mcp.Implementation{Name: "stdio-stateful", Version: "1"}, nil)
	s.AddTool(&mcp.Tool{Name: "set", InputSchema: json.RawMessage(`{"type":"object","properties":{"v":{"type":"string"}}}`)}, func(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var args struct {
			V string `json:"v"`
		}
		_ = json.Unmarshal(req.Params.Arguments, &args)
		state = args.V
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: fmt.Sprintf("%d:%s", pid, state)}}}, nil
	})
	s.AddTool(&mcp.Tool{Name: "get", InputSchema: json.RawMessage(`{"type":"object"}`)}, func(_ context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: fmt.Sprintf("%d:%s", pid, state)}}}, nil
	})
	_ = s.Run(context.Background(), &mcp.StdioTransport{})
	os.Exit(0)
}

func TestClientSessionIsolationStdio(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	gateway := New(t.TempDir())
	gateway.SetRoomHeaders(func(ctx context.Context) map[string]string {
		return map[string]string{"X-Aicat-Room": "room-from-gateway"}
	})
	gwServer := mcp.NewServer(&mcp.Implementation{Name: "aicat", Version: "1"}, nil)
	gateway.Attach(gwServer)
	gateway.Start(ctx)
	defer gateway.Stop()

	if err := gateway.Save(ctx, MCPServiceInput{
		Name:    "proc",
		Command: "/usr/bin/env",
		Args:    []string{"AICAT_TEST_STDIO_MCP=1", os.Args[0], "-test.run=^TestStdioMCPHelper$"},
		Tools:   []string{"set", "get"},
		Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}

	gwHTTP := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return gwServer }, &mcp.StreamableHTTPOptions{JSONResponse: true}))
	defer gwHTTP.Close()

	connectClient := func(name string) *mcp.ClientSession {
		t.Helper()
		c, err := mcp.NewClient(&mcp.Implementation{Name: name, Version: "1"}, nil).Connect(ctx, &mcp.StreamableClientTransport{
			Endpoint:             gwHTTP.URL,
			DisableStandaloneSSE: true,
			MaxRetries:           -1,
		}, nil)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}

	clientA := connectClient("stdio-room-a")
	clientB := connectClient("stdio-room-b")
	defer clientB.Close()

	call := func(c *mcp.ClientSession, tool string, args string) string {
		t.Helper()
		res, err := c.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: json.RawMessage(args)})
		if err != nil || res.IsError {
			t.Fatalf("%s failed: %v %v", tool, res, err)
		}
		return res.Content[0].(*mcp.TextContent).Text
	}

	setA := call(clientA, "proc_set", `{"v":"alpha"}`)
	setB := call(clientB, "proc_set", `{"v":"beta"}`)
	if gotA := call(clientA, "proc_get", `{}`); gotA != setA {
		t.Fatalf("client A stdio state mismatch: got %q, want %q", gotA, setA)
	}
	if gotB := call(clientB, "proc_get", `{}`); gotB != setB {
		t.Fatalf("client B stdio state mismatch: got %q, want %q", gotB, setB)
	}
	if setA == setB {
		t.Fatalf("stdio clients shared same process/state: %q", setA)
	}

	if err := clientA.Close(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		gateway.mu.Lock()
		remaining := len(gateway.clients)
		gateway.mu.Unlock()
		if remaining == 1 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	gateway.mu.Lock()
	remaining := len(gateway.clients)
	gateway.mu.Unlock()
	if remaining != 1 {
		t.Fatalf("expected 1 active client pool after closing A, got %d", remaining)
	}
	if gotB := call(clientB, "proc_get", `{}`); gotB != setB {
		t.Fatalf("client B broken after closing A: got %q, want %q", gotB, setB)
	}
}

func TestRejectUnsafeTailnetScopes(t *testing.T) {
	for _, pattern := range []string{"*", "*.com", "*.lab.test\nTailnetCommand bad", "*.127.0.0.1", "node.lab.test", "*.lab.test:80"} {
		route := &TailnetRoute{ControlURL: "https://control.example.org", Domains: []string{pattern}}
		if validateRoutes([]savedTarget{{Target: Target{URL: "https://example.org", Tailnet: route}}}) == nil {
			t.Errorf("accepted %q", pattern)
		}
	}
}
