package cliagent_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fishioon/aicat/internal/agent"
	"github.com/fishioon/aicat/internal/extension/agy"
	"github.com/fishioon/aicat/internal/extension/claude"
	"github.com/fishioon/aicat/internal/extension/cliagent"
	"github.com/fishioon/aicat/internal/extension/workbuddy"
)

func TestRoomCLIIsolation(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "unrelated-secret")
	t.Setenv("ANTHROPIC_API_KEY", "unrelated-secret")
	t.Setenv("GEMINI_API_KEY", "unrelated-secret")
	for id, def := range map[string]agent.Definition{claude.ID: claude.Definition(), workbuddy.ID: workbuddy.Definition(), agy.ID: agy.Definition()} {
		t.Run(id, func(t *testing.T) {
			rt := agent.Runtime{Home: t.TempDir(), ModelBaseURL: "http://127.0.0.1:9981/v1", MCPURL: "http://127.0.0.1:9981/mcp"}
			d := def.New(rt)
			defer d.Close()
			room := agent.RoomSession{Token: "grant-for-this-room", Headers: map[string]string{"X-Aicat-Room": "a"}}
			room.Agent, room.Model = id, "@chatgpt/test"
			if _, _, err := d.Open(t.Context(), agent.Command{}, room, agent.Resume{ThreadID: "../other"}); err == nil {
				t.Fatal("accepted path outside session")
			}
			session, _, err := d.Open(t.Context(), agent.Command{}, room, agent.Resume{})
			if err != nil {
				t.Fatal(err)
			}
			defer session.Close()
			s := session.(*cliagent.Session)
			if strings.Contains(strings.Join(s.Env, " "), "unrelated-secret") || !strings.HasPrefix(s.Home, rt.Home+string(os.PathSeparator)) {
				t.Fatal("inherited host profile")
			}
			name := "mcp.json"
			if id == agy.ID {
				name = ".gemini/config/mcp_config.json"
			}
			file := filepath.Join(s.Home, name)
			raw, err := os.ReadFile(file)
			if err != nil || !strings.Contains(string(raw), "Bearer "+room.Token) || !strings.Contains(string(raw), rt.MCPURL) {
				t.Fatal("missing scoped MCP grant", err)
			}
			session.Close()
			if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("retained room grant", err)
			}
		})
	}
}
