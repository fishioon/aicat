package codex

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

type outputItem struct {
	Type, Name, Arguments string
	CallID                string `json:"call_id"`
	Content               []struct{ Text, Refusal string }
}

func (item outputItem) text() string {
	var b strings.Builder
	for _, p := range item.Content {
		b.WriteString(p.Text)
		b.WriteString(p.Refusal)
	}
	return b.String()
}

type result struct {
	ID, Model, Status string
	Created           int64 `json:"created_at"`
	Output            []outputItem
	Usage             struct {
		Input   int `json:"input_tokens"`
		Output  int `json:"output_tokens"`
		Details struct {
			Cached int `json:"cached_tokens"`
		} `json:"input_tokens_details"`
	}
}

func (r result) usage(anthropic bool) object {
	u, cached := r.Usage, r.Usage.Details.Cached
	if anthropic {
		return object{"input_tokens": max(0, u.Input-cached), "cache_read_input_tokens": cached, "output_tokens": u.Output}
	}
	return object{"prompt_tokens": u.Input, "completion_tokens": u.Output, "total_tokens": u.Input + u.Output, "prompt_tokens_details": object{"cached_tokens": cached}}
}

var errResponse = errors.New("ChatGPT 未返回完整响应")

// The backend always streams. Some versions send completed items separately
// and leave the final response.output empty.
func readEvents(src io.Reader, api string, w io.Writer) ([]byte, error) {
	scan := bufio.NewScanner(src)
	scan.Buffer(nil, 64<<20)
	var items []json.RawMessage
	s := streamWriter{w: w, anthropic: api == "anthropic"}
	for scan.Scan() {
		raw, ok := bytes.CutPrefix(scan.Bytes(), []byte("data:"))
		if !ok {
			continue
		}
		var e struct {
			Type, Delta    string
			Response, Item json.RawMessage
		}
		if json.Unmarshal(raw, &e) != nil {
			return nil, errResponse
		}
		switch e.Type {
		case "response.created":
			if w != nil {
				if json.Unmarshal(e.Response, &s.result) != nil {
					return nil, errResponse
				}
				s.start()
			}
		case "response.output_text.delta", "response.refusal.delta":
			if w != nil {
				s.text(e.Delta)
			}
		case "response.output_item.done":
			items = append(items, e.Item)
			if w != nil {
				var item outputItem
				if json.Unmarshal(e.Item, &item) != nil {
					return nil, errResponse
				}
				s.item(item)
			}
		case "error", "response.failed", "response.cancelled":
			return nil, errResponse
		case "response.completed", "response.incomplete":
			var r result
			if json.Unmarshal(e.Response, &r) != nil || r.ID == "" {
				return nil, errResponse
			}
			if len(r.Output) == 0 && len(items) > 0 {
				var fields map[string]json.RawMessage
				if json.Unmarshal(e.Response, &fields) != nil {
					return nil, errResponse
				}
				fields["output"], _ = json.Marshal(items)
				e.Response, _ = json.Marshal(fields)
				if json.Unmarshal(e.Response, &r) != nil {
					return nil, errResponse
				}
			}
			if api == "responses" {
				return e.Response, nil
			}
			if w == nil {
				return r.completion(s.anthropic)
			}
			s.result = r
			if len(items) == 0 {
				for _, item := range r.Output {
					s.item(item)
				}
			}
			s.finish()
			return nil, s.err
		}
		if s.err != nil {
			return nil, s.err
		}
	}
	return nil, errResponse
}

func (r result) stop(anthropic, tool bool) string {
	if anthropic {
		if r.Status == "incomplete" {
			return "max_tokens"
		}
		if tool {
			return "tool_use"
		}
		return "end_turn"
	}
	if r.Status == "incomplete" {
		return "length"
	}
	if tool {
		return "tool_calls"
	}
	return "stop"
}
func (i outputItem) tool() object {
	return object{"id": i.CallID, "type": "function", "function": object{"name": i.Name, "arguments": i.Arguments}}
}
func (r result) completion(anthropic bool) ([]byte, error) {
	var text strings.Builder
	var calls []object
	blocks := []object{}
	for _, item := range r.Output {
		switch item.Type {
		case "message":
			t := item.text()
			text.WriteString(t)
			blocks = append(blocks, object{"type": "text", "text": t})
		case "function_call":
			calls = append(calls, item.tool())
			if anthropic {
				if !json.Valid([]byte(item.Arguments)) {
					return nil, errResponse
				}
				blocks = append(blocks, object{"type": "tool_use", "name": item.Name, "id": item.CallID, "input": json.RawMessage(item.Arguments)})
			}
		}
	}
	reason := r.stop(anthropic, len(calls) > 0)
	if anthropic {
		return json.Marshal(object{"id": r.ID, "type": "message", "role": "assistant", "model": r.Model, "content": blocks, "usage": r.usage(true), "stop_reason": reason, "stop_sequence": nil})
	}
	msg := object{"role": "assistant", "content": text.String()}
	if len(calls) > 0 {
		msg["tool_calls"] = calls
	}
	return json.Marshal(object{"id": r.ID, "object": "chat.completion", "model": r.Model, "created": r.Created, "usage": r.usage(false), "choices": []object{{"index": 0, "message": msg, "finish_reason": reason}}})
}

