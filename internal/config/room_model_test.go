package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAgentDefaults(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, "aicat.yaml")
	if err := os.WriteFile(path, []byte("roomDefaults:\n  automatic: false\n  prompt: keep\n  trigger:\n    chat:\n      enabled: false\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := SetAgentSelection(home, "other", "", "fixture/b", "", false); err != nil {
		t.Fatal(err)
	}
	if err := SetDefaultAgent(home, "other"); err != nil {
		t.Fatal(err)
	}
	for _, model := range []string{"fixture/chat", ""} {
		if err := SetAgentSelection(home, DefaultMessageAgent, "", model, "", false); err != nil {
			t.Fatal(err)
		}
		if SetAgentSelection(home, "../other", "", "stale", "", false) == nil || SetAgentSelection(home, DefaultMessageAgent, "", "bad\nmodel", "", false) == nil {
			t.Fatal("accepted a bad agent or invalid model")
		}
		cfg, err := Load(home)
		if err != nil {
			t.Fatal(err)
		}
		d := cfg.RoomDefaults
		if d.Agent != "other" || cfg.Extensions["other"].DefaultModel != "fixture/b" || cfg.Extensions[DefaultMessageAgent].DefaultModel != model || d.Automatic || d.Prompt != "keep" || d.Trigger.Chat.Enabled {
			t.Fatalf("unexpected defaults: %+v", d)
		}
	}
}

func TestInitialAgentPreservesChoice(t *testing.T) {
	home := t.TempDir()
	if _, err := Load(home); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"first", DefaultMessageAgent} {
		if err := SetInitialAgent(home, id); err != nil {
			t.Fatal(err)
		}
	}
	cfg, err := Load(home)
	if err != nil || cfg.RoomDefaults.Agent != "first" {
		t.Fatalf("initial choice was lost: %q %v", cfg.RoomDefaults.Agent, err)
	}
	if err := SetDefaultAgent(home, "manual"); err != nil {
		t.Fatal(err)
	}
	if err := SetInitialAgent(home, "late"); err != nil {
		t.Fatal(err)
	}
	cfg, err = Load(home)
	if err != nil || cfg.RoomDefaults.Agent != "manual" {
		t.Fatalf("overrode manual choice: %q %v", cfg.RoomDefaults.Agent, err)
	}
}
