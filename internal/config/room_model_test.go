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
	if err := SetAgentModel(home, "other", "fixture/b", false); err != nil {
		t.Fatal(err)
	}
	if err := SetDefaultAgent(home, "other"); err != nil {
		t.Fatal(err)
	}
	for _, model := range []string{"fixture/chat", "fixture/other"} {
		if err := SetAgentModel(home, "codex", model, false); err != nil {
			t.Fatal(err)
		}
		if SetAgentModel(home, "../other", "stale", false) == nil || SetAgentModel(home, "codex", "bad\nmodel", false) == nil {
			t.Fatal("accepted a bad agent or invalid model")
		}
		cfg, err := Load(home)
		if err != nil {
			t.Fatal(err)
		}
		d := cfg.RoomDefaults
		if d.Agent != "other" || cfg.Extensions["other"].DefaultModel != "fixture/b" || cfg.Extensions["codex"].DefaultModel != model || d.Automatic || d.Prompt != "keep" || d.Trigger.Chat.Enabled {
			t.Fatalf("unexpected defaults: %+v", d)
		}
	}
}

func TestFirstCompatibleModelIsSticky(t *testing.T) {
	home := t.TempDir()
	if _, err := Load(home); err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct {
		model   string
		initial bool
		want    string
	}{
		{"one/first", true, "one/first"},
		{"two/second", true, "one/first"},
		{"two/manual", false, "two/manual"},
		{"one/later", true, "two/manual"},
	} {
		if err := SetAgentModel(home, "cli", step.model, step.initial); err != nil {
			t.Fatal(err)
		}
		cfg, err := Load(home)
		if err != nil || cfg.Extensions["cli"].DefaultModel != step.want || cfg.RoomDefaults.Settings().Agent != "" {
			t.Fatalf("choice after %v: %+v %v", step, cfg.Extensions["cli"], err)
		}
	}
}

func TestInitialAgentPreservesChoice(t *testing.T) {
	home := t.TempDir()
	if _, err := Load(home); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"first", "codex"} {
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

func TestAccountAndRoomModelsFollowTheirAgent(t *testing.T) {
	extensions := map[string]Extension{
		"a": {DefaultModel: "a/global", AccountSession: "session-a"},
		"b": {DefaultModel: "b/global", AccountSession: "session-b"},
	}
	account := RoomOverrides{Agent: new("a"), Model: new("a/account"), ModelAgent: "a"}
	base := account.Apply(RoomSettings{}, extensions)
	for _, test := range []struct {
		room           RoomOverrides
		model, session string
	}{
		{RoomOverrides{}, "a/account", "session-a"},
		{RoomOverrides{Agent: new("a")}, "a/account", "session-a"},
		{RoomOverrides{Agent: new("b")}, "b/global", "session-b"},
		{RoomOverrides{Model: new("a/room"), ModelAgent: "a"}, "a/room", "session-a"},
		{RoomOverrides{Model: new("b/stale"), ModelAgent: "b"}, "a/account", "session-a"},
	} {
		got := test.room.Apply(base, extensions)
		if got.Model != test.model || got.AccountSession != test.session {
			t.Fatal(got)
		}
	}
}
