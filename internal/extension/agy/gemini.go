package agy

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/fishioon/aicat/internal/kit"
	"github.com/fishioon/aicat/internal/usage"
)

type object = map[string]any
type content struct {
	Role  string
	Parts []struct {
		Text         string
		Thought      bool
		FunctionCall *struct {
			Name, ID string
			Args     json.RawMessage
		}
		FunctionResponse *struct {
			Name, ID string
			Response json.RawMessage
		}
		InlineData *struct{ MimeType, Data string }
	}
}
type request struct {
	SystemInstruction content
	Contents          []content
	Tools             []struct {
		FunctionDeclarations []struct {
			Name, Description                string
			Parameters, ParametersJsonSchema object
		}
	}
}

// The Google CLI speaks generateContent. Expose a single model for this
// session only and let AICat recheck the selected provider on every turn.
func bridge(base, model string) (string, func(), error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", nil, err
	}
	root := "/" + rand.Text()
	client := kit.DirectClient(10 * time.Minute)
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	mux := http.NewServeMux()
	mux.HandleFunc("POST "+root+"/v1beta/models/room:streamGenerateContent", func(w http.ResponseWriter, r *http.Request) {
		var req request
		if r.Header.Get("Origin") != "" || r.Host != l.Addr().String() || json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<20)).Decode(&req) != nil {
			http.Error(w, "invalid request", 400)
			return
		}
		result, err := req.generate(r.Context(), client, base, model)
		if err != nil {
			http.Error(w, err.Error(), 502)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "data: %s\n\n", result)
	})
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go srv.Serve(l)
	return "http://" + l.Addr().String() + root, func() { srv.Close(); client.CloseIdleConnections() }, nil
}

func schema(m object) {
	if t, ok := m["type"].(string); ok {
		m["type"] = strings.ToLower(t)
	}
	for _, v := range m {
		switch x := v.(type) {
		case object:
			schema(x)
		case []any:
			for _, item := range x {
				if p, ok := item.(object); ok {
					schema(p)
				}
			}
		}
	}
}
func (r request) chat(model string) (object, map[string]bool) {
	var messages, tools []object
	allowed := map[string]bool{}
	for _, t := range r.Tools {
		for _, f := range t.FunctionDeclarations {
			if f.Name != "call_mcp_tool" && !strings.HasPrefix(f.Name, "mcp_aicat_") && !strings.HasPrefix(f.Name, "mcp__aicat__") {
				continue
			}
			params := f.ParametersJsonSchema
			if params == nil {
				params = f.Parameters
			}
			if params == nil {
				params = object{"type": "object"}
			}
			schema(params)
			tools = append(tools, object{"type": "function", "function": object{"name": f.Name, "description": f.Description, "parameters": params}})
			allowed[f.Name] = true
		}
	}
	for _, p := range r.SystemInstruction.Parts {
		if p.Text != "" {
			messages = append(messages, object{"role": "system", "content": p.Text})
		}
	}
	pending := map[string][]string{}
	for i, c := range r.Contents {
		role := "user"
		if c.Role == "model" {
			role = "assistant"
		}
		var calls []object
		var text strings.Builder
		for j, p := range c.Parts {
			if p.Thought {
				continue
			}
			switch {
			case p.FunctionCall != nil:
				f := p.FunctionCall
				id := f.ID
				if id == "" {
					id = fmt.Sprintf("call_%d_%d", i, j)
				}
				pending[f.Name] = append(pending[f.Name], id)
				calls = append(calls, object{"id": id, "type": "function", "function": object{"name": f.Name, "arguments": string(f.Args)}})
			case p.FunctionResponse != nil:
				f := p.FunctionResponse
				id := f.ID
				if ids := pending[f.Name]; len(ids) > 0 {
					if id == "" {
						id = ids[0]
					}
					pending[f.Name] = ids[1:]
				}
				messages = append(messages, object{"role": "tool", "tool_call_id": id, "content": string(f.Response)})
			case p.InlineData != nil:
				image := p.InlineData
				messages = append(messages, object{"role": role, "content": []object{{"type": "image_url", "image_url": object{"url": "data:" + image.MimeType + ";base64," + image.Data}}}})
			default:
				text.WriteString(p.Text)
			}
		}
		if text.Len() > 0 || len(calls) > 0 {
			m := object{"role": role, "content": text.String()}
			if len(calls) > 0 {
				m["tool_calls"] = calls
			}
			messages = append(messages, m)
		}
	}
	body := object{"model": model, "messages": messages, "stream": false}
	if len(tools) > 0 {
		body["tools"] = tools
	}
	return body, allowed
}
func (r request) generate(ctx context.Context, c *http.Client, base, model string) ([]byte, error) {
	q, allowed := r.chat(model)
	body, err := json.Marshal(q)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", base+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(usage.AgentHeader, "Antigravity CLI")
	res, err := c.Do(req)
	if err != nil {
		return nil, errors.New("本机网关不可用")
	}
	defer res.Body.Close()
	var out struct {
		Choices []struct {
			Message struct {
				Content string
				Calls   []struct {
					ID       string
					Function struct{ Name, Arguments string }
				} `json:"tool_calls"`
			}
		}
		Usage struct {
			Prompt     int `json:"prompt_tokens"`
			Completion int `json:"completion_tokens"`
		}
	}
	if res.StatusCode != 200 || json.NewDecoder(io.LimitReader(res.Body, 64<<20)).Decode(&out) != nil || len(out.Choices) == 0 {
		return nil, errors.New("对话模型未返回有效结果")
	}
	m := out.Choices[0].Message
	var parts []object
	if m.Content != "" {
		parts = append(parts, object{"text": m.Content})
	}
	for _, call := range m.Calls {
		if !allowed[call.Function.Name] || !json.Valid([]byte(call.Function.Arguments)) {
			return nil, errors.New("模型请求了无效的工具")
		}
		parts = append(parts, object{"functionCall": object{"id": call.ID, "name": call.Function.Name, "args": json.RawMessage(call.Function.Arguments)}})
	}
	if len(parts) == 0 {
		// A tool can be the entire reply. End the turn without replaying it.
		parts = []object{{"text": ""}}
	}
	return json.Marshal(object{"candidates": []object{{"index": 0, "content": object{"role": "model", "parts": parts}, "finishReason": "STOP"}}, "usageMetadata": object{"promptTokenCount": out.Usage.Prompt, "candidatesTokenCount": out.Usage.Completion, "totalTokenCount": out.Usage.Prompt + out.Usage.Completion}})
}
