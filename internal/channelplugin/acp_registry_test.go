package channelplugin

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestACPIndex(t *testing.T) {
	const entry = `{"id":"test","name":"Test","version":"1.0.0","distribution":{"npx":{"package":"@aicat/example@1.0.0","args":["--acp"],"env":{"CLI_DISABLE_AUTO_UPDATE":"1"}}}}`
	index := func(entries ...string) []byte {
		return []byte(`{"version":"1.0.0","agents":[` + strings.Join(entries, ",") + `]}`)
	}
	entries, err := parseACPIndex(index(entry,
		strings.Replace(entry, "npx", "binary", 1),
		strings.Replace(entry, "CLI_DISABLE_AUTO_UPDATE", "BUN_OPTIONS", 1),
		strings.Replace(entry, "--acp", `ab\u0000cd`, 1),
		strings.Replace(entry, `["--acp"]`, `"unsafe"`, 1),
		strings.Replace(entry, "@aicat/example@1.0.0", "git+https://example.org/repo", 1),
		strings.Replace(entry, "@1.0.0", "@latest", 1),
		strings.Replace(entry, "@1.0.0", "@2.0.0", 1),
		strings.ReplaceAll(entry, "1.0.0", "1.0.0-rc.1"),
	))
	if err != nil || len(entries) != 1 {
		t.Fatal(entries, err)
	}
	d, err := matchACP(entries, "acp:test", "@aicat/example@1.0.0", nil)
	if err != nil || d.ID != "acp-test" || d.trustedDependency() != "" || d.Package != "@aicat/example" || d.ACP.Gateway || !slices.Equal(d.ACP.Args, []string{"--acp"}) || d.ACP.Env["CLI_DISABLE_AUTO_UPDATE"] != "1" {
		t.Fatal(d, err)
	}
	if _, err = parseACPIndex(index(entry, entry)); err == nil {
		t.Error("accepted duplicate id")
	}
	if _, err = matchACP(entries, "acp:test", "@aicat/example@2.0.0", nil); err == nil {
		t.Error("accepted stale selection")
	}
}

func TestACPUpdateIdentity(t *testing.T) {
	e := ACPEntry{ID: "example", Name: "Example", Package: "example", Version: "1.9.0"}
	d, err := matchACP([]ACPEntry{e}, "acp:example", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	update := func(e ACPEntry) error { _, err := matchACP([]ACPEntry{e}, d.Source, "", &d); return err }
	e.Args = []string{}
	e.Env = map[string]string{}
	if err := update(e); !errors.Is(err, errUnchanged) {
		t.Fatal("empty launch settings forced a reinstall", err)
	}
	e.Version = "1.10.0"
	d.ACP.Gateway = true
	if next, err := matchACP([]ACPEntry{e}, d.Source, "", &d); err != nil || !next.ACP.Gateway {
		t.Fatal("lost the original profile during upgrade", next, err)
	}
	e.Version = "1.8.0"
	if update(e) == nil {
		t.Fatal("accepted downgrade")
	}
	e.Version = "2.0.0"
	e.Package = "other"
	if update(e) == nil {
		t.Fatal("changed package")
	}
}

func TestACPBin(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "cli.js"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	d := Descriptor{ID: "acp-example", Package: "@vendor/example", Version: "1.0.0", Format: AgentFormat, ACP: &ACPLaunch{Args: []string{"acp"}}}
	for _, tc := range []struct {
		bin string
		ok  bool
	}{
		{`"cli.js"`, true},
		{`{"alias":"cli.js"}`, true},
		{`{"alias":"cli.js","alias2":"cli.js"}`, true},
		{`{"alias":"other.js","example":"cli.js"}`, true},
		{`{"one":"other.js","two":"cli.js"}`, false},
		{`{"one":"../cli.js"}`, false},
		{`{}`, false},
	} {
		data := `{"name":"@vendor/example","version":"1.0.0","bin":` + tc.bin + `}`
		if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		files, err := inspectAgent(dir, d)
		if (err == nil) != tc.ok || tc.ok && (files.agent.ModelAPI != "" || files.agent.Protocol != "acp" || !slices.Equal(files.agent.Args, []string{"acp"})) {
			t.Errorf("%s: %+v %v", tc.bin, files, err)
		}
	}
}

func TestACPDisplayNames(t *testing.T) {
	for _, tc := range []struct{ pkg, original, want string }{
		{"@agentclientprotocol/claude-agent-acp", "Claude Agent", "Claude"},
		{"@tencent-ai/codebuddy-code", "Codebuddy Code", "CodeBuddy"},
		{"@other/example", "Example Agent", "Example Agent"},
	} {
		raw := []byte(`{"version":"1.0.0","agents":[{"id":"example","name":"` + tc.original + `","version":"1.0.0","distribution":{"npx":{"package":"` + tc.pkg + `@1.0.0"}}}]}`)
		entries, err := parseACPIndex(raw)
		if err != nil || len(entries) != 1 || entries[0].Name != tc.want {
			t.Fatal(entries, err)
		}
		d, err := matchACP(entries, "acp:example", tc.pkg+"@1.0.0", nil)
		if err != nil {
			t.Fatal(err)
		}
		d.Name = tc.original // Simulate an installation saved before the display name change.
		s := New(t.TempDir())
		if err = s.register(d, true); err != nil {
			t.Fatal(err)
		}
		got, ok := s.Descriptor("acp-example")
		if !ok || got.Name != tc.want || got.Package != tc.pkg || got.Source != d.Source {
			t.Fatal(got)
		}
	}
}

func TestExternalACPAuth(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "agent.mjs"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	d := Descriptor{ID: "example", Package: "@aicat/example", Version: "1.0.0", Format: AgentFormat, Source: "@aicat/example"}
	for _, tc := range []struct {
		options         string
		native, invalid bool
	}{
		{"", false, false},
		{`,"modelApi":"chat"`, false, false},
		{`,"nativeAuth":true`, true, false},
		{`,"nativeAuth":true,"modelApi":"chat"`, false, true},
	} {
		data := `{"name":"@aicat/example","version":"1.0.0","bin":{"example":"agent.mjs"},"aicat":{"api":1,"id":"example","agent":{"bin":"example","protocol":"acp"` + tc.options + `}}}`
		if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		files, err := inspectAgent(dir, d)
		if (err != nil) != tc.invalid {
			t.Fatalf("%s: %v", tc.options, err)
		}
		launch := files.runtimeACP(d)
		if (launch != nil) != tc.native || launch != nil && !launch.NativeOnly {
			t.Fatalf("%s: %+v", tc.options, launch)
		}
	}
}
