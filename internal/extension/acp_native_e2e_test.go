//go:build e2e

package extension_test

import (
	"os"
	"testing"

	"github.com/fishioon/aicat/internal/agent"
	"github.com/fishioon/aicat/internal/channelplugin"
	"github.com/fishioon/aicat/internal/extension"
	"github.com/fishioon/aicat/internal/provider"
)

// Exercise the public releases directly. Installation probes initialize with
// HTTP MCP and session resumption required, without opening a login or a Room.
func TestLiveNativeACP(t *testing.T) {
	if os.Getenv("AICAT_TEST_NATIVE_ACP_LIVE") != "1" {
		t.Skip("requires ACP Registry, npm and bundled Bun")
	}
	index, err := channelplugin.ACPRegistry(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for id, pkg := range map[string]string{
		"claude-acp":     "@agentclientprotocol/claude-agent-acp",
		"codebuddy-code": "@tencent-ai/codebuddy-code",
	} {
		t.Run(id, func(t *testing.T) {
			t.Parallel()
			var version string
			for _, entry := range index {
				if entry.ID == id && entry.Package == pkg {
					version = entry.Version
				}
			}
			if version == "" {
				t.Fatalf("missing %s in supported registry entries", pkg)
			}
			ctx, home := t.Context(), t.TempDir()
			providers, err := provider.Open(home)
			if err != nil {
				t.Fatal(err)
			}
			runner := extension.NewAgentRunner(agent.Options{Runtime: agent.Runtime{Home: home, Providers: providers}})
			defer runner.Close()
			host, err := extension.New(ctx, home, runner, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer host.Close()
			t.Log("installing", pkg, version)
			key, err := host.InstallSource(ctx, channelplugin.SourceRequest{Source: "acp:" + id, ACPPackage: pkg + "@" + version})
			if err != nil {
				t.Fatal(err)
			}
			resolved, err := runner.Plugins().ResolveAgent(key)
			if err != nil {
				t.Fatal(err)
			}
			if key != "acp-"+id || resolved.Version != version || resolved.ACP == nil || resolved.ACP.Gateway || resolved.Agent.ModelAPI != "" || resolved.Agent.Protocol != "acp" {
				t.Fatalf("unexpected native registration for %s: %+v", key, resolved)
			}
			if err := host.Update(ctx, key); err != nil {
				t.Fatal(err)
			}
			if !runner.Plugins().Operation(key).Unchanged {
				t.Fatal("unexpected change on repeat check")
			}
			if err := host.Uninstall(ctx, key); err != nil {
				t.Fatal(err)
			}
			if _, err := runner.Plugins().ResolveAgent(key); err == nil {
				t.Fatal("still installed")
			}
		})
	}
}
