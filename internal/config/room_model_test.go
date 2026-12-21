package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSetRoomDefaultModel(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, "aicat.yaml")
	if err := os.WriteFile(path, []byte("roomDefaults:\n  automatic: false\n  prompt: keep\n  trigger:\n    chat:\n      enabled: false\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, model := range []string{"fixture/chat", ""} {
		if err := SetRoomDefaultModel(home, DefaultMessageAgent, model); err != nil {
			t.Fatal(err)
		}
		if SetRoomDefaultModel(home, "other", "stale") == nil || SetRoomDefaultModel(home, DefaultMessageAgent, "bad\nmodel") == nil {
			t.Fatal("accepted a stale agent or invalid model")
		}
		cfg, err := Load(home)
		if err != nil {
			t.Fatal(err)
		}
		d := cfg.RoomDefaults
		if d.Model != model || d.Automatic || d.Prompt != "keep" || d.Trigger.Chat.Enabled {
			t.Fatalf("unexpected defaults: %+v", d)
		}
	}
}
