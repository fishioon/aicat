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
			io.WriteString(w, `{"data":[{"id":"chat-only","supported_endpoints":["/chat/completions"]},{"id":"fixture","supported_endpoints":["/responses"]}]}`)
		case "/v1/responses":
			var req struct {
				Model  string
				Input  json.RawMessage
				Tools  []struct{ Type, Name string }
				Stream bool
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil || !req.Stream || req.Model != "fixture" ||
				!strings.Contains(string(req.Input), "probe-one") || r.Header.Get("Authorization") != "Bearer fixture-key" || r.Header.Get(usage.AgentHeader) != "" {
				t.Errorf("wrong routing or missing history, model %q, decode error %v", req.Model, err)
			}
			step := turns.Add(1)
			var toolName string
			if step == 1 {
				for _, tool := range req.Tools {
					if tool.Type == "function" && strings.Contains(tool.Name, "fixture_read") {
						toolName = tool.Name
						break
					}
				}
				if toolName == "" {
					t.Errorf("fixture_read missing from %d tools", len(req.Tools))
				}
			}
			if step == 2 && !strings.Contains(string(req.Input), "fixture-result-success") {
				t.Error("missing MCP tool result")
			}
			if step == 3 && !strings.Contains(string(req.Input), "probe-two") {
				t.Error("missing prompt in resumed session")
			}
			writeDSHResponse(w, step, toolName)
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
	f, err := os.Open(filepath.Join(home, "state", "usage.jsonl"))
	must(err)
	defer f.Close()
	scanner := bufio.NewScanner(f)
	count := 0
	for scanner.Scan() {
		var r usage.Record
		must(json.Unmarshal(scanner.Bytes(), &r))
		if r.Agent != deepseek.ID || r.API != "responses" || r.Failed() || r.Input != 7 || r.Output != 3 {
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

func writeDSHResponse(w http.ResponseWriter, step int32, toolName string) {
	w.Header().Set("Content-Type", "text/event-stream")
	event := func(kind string, fields map[string]any) {
		fields["type"] = "response." + kind
		body, _ := json.Marshal(fields)
		fmt.Fprintf(w, "event: response.%s\ndata: %s\n\n", kind, body)
	}
	response := map[string]any{"id": fmt.Sprintf("resp_%d", step), "object": "response", "created_at": 1, "model": "fixture", "status": "in_progress", "output": []any{}}
	event("created", map[string]any{"response": response})
	var item map[string]any
	if toolName != "" {
		item = map[string]any{"id": "fc_1", "type": "function_call", "call_id": "call_1", "name": toolName, "arguments": "", "status": "in_progress"}
		event("output_item.added", map[string]any{"output_index": 0, "item": item})
		event("function_call_arguments.delta", map[string]any{"output_index": 0, "item_id": item["id"], "delta": "{}"})
		item["arguments"] = "{}"
	} else {
		item = map[string]any{"id": fmt.Sprintf("msg_%d", step), "type": "message", "role": "assistant", "status": "in_progress", "content": []any{}}
		event("output_item.added", map[string]any{"output_index": 0, "item": item})
		part := map[string]any{"type": "output_text", "text": "", "annotations": []any{}}
		event("content_part.added", map[string]any{"output_index": 0, "item_id": item["id"], "content_index": 0, "part": part})
		event("output_text.delta", map[string]any{"output_index": 0, "item_id": item["id"], "content_index": 0, "delta": "ok"})
		part["text"] = "ok"
		item["content"] = []any{part}
	}
	item["status"] = "completed"
	event("output_item.done", map[string]any{"output_index": 0, "item": item})
	response["status"] = "completed"
	response["output"] = []any{item}
	response["usage"] = map[string]int{"input_tokens": 7, "output_tokens": 3, "total_tokens": 10}
	event("completed", map[string]any{"response": response})
}
