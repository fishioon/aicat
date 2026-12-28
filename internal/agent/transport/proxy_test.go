//go:build !windows

package transport

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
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
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "ls-remote", "http://repository.invalid/test.git")
	cmd.Dir = home
	cmd.Env = []string{"HOME=" + home, "PATH=" + os.Getenv("PATH"), "GIT_CONFIG_GLOBAL=" + os.DevNull,
		"GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0", "GIT_CONFIG_COUNT=1",
		"GIT_CONFIG_KEY_0=credential.helper", `GIT_CONFIG_VALUE_0=!echo called >> "$HOME/saved"`,
		"HTTP_PROXY=" + u.String(), "http_proxy=" + u.String(),
		"https_proxy=http://aicat:fixture@proxy.invalid:8080"}
	client, err := Start(cmd, "2.0")
	if err != nil {
		t.Fatal(err)
	}
	<-client.Done
	if !cmd.ProcessState.Success() {
		t.Fatalf("git ls-remote: %v", cmd.ProcessState)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("Git tried to store the proxy label")
	}
	for _, tc := range []struct{ host, user string }{
		{u.Host, "other"},
		{"127.0.0.1:1", "aicat"},
		{"repository.invalid", "aicat"},
		{"proxy.invalid:8080", "aicat"},
	} {
		approve := exec.CommandContext(ctx, "git", "credential", "approve")
		approve.Dir, approve.Env = home, cmd.Env
		approve.Stdin = strings.NewReader("protocol=http\nhost=" + tc.host + "\nusername=" + tc.user + "\npassword=fixture\n\n")
		if out, err := approve.CombinedOutput(); err != nil {
			t.Fatalf("git credential approve: %v %s", err, out)
		}
		if err := os.Remove(marker); err != nil {
			t.Fatalf("original credential helper missing for %v: %v", tc, err)
		}
	}
}
