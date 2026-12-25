//go:build !windows

package agent

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCodexSelection(t *testing.T) {
	ctx, home := t.Context(), t.TempDir()
	bin := filepath.Join(home, ".local/bin")
	if err := os.MkdirAll(bin, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	t.Setenv("HOME", home)
	path := filepath.Join(bin, "codex")
	if err := os.WriteFile(path, []byte(`#!/bin/sh
case "$1" in
 --version) echo checked > "$HOME/version"; echo codex-cli 1.0.0;;
 app-server) test "$2" = --stdio && test "$3" = --help;;
esac
`), 0700); err != nil {
		t.Fatal(err)
	}
	if c := ResolveCodex(ctx, home, "", false); !c.Available || c.Path != path {
		t.Fatal(c)
	}
	if _, err := os.Stat(filepath.Join(home, "version")); !os.IsNotExist(err) {
		t.Fatal("Room queried the CLI version")
	}
	if c := ResolveCodex(ctx, home, "", true); c.Path != path || c.Source != "system" || c.Version != "1.0.0" {
		t.Fatal(c)
	}
	if c := ResolveCodex(ctx, home, path, false); !c.Available || c.Source != "configured" || c.Version != "" {
		t.Fatal(c)
	}
	if c := ResolveCodex(ctx, home, path+".missing", false); c.Available || c.Source != "configured" {
		t.Fatal(c)
	}
	t.Setenv("PATH", t.TempDir())
	if c := ResolveCodex(ctx, home, "", false); c.Source != "managed" || c.Available {
		t.Fatal(c)
	}
	t.Setenv("PATH", bin)
	if err := os.WriteFile(path, []byte("#!/bin/sh\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if c := ResolveCodex(ctx, home, "", false); c.Source != "managed" || c.Available {
		t.Fatal(c)
	}
}

func TestCodexUsesIsolatedCodexHome(t *testing.T) {
	home := t.TempDir()
	workspace := t.TempDir()
	systemCodex := t.TempDir()
	t.Setenv("CODEX_HOME", systemCodex)

	outFile := filepath.Join(home, "captured-codex-home")
	fakeCodex := filepath.Join(home, "fake-codex")
	script := "#!/bin/sh\nprintf '%s' \"$CODEX_HOME\" > '" + outFile + "'\nIFS= read -r _\nprintf '%s\\n' '{\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{}}'\nwhile IFS= read -r _; do :; done\n"
	if err := os.WriteFile(fakeCodex, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}

	client, err := startCodexClient(CodexRuntime{Path: fakeCodex}, workspace, Options{
		Home:             home,
		ModelBaseURL:     "http://127.0.0.1:1/v1",
		ModelCatalogPath: filepath.Join(home, "models.json"),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer client.stop()

	want := filepath.Join(home, "codex")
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
