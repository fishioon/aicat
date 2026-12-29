package app

import (
	"net"
	"os"
	"path/filepath"
	"strings"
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
	if err := os.Remove(filepath.Join(home, "state", "rooms.db")); err != nil {
		t.Fatal(err)
	}
}

func TestHomeLayout(t *testing.T) {
	root := t.TempDir()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := listener.Addr().String()
	if err = listener.Close(); err != nil {
		t.Fatal(err)
	}
	r, err := start(t.Context(), Options{Home: root, Addr: addr})
	if err != nil {
		t.Fatal(err)
	}
	if err = r.close(); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{"aicat.yaml", "state/usage.jsonl", "credentials/mcp-token", "credentials/ca/mitmproxy-ca.pem", "logs/aicat.log"} {
		if _, err = os.Stat(filepath.Join(root, file)); err != nil {
			t.Error(err)
		}
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		switch e.Name() {
		case "aicat.yaml", "credentials", "state", "rooms", "agents", "plugins", "cache", "logs":
		default:
			t.Errorf("unexpected Home entry %s", e.Name())
		}
	}
}

func TestRejectUnmigratedHomeBeforeWrites(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "mcp-token"), []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	if r, err := start(t.Context(), Options{Home: root}); err == nil {
		_ = r.close()
		t.Fatal("created a second identity")
	} else if !strings.Contains(err.Error(), "migrate-home") {
		t.Fatal(err)
	}
	if entries, err := os.ReadDir(root); err != nil || len(entries) != 1 {
		t.Fatal("modified old home", err)
	}
}