type streamWriter struct {
	result
	w                                     io.Writer
	anthropic, started, textOpen, hasText bool
	block, tools                          int
	err                                   error
}

func (s *streamWriter) emit(event string, v object) {
	if s.err != nil {
		return
	}
	prefix := ""
	if event != "" {
		v["type"] = event
		prefix = "event: " + event + "\n"
	}
	data, err := json.Marshal(v)
	if err != nil {
		s.err = err
		return
	}
	_, s.err = fmt.Fprintf(s.w, "%sdata: %s\n\n", prefix, data)
}
func (s *streamWriter) chunk(delta object, stop any) {
	s.emit("", object{"id": s.ID, "object": "chat.completion.chunk", "model": s.Model, "created": s.Created, "choices": []object{{"index": 0, "delta": delta, "finish_reason": stop}}})
}
func (s *streamWriter) start() {
	if s.started {
		return
	}
	s.started = true
	if s.anthropic {
		s.emit("message_start", object{"message": object{"id": s.ID, "type": "message", "role": "assistant", "model": s.Model, "content": []object{}, "usage": s.usage(true), "stop_reason": nil, "stop_sequence": nil}})
	} else {
		s.chunk(object{"role": "assistant"}, nil)
	}
}
func (s *streamWriter) text(delta string) {
	s.start()
	if s.anthropic {
		if !s.textOpen {
			s.emit("content_block_start", object{"index": s.block, "content_block": object{"type": "text", "text": ""}})
		}
		s.emit("content_block_delta", object{"index": s.block, "delta": object{"type": "text_delta", "text": delta}})
	} else {
		s.chunk(object{"content": delta}, nil)
	}
	s.textOpen = true
	s.hasText = s.hasText || delta != ""
}
func (s *streamWriter) closeBlock() {
	if s.anthropic {
		s.emit("content_block_stop", object{"index": s.block})
	}
	s.block++
	s.textOpen = false
}
func (s *streamWriter) item(item outputItem) {
	s.start()
	switch item.Type {
	case "message":
		if !s.textOpen {
			s.text(item.text())
		}
		s.closeBlock()
	case "function_call":
		if s.textOpen {
			s.closeBlock()
		}
		if s.anthropic {
			s.emit("content_block_start", object{"index": s.block, "content_block": object{"type": "tool_use", "id": item.CallID, "name": item.Name, "input": object{}}})
			s.emit("content_block_delta", object{"index": s.block, "delta": object{"type": "input_json_delta", "partial_json": item.Arguments}})
			s.closeBlock()
		} else {
			tool := item.tool()
			tool["index"] = s.tools
			s.chunk(object{"tool_calls": []object{tool}}, nil)
		}
		s.tools++
	}
}
func (s *streamWriter) finish() {
	s.start()
	if s.textOpen {
		s.closeBlock()
	}
	stop := s.stop(s.anthropic, s.tools > 0)
	if s.anthropic {
		s.emit("message_delta", object{"delta": object{"stop_reason": stop, "stop_sequence": nil}, "usage": s.usage(true)})
		s.emit("message_stop", object{})
	} else {
		// Chat clients expect a content delta even when the last tool completed the turn.
		if !s.hasText && s.tools == 0 {
			s.chunk(object{"content": " "}, nil)
		}
		s.chunk(object{}, stop)
		s.emit("", object{"id": s.ID, "object": "chat.completion.chunk", "created": s.Created, "model": s.Model, "choices": []object{}, "usage": s.usage(false)})
		if s.err == nil {
			_, s.err = io.WriteString(s.w, "data: [DONE]\n\n")
		}
	}
}
