package workbuddy

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
)

type toolCall struct {
	Index    int    `json:"index,omitempty"`
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

// WorkBuddy streams even when the caller (e.g. agy) needs one response.
func collectChat(src io.Reader) (*http.Response, error) {
	var text strings.Builder
	var tools []toolCall
	var id, model, finish string
	var usage json.RawMessage
	var created int64
	scan := bufio.NewScanner(io.LimitReader(src, 64<<20))
	scan.Buffer(nil, 8<<20)
	invalid := errors.New("WorkBuddy 未返回完整响应")
	for scan.Scan() {
		line, ok := strings.CutPrefix(scan.Text(), "data:")
		if !ok {
			continue
		}
		if strings.TrimSpace(line) == "[DONE]" {
			if id == "" {
				return nil, invalid
			}
			msg := map[string]any{"role": "assistant", "content": text.String()}
			if len(tools) > 0 {
				msg["tool_calls"] = tools
			}
			if finish == "" {
				finish = "stop"
				if len(tools) > 0 {
					finish = "tool_calls"
				}
			}
			data, err := json.Marshal(map[string]any{"id": id, "object": "chat.completion", "created": created, "model": model, "usage": usage, "choices": []any{map[string]any{"index": 0, "message": msg, "finish_reason": finish}}})
			if err != nil {
				return nil, err
			}
			return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(bytes.NewReader(data))}, nil
		}
		var event struct {
			ID, Model string
			Created   int64
			Usage     json.RawMessage
			Error     json.RawMessage
			Choices   []struct {
				Finish string `json:"finish_reason"`
				Delta  struct {
					Content string
					Calls   []toolCall `json:"tool_calls"`
				}
			}
		}
		if json.Unmarshal([]byte(line), &event) != nil || event.Error != nil {
			return nil, invalid
		}
		if event.ID != "" {
			id = event.ID
		}
		if event.Model != "" {
			model = event.Model
		}
		if event.Created != 0 {
			created = event.Created
		}
		if len(event.Usage) > 0 && string(event.Usage) != "null" {
			usage = event.Usage
		}
		if len(event.Choices) == 0 {
			continue
		}
		c := event.Choices[0]
		if c.Finish != "" {
			finish = c.Finish
		}
		text.WriteString(c.Delta.Content)
		for _, part := range c.Delta.Calls {
			if part.Index < 0 || part.Index > len(tools) {
				return nil, invalid
			}
			if part.Index == len(tools) {
				tools = append(tools, toolCall{Type: "function"})
			}
			call := &tools[part.Index]
			if part.ID != "" {
				call.ID = part.ID
			}
			if part.Function.Name != "" {
				call.Function.Name = part.Function.Name
			}
			call.Function.Arguments += part.Function.Arguments
		}
	}
	return nil, invalid
}
