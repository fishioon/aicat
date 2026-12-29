//go:build !windows

package channelplugin

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestGitAgentProxyCredentials(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("requires git")
	}
	home := t.TempDir()
	marker := filepath.Join(home, "saved")
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/x-git-upload-pack-advertisement")
		w.Write([]byte("001e# service=git-upload-pack\n00000000"))
	}))
	defer proxy.Close()
	u, err := url.Parse(proxy.URL)
	if err != nil {
		t.Fatal(err)
	}
	u.User = url.UserPassword("aicat", "fixture")
	network := []string{"HTTP_PROXY=" + u.String(), "http_proxy=" + u.String()}
	run := func(input string, args ...string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = home
		cmd.Env = []string{"HOME=" + home, "PATH=" + os.Getenv("PATH"), "GIT_CONFIG_GLOBAL=" + os.DevNull,
			"GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0", "GIT_CONFIG_COUNT=1",
			"GIT_CONFIG_KEY_0=credential.helper", `GIT_CONFIG_VALUE_0=!echo called >> "$HOME/saved"`}
		cmd.Env = versionEnvironment(cmd.Env, network)
		cmd.Stdin = strings.NewReader(input)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %s: %v %s", args[0], err, out)
		}
	}
	run("", "ls-remote", "http://repository.invalid/test.git")
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("Git tried to store the proxy label")
	}
	for _, pair := range [][2]string{{u.Host, "other"}, {"repository.invalid", "aicat"}} {
		run("protocol=http\nhost="+pair[0]+"\nusername="+pair[1]+"\npassword=fixture\n\n", "credential", "approve")
		if err := os.Remove(marker); err != nil {
			t.Fatalf("original credential helper missing for %v: %v", pair, err)
		}
	}
}
