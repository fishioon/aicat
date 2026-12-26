package agy

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestRoomModelBridge(t *testing.T) {
	const input = `{"systemInstruction":{"parts":[{"text":"rules"}]},"contents":[{"role":"user","parts":[{"text":"hello"}]},{"role":"model","parts":[{"functionCall":{"name":"call_mcp_tool","args":{}}}]},{"role":"user","parts":[{"functionResponse":{"name":"call_mcp_tool","response":{"output":"done"}}}]}],"tools":[{"functionDeclarations":[{"name":"run_command"},{"name":"call_mcp_tool","parameters":{"type":"OBJECT"}}]}]}`
	var bad atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Model    string
			Tools    []struct{ Function struct{ Name string } }
			Messages []struct {
				Role string
				ID   string `json:"tool_call_id"`
			}
		}
		if json.NewDecoder(r.Body).Decode(&q) != nil || q.Model != "@chatgpt/test" || r.URL.Path != "/v1/chat/completions" || len(q.Tools) != 1 || q.Tools[0].Function.Name != "call_mcp_tool" || len(q.Messages) != 4 || q.Messages[3].Role != "tool" || q.Messages[3].ID == "" {
			t.Errorf("bad chat request: %+v", q)
		}
		if bad.Load() {
			io.WriteString(w, `{"choices":[{"message":{"tool_calls":[{"function":{"name":"run_command","arguments":"{}"}}]}}]}`)
			return
		}
		io.WriteString(w, `{"choices":[{"message":{"content":"ok"}}]}`)
	}))
	defer server.Close()
	url, closeBridge, err := bridge(server.URL+"/v1", "@chatgpt/test")
	if err != nil {
		t.Fatal(err)
	}
	defer closeBridge()
	for _, status := range []int{200, 502} {
		resp, err := http.Post(url+"/v1beta/models/room:streamGenerateContent", "application/json", strings.NewReader(input))
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != status || status == 200 && !strings.Contains(string(data), `"text":"ok"`) {
			t.Fatal(resp.StatusCode, string(data))
		}
		bad.Store(true)
	}
}
