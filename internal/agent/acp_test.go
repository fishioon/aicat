package agent

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/fishioon/aicat/internal/config"
)

func TestACPRoomArgs(t *testing.T) {
	home := t.TempDir()
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	spec := config.ACPCommand{
		Command:  bin,
		Args:     []string{"--base", "${roomId}"},
		RoomArgs: []string{"--workspace", "${roomDir}", "owner=${roomId}", "$HOME"},
	}
	for _, id := range []string{strings.Repeat("a", 32), strings.Repeat("b", 32)} {
		dir := filepath.Join(home, "rooms with spaces", id)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		physical, err := filepath.EvalSymlinks(dir)
		if err != nil {
			t.Fatal(err)
		}
		room := RoomSession{Workspace: dir, Headers: map[string]string{"X-Aicat-Room": id}}
		cmd, err := acpProcess(spec, room)
		if err != nil {
			t.Fatal(err)
		}
		want := []string{bin, "--base", "${roomId}", "--workspace", physical, "owner=" + id, "$HOME"}
		if !slices.Equal(cmd.Args, want) {
			t.Fatalf("args = %q, want %q", cmd.Args, want)
		}
		room.Workspace = home
		if _, err := acpProcess(spec, room); err == nil {
			t.Fatal("accepted a different workspace")
		}
	}
	cmd, err := acpProcess(spec, RoomSession{Workspace: home})
	if err != nil || !slices.Equal(cmd.Args[1:], spec.Args) {
		t.Fatalf("unexpected model discovery command %v, err %v", cmd, err)
	}
}

func TestRejectACPPermission(t *testing.T) {
	cancelled := map[string]string{"outcome": "cancelled"}
	for _, tc := range []struct {
		name, options string
		want          map[string]string
	}{
		{"reject once", `[{"kind":"allow_once","optionId":"yes"},{"kind":"reject_always","optionId":"never"},{"kind":"reject_once","optionId":"no"}]`, map[string]string{"outcome": "selected", "optionId": "no"}},
		{"allow only", `[{"kind":"allow_once","optionId":"yes"}]`, cancelled},
		{"permanent rejection only", `[{"kind":"reject_always","optionId":"never"}]`, cancelled},
		{"missing option ID", `[{"kind":"reject_once"}]`, cancelled},
		{"invalid options", `[{"kind":"reject_once","optionId":"no"},false]`, cancelled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			params := `{"toolCall":{"toolCallId":"call","name":"messages_send","_meta":{"server":"aicat"}},"options":` + tc.options + `}`
			if got := rejectACPPermission([]byte(params)); !maps.Equal(got, tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestActiveAgentUninstall(t *testing.T) {
	runner := New(Options{})
	defer runner.Close()
	release := runner.acquire("example")
	removed := false
	remove := func() error { removed = true; return nil }
	if runner.UninstallAgent("example", remove) == nil || removed {
		t.Fatal("removed a running Agent")
	}
	release()
	if err := runner.UninstallAgent("example", remove); err != nil || !removed {
		t.Fatal("could not remove an idle Agent", err)
	}
}
