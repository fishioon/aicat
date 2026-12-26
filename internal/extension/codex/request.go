package codex

import (
	"encoding/json"
	"errors"
	"strings"
)

type object = map[string]any

var invalidInput = errors.New("ChatGPT 不支持该请求格式，请提供完整对话和兼容的工具定义")

func requestBody(model, api string, q map[string]json.RawMessage) ([]byte, bool, error) {
	var stream bool
	if raw := q["stream"]; raw != nil && json.Unmarshal(raw, &stream) != nil {
		return nil, false, invalidInput
	}
	body := object{"model": model, "stream": true, "store": false, "instructions": ""}
	switch api {
	case "responses":
		for _, key := range []string{"instructions", "input", "tools", "tool_choice", "parallel_tool_calls", "reasoning", "text", "include", "prompt_cache_key"} {
			if v := q[key]; v != nil && string(v) != "null" {
				body[key] = v
			}
		}
		if body["input"] == nil || q["previous_response_id"] != nil && string(q["previous_response_id"]) != "null" {
			return nil, false, invalidInput
		}
		var text string
		if json.Unmarshal(q["input"], &text) == nil {
			body["input"] = []object{message("user", text)}
		}
	case "chat", "anthropic":
		if err := translateMessages(body, q, api); err != nil {
			return nil, false, err
		}
	default:
		return nil, false, invalidInput
	}
	data, err := json.Marshal(body)
	return data, stream, err
}

func message(role, text string) object {
	kind := "input_text"
	if role == "assistant" {
		kind = "output_text"
	}
	if role == "system" {
		role = "developer"
	}
	return object{"type": "message", "role": role, "content": []object{{"type": kind, "text": text}}}
}

type function struct {
	Name, Description, Arguments string
	Parameters                   json.RawMessage
	Strict                       *bool
}
type part struct {
	Type, Text, ID, Name string
	Input, Content       json.RawMessage
	ToolUseID            string               `json:"tool_use_id"`
	ImageURL             struct{ URL string } `json:"image_url"`
	Source               struct {
		Type, URL, Data string
		MediaType       string `json:"media_type"`
	}
}
type chatMessage struct {
	Role       string
	Content    json.RawMessage
	ToolCallID string `json:"tool_call_id"`
	Calls      []struct {
		ID       string
		Function function
	} `json:"tool_calls"`
}

func plainText(raw json.RawMessage) (string, error) {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s, nil
	}
	var blocks []part
	if json.Unmarshal(raw, &blocks) != nil {
		return "", invalidInput
	}
	var lines []string
	for _, p := range blocks {
		if p.Type != "text" {
			return "", invalidInput
		}
		lines = append(lines, p.Text)
	}
	return strings.Join(lines, "\n"), nil
}

func translateMessages(body object, q map[string]json.RawMessage, api string) error {
	var msgs []chatMessage
	if json.Unmarshal(q["messages"], &msgs) != nil || len(msgs) == 0 {
		return invalidInput
	}
	if q["system"] != nil {
		s, err := plainText(q["system"])
		if err != nil {
			return err
		}
		body["instructions"] = s
	}
	var input []object
	for _, m := range msgs {
		switch m.Role {
		case "tool":
			text, err := plainText(m.Content)
			if err != nil || m.ToolCallID == "" {
				return invalidInput
			}
			input = append(input, object{"type": "function_call_output", "call_id": m.ToolCallID, "output": text})
			continue
		case "user", "assistant", "system", "developer":
		default:
			return invalidInput
		}
		var blocks []part
		var text string
		if len(m.Content) > 0 && string(m.Content) != "null" {
			if json.Unmarshal(m.Content, &text) == nil {
				blocks = []part{{Type: "text", Text: text}}
			} else if json.Unmarshal(m.Content, &blocks) != nil {
				return invalidInput
			}
		}
		for _, p := range blocks {
			switch p.Type {
			case "text":
				input = append(input, message(m.Role, p.Text))
			case "image_url", "image":
				url := p.ImageURL.URL
				if p.Type == "image" {
					url = p.Source.URL
					if p.Source.Type == "base64" {
						url = "data:" + p.Source.MediaType + ";base64," + p.Source.Data
					}
				}
				if url == "" {
					return invalidInput
				}
				input = append(input, object{"type": "message", "role": m.Role, "content": []object{{"type": "input_image", "image_url": url}}})
			case "tool_use":
				input = append(input, object{"type": "function_call", "call_id": p.ID, "name": p.Name, "arguments": string(p.Input)})
			case "tool_result":
				text, err := plainText(p.Content)
				if err != nil {
					return err
				}
				input = append(input, object{"type": "function_call_output", "call_id": p.ToolUseID, "output": text})
			case "thinking", "redacted_thinking":
			default:
				return invalidInput
			}
		}
		for _, call := range m.Calls {
			input = append(input, object{"type": "function_call", "call_id": call.ID, "name": call.Function.Name, "arguments": call.Function.Arguments})
		}
	}
	if len(input) == 0 {
		return invalidInput
	}
	body["input"] = input
	if v := q["reasoning_effort"]; v != nil {
		body["reasoning"] = object{"effort": v}
	}
	if v := q["parallel_tool_calls"]; v != nil {
		body["parallel_tool_calls"] = v
	}
	if v := q["response_format"]; v != nil {
		var format struct {
			Type   string
			Schema json.RawMessage `json:"json_schema"`
		}
		if json.Unmarshal(v, &format) != nil {
			return invalidInput
		}
		f := object{}
		if format.Type == "json_schema" && (json.Unmarshal(format.Schema, &f) != nil || f == nil) {
			return invalidInput
		}
		f["type"] = format.Type
		body["text"] = object{"format": f}
	}
	if v := q["tools"]; v != nil {
		var tools []struct {
			Function          function
			Name, Description string
			Schema            json.RawMessage `json:"input_schema"`
		}
		if json.Unmarshal(v, &tools) != nil {
			return invalidInput
		}
		var out []object
		for _, tool := range tools {
			f := tool.Function
			if api == "anthropic" {
				f = function{Name: tool.Name, Description: tool.Description, Parameters: tool.Schema}
			}
			if f.Name == "" {
				return invalidInput
			}
			item := object{"type": "function", "name": f.Name, "description": f.Description}
			if f.Parameters != nil {
				item["parameters"] = f.Parameters
			}
			if f.Strict != nil {
				item["strict"] = *f.Strict
			}
			out = append(out, item)
		}
		if len(out) > 0 {
			body["tools"] = out
		}
	}
	if v := q["tool_choice"]; v != nil {
		var mode string
		if json.Unmarshal(v, &mode) == nil {
			body["tool_choice"] = mode
		} else {
			var choice struct {
				Type, Name string
				Function   function
			}
			if json.Unmarshal(v, &choice) != nil {
				return invalidInput
			}
			switch choice.Type {
			case "any":
				body["tool_choice"] = "required"
			case "auto", "none":
				body["tool_choice"] = choice.Type
			case "tool", "function":
				if choice.Type == "function" {
					choice.Name = choice.Function.Name
				}
				body["tool_choice"] = object{"type": "function", "name": choice.Name}
			default:
				return invalidInput
			}
		}
	}
	return nil
}
