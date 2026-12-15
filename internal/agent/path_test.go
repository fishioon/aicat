//go:build darwin

package agent

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestAgentPath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", "/usr/local/bin:/usr/bin:/bin")
	dir := filepath.Join(home, ".local/bin")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "render-test"), []byte("#!/bin/sh\necho \"$PATH\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("/bin/sh", "-c", "render-test")
	cmd.Env = append(cmd.Environ(), "PATH=/custom/node/bin:"+os.Getenv("PATH"))
	appendAgentPath(cmd, agentBinDirs())
	appendAgentPath(cmd, agentBinDirs())
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s: %v", out, err)
	}
	want := "/custom/node/bin:/usr/local/bin:/usr/bin:/bin:/opt/homebrew/bin:/opt/homebrew/sbin:/usr/local/sbin:" + dir
	if strings.TrimSpace(string(out)) != want {
		t.Fatalf("got %q, want %q", out, want)
	}
	if os.Getenv("PATH") != "/usr/local/bin:/usr/bin:/bin" {
		t.Fatal("changed the parent PATH")
	}
}
