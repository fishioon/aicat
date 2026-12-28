package channelplugin

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestTrustedDependency(t *testing.T) {
	const name = "@aicat/example"
	for _, tc := range []struct{ source, pkg, want string }{
		{name, "", name},
		{name + "@^1.2.3", name, name},
		{name + "@1.2.3-beta.1", "", name},
		{name + "@latest", "", name},
		{"", name, name},
		{name, "@aicat/other", ""},
		{"@aicat-other/example", "", ""},
		{"@other/example", "", ""},
		{"example", "", ""},
		{"@aicat/example@npm:other", "", ""},
		{"@aicat/example@file:./fake", "", ""},
		{"file:./fake", name, ""},
		{"https://registry.npmjs.org/@aicat/example/-/example.tgz", name, ""},
		{"git+https://github.com/aicat/example.git", name, ""},
		{"aicat/example", name, ""},
		{"@aicat/example/../other", "", ""},
	} {
		d := Descriptor{Registry: registry(), Source: tc.source, Package: tc.pkg}
		if got := d.trustedDependency(); got != tc.want {
			t.Errorf("source %q package %q: got %q, want %q", tc.source, tc.pkg, got, tc.want)
		}
		d.Registry = "https://example.org"
		if d.trustedDependency() != "" {
			t.Fatal("unexpected trust for a different registry")
		}
	}
}

func TestTrustedProject(t *testing.T) {
	const name = "@aicat/example"
	for spec, want := range map[string]string{name: "latest", name + "@^1.0.0": "^1.0.0", name + "@beta": "beta", name + "@1.2.3": "1.2.3"} {
		dir := t.TempDir()
		if err := writeProject(dir, Descriptor{Registry: registry(), Source: spec, Package: name, Version: "0.1.0"}); err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(filepath.Join(dir, "package.json"))
		if err != nil {
			t.Fatal(err)
		}
		var pkg struct {
			Dependencies        map[string]string
			TrustedDependencies []string
		}
		if err := json.Unmarshal(raw, &pkg); err != nil {
			t.Fatal(err)
		}
		if len(pkg.TrustedDependencies) != 1 || pkg.TrustedDependencies[0] != name || len(pkg.Dependencies) != 1 || pkg.Dependencies[name] != want {
			t.Errorf("unexpected project for %q: %s", spec, raw)
		}
	}
}
