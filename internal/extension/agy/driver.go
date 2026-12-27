package agy

import (
	"bytes"
	"encoding/json"
	"errors"

	"github.com/fishioon/aicat/internal/agent"
	"github.com/fishioon/aicat/internal/extension/agy/spec"
	"github.com/fishioon/aicat/internal/extension/cliagent"
)

const ID = spec.ID

type adapter struct{}

func Definition() agent.Definition { return cliagent.Definition(adapter{}) }
func (adapter) Result(out []byte) (string, error) {
	for _, line := range bytes.Split(out, []byte("\n")) {
		var ev struct {
			Event  string
			Result struct {
				ID     string `json:"conversation_id"`
				Status string
			}
		}
		if json.Unmarshal(line, &ev) == nil && ev.Event == "result" && ev.Result.Status != "ERROR" {
			return ev.Result.ID, nil
		}
	}
	return "", errors.New("agy 未返回有效结果")
}
func (adapter) Configure(s *cliagent.Session) error {
	if _, err := s.Config(".gemini/config/mcp_config.json", s.MCP(true)); err != nil {
		return err
	}
	url, closeServer, err := bridge(s.ModelURL, s.Room.Model)
	if err != nil {
		return err
	}
	s.Cleanup = closeServer
	s.Env = append(s.Env, "AGY_CLI_DISABLE_AUTO_UPDATE=1", "GEMINI_API_KEY=aicat", "GOOGLE_GEMINI_BASE_URL="+url)
	settings := object{"modelProvider": "gemini", "customModelsConfig": object{"customModels": object{"aicat/room": object{"apiProvider": "API_PROVIDER_GOOGLE_GEMINI", "modelName": "room"}}}, "permissions": object{"allow": []string{"mcp(aicat/*)"}, "deny": []string{"command(*)", "read_file(*)", "write_file(*)"}}}
	file, err := s.Config("agy.json", settings)
	if err != nil {
		return err
	}
	s.Args = []string{"--settings", file, "--model", "aicat/room", "--sandbox", "--disable-slash-commands", "--input-format", "stream-json", "--output-format", "stream-json"}
	if s.Resume != "" {
		s.Args = append(s.Args, "--conversation", s.Resume)
	}
	s.Input = func(text string) string {
		b, _ := json.Marshal(object{"event": "user", "message": object{"content": text}})
		return string(b) + "\n"
	}
	return nil
}
