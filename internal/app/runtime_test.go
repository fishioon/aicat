package app

import (
	"os"
	"path/filepath"
	"testing"
)

func TestStartupFailureReleasesRoomDB(t *testing.T) {
	home := t.TempDir()
	const cfg = `extensions:
  channel@inbox:local:
    channel: {channel_id: inbox, account_id: local, plugin_id: fixture}
`
	if err := os.WriteFile(filepath.Join(home, "aicat.yaml"), []byte(cfg), 0600); err != nil {
		t.Fatal(err)
	}
	if r, err := start(t.Context(), Options{Home: home, Addr: "invalid-port"}); err == nil {
		_ = r.close()
		t.Fatal("unexpected startup with invalid gateway address")
	}
	if err := os.Remove(filepath.Join(home, "rooms.db")); err != nil {
		t.Fatal(err)
	}
}
