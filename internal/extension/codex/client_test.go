//go:build !windows

package codex

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/fishioon/aicat/internal/agent"
	layout "github.com/fishioon/aicat/internal/home"
)

func TestCodexUsesIsolatedCodexHome(t *testing.T) {
	home := t.TempDir()
	workspace := t.TempDir()
	systemCodex := t.TempDir()
	t.Setenv("CODEX_HOME", systemCodex)
	t.Setenv("https_proxy", "http://inherited")
	t.Setenv("CODEX_CA_CERTIFICATE", "inherited")

	outFile := filepath.Join(home, "captured-codex-home")
	fakeCodex := filepath.Join(home, "fake-codex")
	script := "#!/bin/sh\n[ \"$https_proxy\" = http://managed ] && [ \"$CODEX_CA_CERTIFICATE\" = public.pem ] || exit 1\nprintf '%s\\n' \"$@\" > '" + outFile + ".args'\nprintf '%s' \"$CODEX_HOME\" > '" + outFile + "'\nIFS= read -r _\nprintf '%s\\n' '{\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{}}'\nwhile IFS= read -r _; do :; done\n"
	if err := os.WriteFile(fakeCodex, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}

	client, err := startCodexClient(agent.Command{Command: fakeCodex, NetworkEnv: []string{"https_proxy=http://managed", "CODEX_CA_CERTIFICATE=public.pem"}}, workspace, agent.Runtime{
		Home:         home,
		ModelBaseURL: "http://127.0.0.1:1/v1",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Stop()
	argv, err := os.ReadFile(outFile + ".args")
	if err != nil {
		t.Fatal(err)
	}
	args := strings.Split(strings.TrimSpace(string(argv)), "\n")
	if len(args) < 2 || args[0] != "app-server" || args[1] != "--stdio" {
		t.Fatalf("missing native protocol: %q", args)
	}
	for _, want := range []string{
		"features.respect_system_proxy=false",
		`model_provider="aicat"`,
		"model_catalog_json=" + strconv.Quote(catalogPath(home)),
		"model_auto_compact_token_limit=200000",
		"model_post_turn_compact_threshold_percent=15",
		"features.multi_agent_v2.multi_agent_mode_hint_text=" + strconv.Quote(codexDelegation),
		`default_permissions="aicat-room"`,
	} {
		if i := slices.Index(args, want); i < 1 || args[i-1] != "-c" {
			t.Errorf("missing configuration %q", want)
		}
	}

	want := filepath.Join(home, "agents", "codex", "gateway")
	var got string
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if b, err := os.ReadFile(outFile); err == nil && string(b) == want {
			got = string(b)
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got != want {
		t.Fatalf("CODEX_HOME = %q, want %q", got, want)
	}
	if info, err := os.Stat(want); err != nil || !info.IsDir() {
		t.Fatalf("isolated CODEX_HOME dir missing: %v", err)
	}
}

func TestRoomMessageFormatAccess(t *testing.T) {
	home := t.TempDir()
	resolved, err := filepath.EvalSymlinks(home)
	if err != nil {
		t.Fatal(err)
	}
	for _, sshDir := range []string{"", filepath.Join(home, "ssh")} {
		rules := roomFilesystem(agent.Runtime{Home: home}, sshDir)
		if rules[layout.MessageFormat(resolved)] != "read" || rules[layout.Cache(resolved)] != "" || rules[resolved] != "deny" {
			t.Fatalf("only the shared message reference should be readable under cache: %v", rules)
		}
	}
}
