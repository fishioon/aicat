package workbuddy

import (
	"bytes"
	"encoding/json"
	"errors"
	"path/filepath"

	"github.com/fishioon/aicat/internal/agent"
	"github.com/fishioon/aicat/internal/extension/cliagent"
	"github.com/fishioon/aicat/internal/extension/workbuddy/spec"
)

const ID = spec.ID

type adapter struct{}

func Definition() agent.Definition {
	d := cliagent.Definition(adapter{})
	d.Account = &agent.AccountActions{Login: login, Logout: logout}
	newCLI := d.New
	d.New = func(o agent.Runtime) agent.Driver {
		return &accountDriver{Driver: newCLI(o), home: o.Home}
	}
	return d
}
func (adapter) Result(out []byte) (string, error) {
	for _, line := range bytes.Split(out, []byte("\n")) {
		var frame struct{ Type string }
		if json.Unmarshal(line, &frame) == nil && frame.Type == "result" {
			return cliagent.PrintResult(line)
		}
	}
	return "", errors.New("WorkBuddy 未返回执行结果")
}
func (adapter) Configure(s *cliagent.Session) error {
	if s.Runtime.UseAccount {
		if err := privateURL(s); err != nil {
			return err
		}
	}
	cfg := filepath.Join(s.Home, ".codebuddy")
	s.Env = append(s.Env, "DISABLE_AUTOUPDATER=1", "ENABLE_TOOL_SEARCH=false", "CODEBUDDY_DEFER_TOOL_LOADING=false", "CODEBUDDY_CONFIG_DIR="+cfg, "WORKBUDDY_CONFIG_DIR="+cfg)
	model := map[string]any{"id": s.Room.Model, "name": s.Room.Model, "vendor": "aicat", "url": s.ModelURL + "/chat/completions", "apiKey": "aicat", "maxInputTokens": 128000, "maxOutputTokens": 8192, "supportsToolCall": true, "supportsImages": true}
	if _, err := s.Config(".codebuddy/models.json", map[string]any{"models": []any{model}}); err != nil {
		return err
	}
	return s.PrintArgs("custom-local:"+s.Room.Model, "stream-json", "mcp__aicat__*")
}
