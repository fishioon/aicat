//go:build e2e

package extension_test

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/fishioon/aicat-plugins/plugins/deepseek"
	"github.com/fishioon/aicat/internal/agent"
	"github.com/fishioon/aicat/internal/certificate"
	"github.com/fishioon/aicat/internal/config"
	"github.com/fishioon/aicat/internal/extension"
	"github.com/fishioon/aicat/internal/gateway"
	"github.com/fishioon/aicat/internal/gateway/addons/api"
	"github.com/fishioon/aicat/internal/provider"
	"github.com/fishioon/aicat/internal/usage"
	"github.com/lqqyt2423/go-mitmproxy/proxy"
)

func TestLiveDSH(t *testing.T) {
	if os.Getenv("AICAT_TEST_DSH_LIVE") != "1" {
		t.Skip("requires npm and bundled Bun")
	}
	// Let the installer enforce its own download deadline on a cold cache.
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	home := t.TempDir()
	var lists, turns, invoked atomic.Int32
	mcp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if r.Header.Get("Authorization") != "Bearer room-grant" || r.Header.Get("X-Aicat-Room") != "fixture-room" {
			t.Error("missing Room authorization")
		}
		var req struct {
			Method string
			ID     any
			Params map[string]any
		}
		if json.NewDecoder(r.Body).Decode(&req) != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if req.ID == nil {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		result := map[string]any{}
		switch req.Method {
		case "initialize":
			result = map[string]any{"protocolVersion": req.Params["protocolVersion"], "capabilities": map[string]any{"tools": map[string]any{}}, "serverInfo": map[string]string{"name": "test", "version": "1"}}
		case "tools/call":
			if name, _ := req.Params["name"].(string); name != "fixture_read" {
				t.Errorf("unexpected tool %q", name)
			}
			invoked.Add(1)
			result["content"] = []any{map[string]any{"type": "text", "text": "fixture-result-success"}}
		case "tools/list":
			lists.Add(1)
			result["tools"] = []any{map[string]any{"name": "fixture_read", "description": "Read fixture", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{}}}}
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"id": req.ID, "jsonrpc": "2.0", "result": result})
	}))
	defer mcp.Close()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/models":
			io.WriteString(w, `{"data":[{"id":"fixture"}]}`)
		case "/v1/chat/completions":
			b, _ := io.ReadAll(r.Body)
			var chat struct {
				Model string
				Tools []struct{ Function struct{ Name string } }
			}
			if json.Unmarshal(b, &chat) != nil || chat.Model != "fixture" || !strings.Contains(string(b), "probe-one") || r.Header.Get("Authorization") != "Bearer fixture-key" || r.Header.Get(usage.AgentHeader) != "" {
				t.Errorf("wrong routing or missing history, model %q", chat.Model)
			}
			w.Header().Set("Content-Type", "text/event-stream")
			// Exercise the native tool registry with PTC disabled, including the return path.
			step := turns.Add(1)
			if step == 1 {
				for _, tool := range chat.Tools {
					if strings.Contains(tool.Function.Name, "fixture_read") {
						fmt.Fprintf(w, `data: {"id":"chatcmpl-fixture","object":"chat.completion.chunk","created":1,"model":"fixture","choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":%q,"arguments":"{}"}}]},"finish_reason":null}]}

data: {"id":"chatcmpl-fixture","object":"chat.completion.chunk","created":1,"model":"fixture","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":7,"completion_tokens":3,"total_tokens":10}}

data: [DONE]

`, tool.Function.Name)
						return
					}
				}
				t.Errorf("fixture_read missing from %d tools", len(chat.Tools))
			}
			if step == 2 && !strings.Contains(string(b), "fixture-result-success") {
				t.Error("missing MCP tool result")
			}
			io.WriteString(w, `data: {"id":"chatcmpl-fixture","object":"chat.completion.chunk","created":1,"model":"fixture","choices":[{"index":0,"delta":{"role":"assistant","content":"ok"},"finish_reason":null}]}

data: {"id":"chatcmpl-fixture","object":"chat.completion.chunk","created":1,"model":"fixture","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":7,"completion_tokens":3,"total_tokens":10}}

data: [DONE]

`)
		default:
			if r.Method != "GET" {
				t.Errorf("unexpected %s", r.URL.Path)
			}
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()
	providers, err := provider.Open(home)
	must(err)
	id, err := providers.Save(ctx, provider.Input{Name: "Local", Key: "fixture-key", BaseURL: upstream.URL + "/v1"})
	must(err)
	calls, err := usage.Open(home)
	must(err)
	defer calls.Close()
	ca, err := certificate.Open(t.TempDir())
	must(err)
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	must(err)
	addr := ln.Addr().String()
	must(ln.Close())
	agents := &gateway.AgentProxy{CA: ca, Calls: calls, GatewayAddr: addr}
	handler := provider.NewHandler(providers, nil, nil, calls)
	gw, err := gateway.New(gateway.Options{Addr: addr, Agents: agents, CA: ca, BufferedBodyLimit: 1 << 20, Addons: []proxy.Addon{api.New(addr, handler)}})
	must(err)
	done := make(chan error, 1)
	go func() { done <- gw.Run(ctx) }()
	select {
	case <-gw.Ready():
	case err := <-done:
		t.Fatal(err)
	}
	defer func() { cancel(); must(<-done) }()
	runner := extension.NewAgentRunner(agent.Options{
		AgentNetwork:   agents.Environment,
		Runtime:        agent.Runtime{Home: home, Providers: providers, ModelBaseURL: "http://" + addr + "/v1", MCPURL: mcp.URL},
		IssueRoomToken: func(map[string]string) string { return "room-grant" },
	})
	host, err := extension.New(ctx, home, runner, nil)
	must(err)
	defer host.Close()
	defer runner.Close()
	must(host.Install(ctx, deepseek.ID))
	cfg, err := config.Load(home)
	must(err)
	room := agent.RoomSession{Workspace: t.TempDir(), Headers: map[string]string{"X-Aicat-Room": "fixture-room"}}
	room.Agent, room.Model = deepseek.ID, cfg.Extensions[deepseek.ID].DefaultModel
	if room.Model != id+"/fixture" {
		t.Fatalf("default model %q", room.Model)
	}
	var prev agent.SessionState
	for _, tag := range []string{"one", "two"} {
		s, next, err := runner.Open(ctx, room, prev)
		must(err)
		if next.ThreadID == "" || prev.ThreadID != "" && next.ThreadID != prev.ThreadID {
			s.Close()
			t.Fatal("unexpected thread")
		}
		err = s.Turn(ctx, tag, "probe-"+tag, nil)
		s.Close()
		must(err)
		prev = next
	}
	if lists.Load() < 2 {
		t.Fatalf("MCP discovery on new and resumed sessions: %d", lists.Load())
	}
	f, err := os.Open(filepath.Join(home, "usage.jsonl"))
	must(err)
	defer f.Close()
	scanner := bufio.NewScanner(f)
	count := 0
	for scanner.Scan() {
		var r usage.Record
		must(json.Unmarshal(scanner.Bytes(), &r))
		if r.Agent != deepseek.ID || r.Failed() || r.Input != 7 || r.Output != 3 {
			t.Fatalf("usage = %+v", r)
		}
		count++
	}
	must(scanner.Err())
	if invoked.Load() != 1 {
		t.Fatalf("tool calls = %d", invoked.Load())
	}
	if count != 3 {
		t.Fatalf("got %d model requests", count)
	}
}
