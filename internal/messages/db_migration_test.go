package messages

import (
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/fishioon/aicat/internal/config"
)

func TestUnmigratedRoomsRequireOfflineMigration(t *testing.T) {
	home := t.TempDir()
	db, err := sql.Open("sqlite", filepath.Join(home, "rooms.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec("PRAGMA user_version=4; CREATE TABLE rooms AS SELECT 'old' room_id"); err != nil {
		t.Fatal(err)
	}
	if _, err = openRoomDB(home); err == nil {
		t.Fatal("accepted unmigrated database")
	}
	var id string
	if err = db.QueryRow("SELECT room_id FROM rooms").Scan(&id); err != nil || id != "old" {
		t.Fatal(id, err)
	}
}

func TestPlatformAccountAndCursorScope(t *testing.T) {
	home := t.TempDir()
	if _, err := config.Load(home); err != nil {
		t.Fatal(err)
	}
	db, err := openRoomDB(home)
	if err != nil {
		t.Fatal(err)
	}
	linux := config.Channel{ID: "wechat", PluginID: "wechat-linux", Username: "test"}
	ipad := config.Channel{ID: "wechat", PluginID: "wechat-ipad", Username: "test"}
	http := config.Channel{ID: "wechat", Endpoint: "https://example.org", Username: "test"}
	bind := func(ch config.Channel, account string) *Channel {
		t.Helper()
		c := New(home, ch, nil, nil, nil)
		if err := c.checkIdentity(httpConnectResponse{ChannelID: ch.ID, Username: ch.Username, AccountID: account}); err != nil {
			t.Fatal(err)
		}
		return c
	}
	first := bind(linux, "one")
	if err := first.saveCursor("linux-42"); err != nil {
		t.Fatal(err)
	}
	room := newID()
	if err := db.recordMessages(room, "wechat", "one", "group", "", []Message{{MsgID: "first", From: "peer"}}, 10); err != nil {
		t.Fatal(err)
	}
	for _, alt := range []config.Channel{ipad, http} {
		if alt.ExtensionID() == linux.ExtensionID() || alt.CredentialPath(home) == linux.CredentialPath(home) {
			t.Fatal("shared login slot")
		}
		if err := db.checkAccount(alt, "one", "", nil); err == nil {
			t.Fatal("duplicate owner")
		}
	}
	other := bind(ipad, "two")
	if other.BoundID() != "two" || first.BoundID() != "one" {
		t.Fatal("crossed accounts")
	}
	if err := first.RemoveConfig(); err != nil {
		t.Fatal(err)
	}
	check := func(c *Channel, want string) {
		t.Helper()
		if row, err := db.getRegistered(room); err != nil || row.pluginID != c.Account.PluginID {
			t.Fatal("wrong room template owner", err)
		}
		if got, err := c.loadCursor(); err != nil || got != want {
			t.Fatalf("cursor=%q, want %q: %v", got, want, err)
		}
		if id, err := db.ensureRoomID(c.id, c.BoundID(), "group"); err != nil || id != room {
			t.Fatal("lost original room", err)
		}
	}
	remote := bind(http, "one")
	check(remote, "")
	if err := remote.saveCursor("remote-4"); err != nil {
		t.Fatal(err)
	}
	moved := http
	moved.Endpoint += "/other"
	check(bind(moved, "one"), "")
	check(bind(http, "one"), "remote-4")
	if err := remote.RemoveConfig(); err != nil {
		t.Fatal(err)
	}
	check(bind(linux, "one"), "linux-42")
}
