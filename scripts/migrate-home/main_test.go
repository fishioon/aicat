package main

import (
	"database/sql"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/fishioon/aicat/internal/config"
	"github.com/fishioon/aicat/internal/extension/agentcatalog"
	layout "github.com/fishioon/aicat/internal/home"
	"github.com/fishioon/aicat/internal/provider"
)

func put(t *testing.T, root, name, contents string) {
	t.Helper()
	path := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(contents), 0644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, root, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestMigrateHome(t *testing.T) {
	root := filepath.Join(t.TempDir(), "old home")
	const yaml = "# preserve\nfutureSetting: keep\nui: {language: en, theme: dark}\n"
	put(t, root, "aicat.yaml", yaml)
	put(t, root, "providers.json", `{"providers":[{"id":"old","name":"test","baseUrl":"https://example.com/v1","key":"fixture-secret","icon":"picture","enabled":["first"]},{"id":"local","name":"local","baseUrl":"http://localhost:8080","disabled":["keep"]}]}`)
	put(t, root, "provider-models.json", `{"old":{"models":[{"id":"first"},{"id":"second"}]}}`)
	paths := map[string]string{
		"mcp-token":                        "credentials/mcp-token",
		"ca/mitmproxy-ca.pem":              "credentials/ca/mitmproxy-ca.pem",
		"mcp-credentials/token-1":          "credentials/mcp/token-1",
		"credentials/accounts/test/a":      "credentials/accounts/test/a",
		"tailnet/a/identity.json":          "credentials/tailnet/a/identity.json",
		"usage.jsonl":                      "state/usage.jsonl",
		"channel-catalog.json":             "state/channel-catalog.json",
		"agent-sessions/acp-test/auth":     "agents/acp-test/account/auth",
		"agent-sessions-alt/acp-test/auth": "agents/acp-test/gateway/auth",
		"codex/threads":                    "agents/codex/gateway/threads",
		"codex-account/auth":               "agents/codex/account/auth",
		"rooms/abc/context/messages.log":   "rooms/abc/context/messages.log",
		"state/channels/http/a":            "state/channels/http/a",
		"plugins/sample/current.json":      "plugins/sample/current.json",
	}
	for _, p := range agentcatalog.Packages() {
		if p.Protocol == "acp" && p.ModelAPI != "" {
			paths["agent-sessions/"+p.ID+"/history"] = "agents/" + p.ID + "/gateway/history"
		}
	}
	for name := range paths {
		put(t, root, name, name)
	}
	// Simulate a stopped process with a committed row still in WAL.
	source := filepath.Join(t.TempDir(), "live.db")
	db, err := sql.Open("sqlite", source)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec("PRAGMA journal_mode=WAL; CREATE TABLE history(n); INSERT INTO history VALUES(42)"); err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"", "-wal", "-shm"} {
		put(t, root, "rooms.db"+suffix, read(t, filepath.Dir(source), filepath.Base(source)+suffix))
	}
	if _, err = migrate(root, true); err != nil {
		t.Fatal(err)
	}
	if read(t, root, "aicat.yaml") != yaml {
		t.Fatal("check mutated source")
	}
	if _, err = migrate(root, false); err != nil {
		t.Fatal(err)
	}
	if err = layout.Check(root); err != nil {
		t.Fatal(err)
	}
	if _, err = migrate(root, false); err != nil {
		t.Fatal(err)
	}
	if read(t, root+".before-layout", "aicat.yaml") != yaml {
		t.Fatal("backup changed")
	}
	for name, dest := range paths {
		if read(t, root, dest) != name || read(t, root+".before-layout", name) != name {
			t.Errorf("lost %s", name)
		}
	}
	for _, name := range []string{"aicat.yaml", "credentials/mcp-token", "credentials/providers.json", "credentials/ca/mitmproxy-ca.pem", "state/rooms.db"} {
		if info, err := os.Stat(filepath.Join(root, name)); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
			t.Errorf("expected private file %s", name)
		}
	}
	got := read(t, root, "aicat.yaml")
	if strings.Contains(got, "fixture-secret") || !strings.Contains(got, "futureSetting: keep") || !strings.Contains(got, "# preserve") {
		t.Fatal("unexpected YAML contents")
	}
	cfg, err := config.Load(root)
	if err != nil || len(cfg.Providers) != 2 || !slices.Equal(cfg.Providers[1].Disabled, []string{"keep"}) {
		t.Fatal("lost provider settings", err)
	}
	store, err := provider.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	list, _ := store.Snapshot()
	if len(list) != 2 || list[0].Icon != "picture" || list[0].KeyHint != "cret" || !slices.Equal(list[0].Enabled, []string{"first"}) {
		t.Fatal("provider state missing")
	}
	check, err := sql.Open("sqlite", layout.RoomDB(root))
	if err != nil {
		t.Fatal(err)
	}
	defer check.Close()
	var n int
	if err = check.QueryRow("SELECT n FROM history").Scan(&n); err != nil || n != 42 {
		t.Fatal("WAL data lost", err)
	}
}

func TestMigrationDoesNotPublishPartialData(t *testing.T) {
	for _, name := range []string{"conflict", "sidecar", "invalid", "unknown", "backup", "symlink", "busy", "mixed providers"} {
		t.Run(name, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "home")
			put(t, root, "aicat.yaml", "{}")
			put(t, root, "mcp-token", "original")
			switch name {
			case "conflict":
				put(t, root, "credentials/mcp-token", "other")
			case "sidecar":
				put(t, root, "rooms.db", "")
				put(t, root, "state/rooms.db-wal", "other")
			case "invalid":
				put(t, root, "providers.json", "{")
			case "unknown":
				put(t, root, "custom-file", "other")
			case "backup":
				put(t, root+".before-layout", "keep", "other")
			case "symlink":
				if err := os.Symlink(t.TempDir(), filepath.Join(root, "credentials")); err != nil {
					t.Skip(err)
				}
			case "busy":
				if _, err := exec.LookPath("lsof"); err != nil {
					t.Skip(err)
				}
				put(t, root, "logs/aicat.log", "open")
				f, err := os.Open(filepath.Join(root, "logs/aicat.log"))
				if err != nil {
					t.Fatal(err)
				}
				defer f.Close()
			case "mixed providers":
				put(t, root, "providers.json", `{"providers":[]}`)
				put(t, root, "aicat.yaml", "providers: []")
			}
			if _, err := migrate(root, false); err == nil {
				t.Fatal("accepted unsafe migration")
			}
			if read(t, root, "mcp-token") != "original" {
				t.Fatal("source changed")
			}
			if name == "conflict" && read(t, root, "credentials/mcp-token") != "other" {
				t.Fatal("overwrote conflicting destination")
			}
			if name == "backup" && read(t, root+".before-layout", "keep") != "other" {
				t.Fatal("overwrote backup")
			}
		})
	}
}
