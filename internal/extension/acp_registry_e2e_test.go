//go:build e2e

package extension_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fishioon/aicat/internal/agent"
	"github.com/fishioon/aicat/internal/channelplugin"
	"github.com/fishioon/aicat/internal/extension"
	"github.com/fishioon/aicat/internal/provider"
)

func TestLiveACPRegistry(t *testing.T) {
	if os.Getenv("AICAT_TEST_ACP_LIVE") != "1" {
		t.Skip("requires public npm and ACP registries and bundled Bun")
	}
	type object = map[string]any
	// The original npx distribution from agentclientprotocol/registry@f722b765.
	previous := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"version":"1.0.0","agents":[{"id":"qwen-code","name":"Qwen Code","version":"0.31.1","distribution":{"npx":{"package":"@qwen-code/qwen-code@0.31.1","args":["--acp"]}}}]}`)
	}))
	defer previous.Close()
	t.Setenv("AICAT_E2E_PLUGIN_REGISTRY", "")
	t.Setenv("AICAT_E2E_ACP_REGISTRY", previous.URL)
	home := t.TempDir()
	var modelCalls, grants, replies atomic.Int32
	var expected atomic.Value
	expected.Store("one")
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/models":
			io.WriteString(w, `{"data":[{"id":"fixture"}]}`)
		case "/v1/chat/completions":
			b, _ := io.ReadAll(r.Body)
			tag := expected.Load().(string)
			var chat struct{ Model string }
			if json.Unmarshal(b, &chat) != nil || !strings.Contains(string(b), "probe-"+tag) || !strings.Contains(string(b), "probe-one") || chat.Model != "local/fixture" {
				t.Error("wrong model or missing conversation history")
			}
			w.Header().Set("Content-Type", "text/event-stream")
			delta := object{"role": "assistant", "content": "ok"}
			finish := "stop"
			step := modelCalls.Add(1)
			// Qwen discovers deferred MCP tools before invoking them.
			if step <= 2 {
				tool, args := "tool_search", `{"query":"messages_send"}`
				if step == 1 {
					for i := 0; i < 150 && grants.Load() == 0; i++ {
						time.Sleep(20 * time.Millisecond)
					}
				} else {
					tool, args = "tool_call", `{"name":"mcp__aicat__messages_send","arguments":{"text":"reply"}}`
				}
				delta = object{"role": "assistant", "tool_calls": []any{object{"index": 0, "id": fmt.Sprintf("call_%s_%d", tag, step), "type": "function", "function": object{"name": tool, "arguments": args}}}}
				finish = "tool_calls"
			}
			for _, choice := range []object{{"index": 0, "delta": delta, "finish_reason": nil}, {"index": 0, "delta": object{}, "finish_reason": finish}} {
				raw, _ := json.Marshal(object{"id": "chatcmpl-fixture", "object": "chat.completion.chunk", "created": 1, "model": chat.Model, "choices": []object{choice}})
				fmt.Fprintf(w, "data: %s\n\n", raw)
			}
			io.WriteString(w, "data: [DONE]\n\n")
		case "/mcp":
			if r.Method != "POST" {
				w.WriteHeader(405)
				return
			}
			if r.Header.Get("Authorization") != "Bearer "+expected.Load().(string) || r.Header.Get("X-Aicat-Room") != "local" {
				t.Error("wrong grant")
			}

			var req struct {
				Method string
				ID     any
				Params object
			}
			json.NewDecoder(r.Body).Decode(&req)
			if req.Method == "tools/list" {
				grants.Add(1)
			}
			if req.ID == nil {
				w.WriteHeader(202)
				return
			}
			result := object{"tools": []any{object{"name": "messages_send", "description": "test reply", "inputSchema": object{"type": "object", "properties": object{"text": object{"type": "string"}}}}}}
			if req.Method == "prompts/list" {
				result = object{"prompts": []any{}}
			}
			if req.Method == "resources/list" {
				result = object{"resources": []any{}}
			}
			if req.Method == "tools/call" {
				args, _ := req.Params["arguments"].(map[string]any)
				if req.Params["name"] != "messages_send" || args["text"] != "reply" {
					t.Error("unexpected call", req.Params)
				}
				replies.Add(1)
				result = object{"content": []any{object{"type": "text", "text": "sent"}}}
			}
			if req.Method == "initialize" {
				result = object{"protocolVersion": req.Params["protocolVersion"], "capabilities": object{"tools": object{}}, "serverInfo": object{"name": "test", "version": "1"}}
			}
			json.NewEncoder(w).Encode(object{"id": req.ID, "result": result, "jsonrpc": "2.0"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer gateway.Close()
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	providers, err := provider.Open(home)
	must(err)
	id, err := providers.Save(ctx, provider.Input{Name: "Local", Key: "fixture", BaseURL: gateway.URL + "/v1"})
	must(err)
	opts := agent.Options{Runtime: agent.Runtime{Home: home, Providers: providers, ModelBaseURL: gateway.URL + "/v1", MCPURL: gateway.URL + "/mcp"}, IssueRoomToken: func(map[string]string) string { return expected.Load().(string) }}
	runner := extension.NewAgentRunner(opts)
	host, err := extension.New(ctx, home, runner, nil)
	must(err)
	defer host.Close()
	defer runner.Close()
	key, err := host.InstallSource(ctx, channelplugin.SourceRequest{Source: "acp:qwen-code", ACPPackage: "@qwen-code/qwen-code@0.31.1"})
	must(err)
	if key != "acp-qwen-code" {
		t.Fatal(key)
	}
	must(host.SetACPSource(ctx, key, true))
	check := func(v string) {
		t.Helper()
		res, err := runner.Plugins().ResolveAgent(key)
		must(err)
		models, e := runner.ListModels(ctx, key, home)
		must(e)
		if res.Version != v || res.Agent.Protocol != "acp" || len(models) == 0 || models[0].Model != id+"/fixture" {
			t.Fatal(res)
		}
		t.Log("active", v)
	}
	check("0.31.1")
	// This grant belongs to the isolated test user, never to the host.
	installed, err := runner.Plugins().ResolveAgent(key)
	must(err)
	profile := filepath.Join(installed.ACP.Home(home, key, "chat"), ".qwen")
	must(os.MkdirAll(profile, 0700))
	must(os.WriteFile(filepath.Join(profile, "settings.json"), []byte(`{"permissions":{"allow":["mcp__aicat__messages_send"]}}`), 0600))
	room := agent.RoomSession{Workspace: t.TempDir(), Headers: map[string]string{"X-Aicat-Room": "local"}}
	room.Agent, room.Model = key, id+"/fixture"
	var prev agent.SessionState
	turn := func(tag string) {
		t.Helper()
		expected.Store(tag)
		modelCalls.Store(0)
		grants.Store(0)
		replies.Store(0)
		c, cancel := context.WithTimeout(ctx, 45*time.Second)
		defer cancel()
		s, next, err := runner.Open(c, room, prev)
		must(err)
		defer s.Close()
		if err := host.SetACPSource(ctx, key, false); err == nil {
			t.Fatal("switched during active turn")
		}
		if next.ThreadID == "" || (prev.ThreadID != "" && prev.ThreadID != next.ThreadID) {
			t.Fatal("session changed")
		}
		must(s.Turn(c, tag, "probe-"+tag, nil))
		if modelCalls.Load() == 0 || grants.Load() == 0 {
			t.Fatal("missing chat or MCP")
		}
		if replies.Load() != 1 {
			t.Fatal("expected one MCP reply")
		}
		prev = next
		t.Log("CLI + gateway + MCP", tag, next.ThreadID)
	}
	turn("one")
	t.Setenv("AICAT_E2E_ACP_REGISTRY", "")
	entries, err := channelplugin.ACPRegistry(ctx)
	must(err)
	latest := ""
	for _, e := range entries {
		if e.ID == "qwen-code" {
			latest = e.Version
		}
	}
	if latest == "" || latest == "0.31.1" {
		t.Fatal("missing Qwen Code update")
	}
	must(host.Update(ctx, key))
	check(latest)
	turn("two")
	must(host.Update(ctx, key))
	if !runner.Plugins().Operation(key).Unchanged {
		t.Fatal("reinstalled identical version")
	}
	t.Setenv("AICAT_E2E_ACP_REGISTRY", previous.URL)
	if err := host.Update(ctx, key); err == nil || !strings.Contains(err.Error(), "低于") {
		t.Fatalf("expected downgrade refusal, got %v", err)
	}
	check(latest)
	previous.Close() // Running a previously installed release needs no index.
	turn("three")
	must(host.SetACPSource(ctx, key, false))
	auth, err := host.ACPAccount(ctx, key, "status", "")
	must(err)
	if len(auth.Methods) == 0 {
		t.Fatal("expected native auth methods")
	}
	t.Log("native method", auth.Methods[0].Name)
	must(host.SetACPSource(ctx, key, true))
	check(latest)
	must(host.Uninstall(ctx, key))
	if _, err := runner.Plugins().ResolveAgent(key); err == nil {
		t.Fatal("not uninstalled")
	}
}
