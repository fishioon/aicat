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
	if err := SetAgentDefaultModel(home, "other", "fixture/b"); err != nil {
		t.Fatal(err)
	}
	if err := SetDefaultAgent(home, "other"); err != nil {
		t.Fatal(err)
	}
	for _, model := range []string{"fixture/chat", ""} {
		if err := SetAgentDefaultModel(home, DefaultMessageAgent, model); err != nil {
			t.Fatal(err)
		}
		if SetAgentDefaultModel(home, "../other", "stale") == nil || SetAgentDefaultModel(home, DefaultMessageAgent, "bad\nmodel") == nil {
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
