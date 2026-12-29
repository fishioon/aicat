package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNPMRegistryPreference(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, "aicat.yaml")
	if err := os.WriteFile(path, []byte("ui:\n  language: en\n  theme: dark\n"), 0600); err != nil {
		t.Fatal(err)
	}
	check := func(want string) {
		t.Helper()
		cfg, err := Load(home)
		if err != nil || cfg.NPMRegistry != want || cfg.UI.Language != "en" || cfg.UI.Theme != "dark" {
			t.Fatalf("registry=%q ui=%+v err=%v", cfg.NPMRegistry, cfg.UI, err)
		}
	}
	check(NPMOfficial)
	if err := SetNPMRegistry(home, NPMMirror); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []string{"", "auto", "https://example.org"} {
		if SetNPMRegistry(home, invalid) == nil {
			t.Fatalf("accepted %q", invalid)
		}
	}
	check(NPMMirror)
	if err := SetNPMRegistry(home, NPMOfficial); err != nil {
		t.Fatal(err)
	}
	check(NPMOfficial)
	if err := os.WriteFile(path, []byte("npmRegistry: unknown\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(home); err == nil {
		t.Fatal("accepted an unsupported registry in the configuration")
	}
}
