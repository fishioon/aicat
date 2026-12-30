package agent

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/fishioon/aicat/internal/config"
)

func TestRoomInstructionBoundary(t *testing.T) {
	room := RoomSession{Workspace: filepath.Join("rooms", "room-a"), MessageFormat: filepath.Join("shared cache", "message-format.md")}
	room.Context = map[string]string{"source": "private-data"}
	room.Headers = map[string]string{"X-Aicat-Peer": "private-peer", "X-Aicat-Room-Kind": "group"}
	base := room.Instructions()
	if strings.Count(base, strconv.Quote(room.MessageFormat)) != 1 {
		t.Fatalf("expected a single quoted reference path: %s", base)
	}
	if !strings.HasPrefix(base, "roomid: room-a\n") || !strings.Contains(base, "messages_send") ||
		strings.Contains(base, "private-") || strings.Contains(base, "proactive: true") || strings.Contains(base, "target_room_id") {
		t.Fatal("default instructions must identify the Room and keep context, headers and proactive mode separate")
	}
	if room.ContextInput() != `{"room_context":{"source":"private-data"}}` {
		t.Fatal("Room context must reach the agent as data")
	}
	room.Trigger.Proactive.Enabled = true
	active := room.Instructions()
	if active != base+"\n群聊主动参与（proactive: true）\n"+proactiveInstructions {
		t.Fatal("proactive mode should only append the group participation guidance")
	}
	room.Prompt = "私云 MCP / GitHub Issue\n  verbatim  "
	if room.Instructions() != active+"\nRoom prompt:\n"+room.Prompt {
		t.Fatal("operator-supplied Room prompt must pass through unchanged")
	}
}

func TestRoomPublicContent(t *testing.T) {
	room := RoomSession{Workspace: "test-room"}
	if strings.Contains(room.Instructions(), "公开目录") {
		t.Fatal("a Room without a publish directory should not advertise one")
	}
	room.Public = &config.PublicContent{Directory: filepath.Join(t.TempDir(), "public files")}
	if got := room.Instructions(); !strings.Contains(got, strconv.Quote(room.Public.Directory)) ||
		strings.Contains(got, "可直接发布") || strings.Contains(got, "index.html") {
		t.Fatal("a directory alone should not imply a public URL")
	}
	room.Public.BaseURL = "https://example.org/pages/"
	got := room.Instructions()
	for _, want := range []string{replyInstructions, strconv.Quote(room.Public.Directory), room.Public.BaseURL, "非敏感内容可直接发布", "隐私和内部资料未经明确授权不得公开"} {
		if strings.Count(got, want) != 1 {
			t.Errorf("expected %q once in %s", want, got)
		}
	}
	room.Prompts.Reply = "custom reply"
	if room.Instructions() != strings.Replace(got, replyInstructions, room.Prompts.Reply, 1) {
		t.Fatal("reply overrides must preserve the public file instructions")
	}
}

func TestProactiveInstructionsOnlyInGroups(t *testing.T) {
	for _, kind := range []string{"direct", ""} {
		room := RoomSession{Workspace: "test-room", Headers: map[string]string{"X-Aicat-Room-Kind": kind}}
		base := room.Instructions()
		room.Trigger.Proactive.Enabled = true
		room.Prompts.Proactive = "custom proactive"
		if room.Instructions() != base {
			t.Errorf("proactive settings changed instructions for room kind %q", kind)
		}
	}
}

func TestRoomPromptOverrides(t *testing.T) {
	room := RoomSession{Workspace: "test-room", Headers: map[string]string{"X-Aicat-Room-Kind": "group"}}
	original := room.Instructions()
	room.Prompts.Reply = "  \n "
	room.Prompts.Proactive = "custom proactive"
	if room.Instructions() != original {
		t.Fatal("empty or inactive overrides should keep the default instructions")
	}
	room.Prompts.Reply = "custom reply"
	room.Prompts.Tasks = "custom tasks"
	room.Trigger.Proactive.Enabled = true
	room.Prompt = "room specific"
	got := room.Instructions()
	if !strings.HasPrefix(got, "roomid: test-room\n"+roomInstructions+"\ncustom reply\ncustom tasks\nroom_type: group\n") ||
		!strings.Contains(got, "proactive: true") || !strings.HasSuffix(got, "\ncustom proactive\nRoom prompt:\nroom specific") {
		t.Fatalf("unexpected instructions: %q", got)
	}
}

func TestHostMCPBoundary(t *testing.T) {
	// Old host versions embedded workflows in Go. Check the source as well as the rendered prompt.
	api := regexp.MustCompile(`(?i)私云\s*MCP|skill://netcat\b|netcat_(?:api|archive)_|mcp__netcat__|\b(?:member|usage)\.me\b|\b(?:space|subscription)\.[a-z_]+|\bgithub\.(?:issue_read|issue_write|search_issues)\b`)
	workflow := regexp.MustCompile(`(?i)私云|虾虾|持续委托|收藏|订阅|账单|\b(?:github|issues?|pull requests?|netcat|xiaxia)\b|skill://`)
	check := func(where, value string, prompt bool) {
		match := api.FindString(value)
		if match == "" && prompt {
			match = workflow.FindString(value)
		}
		if match != "" {
			t.Errorf("AICAT-MSG-002: %s embeds %q. Publish workflows in the service's MCP Skill and discover operations via MCP. Keep RoomSession.instructions service-independent.", where, match)
		}
	}
	room := RoomSession{Workspace: "test-room", Headers: map[string]string{"X-Aicat-Room-Kind": "group"}}
	check("default Room instructions", room.Instructions(), true)
	room.Trigger.Proactive.Enabled = true
	check("proactive Room instructions", room.Instructions(), true)
	guide, err := os.ReadFile(filepath.Join("..", "messages", "format.md"))
	if err != nil {
		t.Fatal(err)
	}
	check("shared message format", string(guide), true)
	// The catalog also lists external modules. Scan every driver shipped in this tree.
	drivers := filepath.Join("..", "..", "internal", "extension") + string(filepath.Separator)
	for _, dir := range []string{"../../cmd", "../../internal"} {
		err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			files := token.NewFileSet()
			file, err := parser.ParseFile(files, path, nil, parser.SkipObjectResolution)
			if err != nil {
				return err
			}
			prompt := file.Name.Name == "agent" || file.Name.Name == "messages" || strings.HasPrefix(filepath.Dir(path), drivers)
			ast.Inspect(file, func(node ast.Node) bool {
				switch n := node.(type) {
				case *ast.ImportSpec:
					return false
				case *ast.CallExpr:
					// Built-in tool descriptions are shown to the model, unlike the provider route.
					fn, ok := n.Fun.(*ast.Ident)
					if file.Name.Name == "mcpserver" && ok && fn.Name == "add" && len(n.Args) >= 3 {
						if desc, ok := n.Args[2].(*ast.BasicLit); ok {
							text, _ := strconv.Unquote(desc.Value)
							check(files.Position(desc.Pos()).String(), text, true)
						}
					}
				case *ast.BasicLit:
					if n.Kind == token.STRING {
						value, _ := strconv.Unquote(n.Value)
						check(files.Position(n.Pos()).String(), value, prompt)
					}
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
