package agent

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"testing"

	"github.com/fishioon/aicat/internal/agent/transport"
	"github.com/fishioon/aicat/internal/channelplugin"
	"github.com/fishioon/aicat/internal/kit"
)

func TestAuthMethods(t *testing.T) {
	info := transport.ACPInfo{AuthMethods: []transport.AuthMethod{
		{ID: "native", Name: "Sign in"},
		{ID: "dupe", Name: "First"},
		{ID: "dupe", Name: "Second"},
		{ID: "unknown", Name: "Unknown", Type: "experimental"},
		{ID: "tty", Name: "Terminal", Type: "terminal"},
		{ID: "browser", Name: "Browser", Type: "agent"},
	}}
	methods := authMethods(info)
	if len(methods) != 2 || methods[0].ID != "native" || methods[1].ID != "browser" {
		t.Fatal(methods)
	}
	info.AuthMethods[0].Name = "Changed"
	if authMethods(info)[0].Revision == methods[0].Revision {
		t.Fatal("changed login method still matches the UI choice")
	}
}

func TestACPLoginEnvironment(t *testing.T) {
	home := t.TempDir()
	t.Setenv("OPENAI_API_KEY", "private")
	cmd := Command{Command: filepath.Join(home, "bun"), Args: []string{"--no-install", "--no-env-file", "entry.js", "--acp"}, ACP: &channelplugin.ACPLaunch{}}
	cmd.NetworkEnv = []string{"HTTPS_PROXY=http://managed", "NODE_EXTRA_CA_CERTS=public.pem"}
	p := authCommand(t.Context(), cmd, home, true)
	for _, v := range cmd.NetworkEnv {
		if !slices.Contains(p.Env, v) {
			t.Fatalf("missing %s", v)
		}
	}
	if p.Dir != home || !slices.Contains(p.Env, "HOME="+home) || slices.Contains(p.Env, "OPENAI_API_KEY=private") || !slices.Equal(p.Args[1:], cmd.Args) {
		t.Fatal("wrong profile, credentials or launch target")
	}
	if !errors.Is(acpError(fmt.Errorf("session/new: %w", &kit.RPCError{Code: -32000})), ErrACPLogin) {
		t.Fatal("missing auth-required signal")
	}
	other := &kit.RPCError{Code: -32001}
	if acpError(other) != other {
		t.Fatal("unrelated error became login failure")
	}
}
