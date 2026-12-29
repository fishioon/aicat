package codex

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fishioon/aicat/internal/agent"
)

// Run the protocol over real stdio, without opening a browser or using credentials.
func TestLoginServer(t *testing.T) {
	mode := os.Getenv("AICAT_TEST_LOGIN")
	if mode == "" {
		return
	}
	home := os.Getenv("CODEX_HOME")
	args := strings.Join(os.Args, " ")
	if !strings.HasSuffix(home, filepath.Join("agents", "codex", "account")) || os.Getenv("OPENAI_API_KEY") != "" ||
		os.Getenv("CODEX_API_KEY") != "" || !strings.Contains(args, "--forced-login-method chatgpt") ||
		!strings.Contains(args, `cli_auth_credentials_store="file"`) || strings.Contains(args, "mcp_servers") ||
		strings.Contains(args, "model_providers.aicat") || strings.Contains(args, "model_catalog_json") {
		os.Exit(2)
	}
	scan := bufio.NewScanner(os.Stdin)
	out := json.NewEncoder(os.Stdout)
	signedIn := false
	for scan.Scan() {
		var req struct {
			ID     int
			Method string
			Params struct{ Type, LoginID string }
		}
		if json.Unmarshal(scan.Bytes(), &req) != nil {
			os.Exit(3)
		}
		result := map[string]any{}
		switch req.Method {
		case "initialize":
		case "initialized":
			continue
		case "account/read":
			if signedIn {
				result["account"] = map[string]string{"type": "chatgpt"}
			}
		case "account/login/start":
			if req.Params.Type != "chatgpt" {
				os.Exit(4)
			}
			link := "https://auth.openai.com/example"
			if mode == "invalid" {
				link = "https://auth.openai.com.example.org/example"
			}
			result = map[string]any{"type": "chatgpt", "loginId": "test", "authUrl": link}
		case "account/login/cancel":
			if req.Params.LoginID != "test" || os.WriteFile(filepath.Join(home, "cancelled"), nil, 0600) != nil {
				os.Exit(5)
			}
		case "model/list":
			if !signedIn {
				os.Exit(6)
			}
			result["data"] = []map[string]string{{"model": "alpha"}}
			if mode == "cycle" {
				result["nextCursor"] = "repeated"
			}
		default:
			os.Exit(7)
		}
		_ = out.Encode(map[string]any{"id": req.ID, "result": result})
		if req.Method == "account/login/start" {
			done := func(id string, ok bool) {
				_ = out.Encode(map[string]any{"method": "account/login/completed", "params": map[string]any{"loginId": id, "success": ok}})
			}
			done("unrelated", false)
			if mode != "cancel" && mode != "invalid" {
				signedIn = mode != "failure"
				done("test", signedIn)
			}
		}
	}
	os.Exit(0)
}

func TestAccountLogin(t *testing.T) {
	for _, mode := range []string{"success", "cancel", "invalid", "failure", "cycle"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("AICAT_TEST_LOGIN", mode)
			t.Setenv("CODEX_HOME", t.TempDir())
			t.Setenv("OPENAI_API_KEY", "fixture")
			t.Setenv("CODEX_API_KEY", "fixture")
			o := agent.Runtime{Home: t.TempDir(), MCPURL: "http://localhost", ModelBaseURL: "http://localhost"}
			cmd := agent.Command{Command: os.Args[0], Args: []string{"-test.run=^TestLoginServer$", "--"}}
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			opened := false
			_, err := login(ctx, cmd, o, func(link string) error {
				if link != "https://auth.openai.com/example" {
					t.Fatal("opened an untrusted URL")
				}
				opened = true
				if mode == "cancel" {
					cancel()
				}
				return nil
			})
			if opened != (mode != "invalid") || (err == nil) != (mode == "success") || errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("opened=%v err=%v", opened, err)
			}
			if mode == "cancel" && !errors.Is(err, context.Canceled) {
				t.Fatalf("lost cancellation: %v", err)
			}
			if mode == "cycle" && !strings.Contains(err.Error(), "分页") {
				t.Fatalf("expected pagination error: %v", err)
			}
			_, err = os.Stat(filepath.Join(o.Home, "agents", "codex", "account", "cancelled"))
			if (err == nil) != (mode == "cancel" || mode == "invalid") {
				t.Fatal("incorrect login cancellation")
			}
		})
	}
}
