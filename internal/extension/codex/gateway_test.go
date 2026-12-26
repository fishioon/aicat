package codex

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestModelRequest(t *testing.T) {
	for _, tc := range []struct{ api, body string }{
		{"responses", `{"input":"hello","store":true,"temperature":1,"tools":[{"type":"function","name":"echo"}]}`},
		{"chat", `{"messages":[{"role":"user","content":"hello"},{"role":"assistant","tool_calls":[{"id":"one","function":{"name":"echo","arguments":"{}"}}]},{"role":"tool","tool_call_id":"one","content":"yes"}],"tools":[{"type":"function","function":{"name":"echo"}}]}`},
		{"anthropic", `{"system":[{"type":"text","text":"rules"}],"messages":[{"role":"user","content":"hello"},{"role":"assistant","content":[{"type":"tool_use","id":"one","name":"echo","input":{}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"one","content":"yes"}]}],"tools":[{"name":"echo","input_schema":{"type":"object"}}]}`},
	} {
		var q map[string]json.RawMessage
		if err := json.Unmarshal([]byte(tc.body), &q); err != nil {
			t.Fatal(err)
		}
		body, stream, err := requestBody("fixture", tc.api, q)
		if err != nil || stream || bytes.Contains(body, []byte("temperature")) {
			t.Fatalf("%s: %s %v", tc.api, body, err)
		}
		for _, want := range []string{`"stream":true`, `"store":false`, `"model":"fixture"`, `"name":"echo"`, "hello"} {
			if !strings.Contains(string(body), want) {
				t.Fatalf("%s: %s", tc.api, body)
			}
		}
		if tc.api != "responses" && !strings.Contains(string(body), "function_call_output") {
			t.Fatal(string(body))
		}
	}
}

func TestModelReplies(t *testing.T) {
	const events = `data: {"type":"response.created","response":{"id":"r","model":"m"}}

data: {"type":"response.output_text.delta","delta":"hello"}

data: {"type":"response.output_item.done","item":{"type":"message","content":[{"type":"output_text","text":"hello"}]}}

data: {"type":"response.output_item.done","item":{"type":"function_call","name":"echo","call_id":"call","arguments":"{}"}}

data: {"type":"response.completed","response":{"id":"r","model":"m","output":[],"usage":{"input_tokens":16,"output_tokens":4}}}

`
	for _, api := range []string{"responses", "chat", "anthropic"} {
		data, err := readEvents(strings.NewReader(events), api, nil)
		if err != nil || !json.Valid(data) || !bytes.Contains(data, []byte("echo")) || !bytes.Contains(data, []byte("hello")) {
			t.Fatalf("%s: %s %v", api, data, err)
		}
		if api == "responses" {
			continue
		}
		var stream bytes.Buffer
		_, err = readEvents(strings.NewReader(events), api, &stream)
		want := "[DONE]"
		if api == "anthropic" {
			want = "event: message_stop"
		}
		if err != nil || strings.Count(stream.String(), "hello") != 1 || !strings.Contains(stream.String(), want) || !strings.Contains(stream.String(), "echo") {
			t.Fatal(stream.String(), err)
		}
	}
	if _, err := readEvents(strings.NewReader(events[:110]), "chat", nil); err == nil {
		t.Fatal("accepted truncated stream")
	}
}
