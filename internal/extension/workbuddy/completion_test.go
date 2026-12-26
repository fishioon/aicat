package workbuddy

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestCollectChat(t *testing.T) {
	const data = `data: {"id":"c","model":"work","choices":[{"delta":{"content":"hello","tool_calls":[]}}]}

data: {"id":"c","choices":[{"delta":{"tool_calls":[{"index":0,"id":"a","function":{"name":"read","arguments":"{"}}]}}]}

data: {"id":"c","choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"}"}}]}}]}

data: {"choices":[],"usage":{"prompt_tokens":11,"completion_tokens":4}}

`
	if _, err := collectChat(strings.NewReader(data)); err == nil {
		t.Fatal("accepted truncated stream")
	}
	res, err := collectChat(strings.NewReader(data + "data: [DONE]\n"))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var r struct {
		Choices []struct {
			Finish  string `json:"finish_reason"`
			Message struct {
				Content string
				Tools   []toolCall `json:"tool_calls"`
			}
		}
		Usage map[string]int
	}
	if err = json.NewDecoder(res.Body).Decode(&r); err != nil {
		t.Fatal(err)
	}
	if len(r.Choices) != 1 || r.Choices[0].Finish != "tool_calls" || r.Choices[0].Message.Content != "hello" || len(r.Choices[0].Message.Tools) != 1 || r.Choices[0].Message.Tools[0].Function.Arguments != "{}" || r.Usage["prompt_tokens"] != 11 {
		t.Fatalf("invalid completion: %+v", r)
	}
}
