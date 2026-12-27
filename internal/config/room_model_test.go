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

func TestAccountSharingPreservesSessionAndSelection(t *testing.T) {
	home, id := t.TempDir(), "codex"
	read := func() Extension {
		t.Helper()
		cfg, err := Load(home)
		if err != nil {
			t.Fatal(err)
		}
		return cfg.Extensions[id]
	}
	read()
	if SetAccountShared(home, id, true) == nil {
		t.Fatal("listed an account before login")
	}
	if err := SetAgentAccount(home, id, true, false); err != nil {
		t.Fatal(err)
	}
	if err := SetAgentModel(home, id, "@chatgpt/second", false); err != nil {
		t.Fatal(err)
	}
	if err := SetAccountDisabled(home, id, []string{"first"}); err != nil {
		t.Fatal(err)
	}
	original := read()
	if original.AccountShared || original.AccountSession == "" {
		t.Fatal("unexpected initial login state")
	}
	for _, listed := range []bool{true, false, true} {
		if err := SetAccountShared(home, id, listed); err != nil {
			t.Fatal(err)
		}
		got := read()
		if got.AccountShared != listed || got.AccountSession != original.AccountSession || got.DefaultModel != original.DefaultModel || len(got.AccountDisabled) != 1 || got.AccountDisabled[0] != "first" {
			t.Fatal("listing changed login or model settings")
		}
	}
	if err := SetAgentAccount(home, id, false, false); err != nil {
		t.Fatal(err)
	}
	if got := read(); got.AccountShared || got.AccountSession != "" || len(got.AccountDisabled) != 0 || got.DefaultModel != original.DefaultModel {
		t.Fatal("sign-out must clear membership without switching providers")
	}
}
