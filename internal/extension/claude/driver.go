package claude

import (
	"strings"

	"github.com/fishioon/aicat/internal/agent"
	"github.com/fishioon/aicat/internal/extension/claude/spec"
	"github.com/fishioon/aicat/internal/extension/cliagent"
)

const ID = spec.ID

type adapter struct{}

func Definition() agent.Definition                { return cliagent.Definition(adapter{}) }
func (adapter) Result(out []byte) (string, error) { return cliagent.PrintResult(out) }
func (adapter) Configure(s *cliagent.Session) error {
	s.Env = append(s.Env, "ANTHROPIC_BASE_URL="+strings.TrimSuffix(s.ModelURL, "/v1"), "ANTHROPIC_AUTH_TOKEN=aicat", "DISABLE_AUTOUPDATER=1", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1", "ENABLE_CLAUDEAI_MCP_SERVERS=0")
	s.Args = []string{"--bare"}
	return s.PrintArgs(s.Room.Model, "json", "mcp__aicat")
}
