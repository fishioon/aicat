package messages

import (
	"crypto/sha256"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/fishioon/aicat/internal/channelplugin"
	"github.com/fishioon/aicat/internal/config"
)

func roomTestHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Cleanup(func() {
		if err := CloseRoomDB(home); err != nil {
			t.Error(err)
		}
	})
	return home
}

func TestCloseRoomDB(t *testing.T) {
	home, other := roomTestHome(t), roomTestHome(t)
	first, err := openRoomDB(home)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		for _, name := range []string{"rooms.db", "rooms.db-wal", "rooms.db-shm"} {
			info, err := os.Stat(filepath.Join(home, "state", name))
			if err != nil {
				t.Fatal(err)
			}
			if info.Mode().Perm()&0077 != 0 {
				t.Errorf("%s is not private: %v", name, info.Mode())
			}
		}
	}
	second, err := openRoomDB(other)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := CloseRoomDB(home); err != nil {
			t.Fatal(err)
		}
	}
	if first.sql.Ping() == nil || second.sql.Ping() != nil {
		t.Fatal("closing a Room database must only release the selected home")
	}
	reopened, err := openRoomDB(home)
	if err != nil || reopened == first || reopened.sql.Ping() != nil {
		t.Fatal("failed to reopen Room database", err)
	}
}

func TestUnmigratedRoomsRequireOfflineMigration(t *testing.T) {
	home := roomTestHome(t)
	if err := os.MkdirAll(filepath.Join(home, "state"), 0700); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(home, "state", "rooms.db"))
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
	home := roomTestHome(t)
	if _, err := config.Load(home); err != nil {
		t.Fatal(err)
	}
	db, err := openRoomDB(home)
	if err != nil {
		t.Fatal(err)
	}
	linux := config.Channel{ID: "wechat", PluginID: "wechat-linux", Username: "test"}
	http := config.Channel{ID: "wechat", Endpoint: "https://example.org", Username: "test"}
	connect := func(ch config.Channel, account string) *Channel {
		t.Helper()
		ch.AccountID = account
		c := New(home, ch, nil, nil, nil)
		if err := c.checkIdentity(httpConnectResponse{ChannelID: ch.ID, Username: ch.Username, AccountID: account}); err != nil {
			t.Fatal(err)
		}
		return c
	}
	first := connect(linux, "one")
	if err := first.saveCursor("linux-42"); err != nil {
		t.Fatal(err)
	}
	saved, err := first.appendRoom("one", "group", "", []Message{{MessageHeader: MessageHeader{MsgID: "first", From: "peer"}}})
	room := saved.id
	if err != nil {
		t.Fatal(err)
	}
	other := connect(linux, "two")
	if other.AccountID() != "two" || first.AccountID() != "one" {
		t.Fatal("crossed accounts")
	}

	check := func(c *Channel, want string) {
		t.Helper()
		if row, err := db.getRegistered(room); err != nil || row.pluginID != c.Account.PluginID {
			t.Fatal("wrong room template owner", err)
		}
		if got, err := c.loadCursor(); err != nil || got != want {
			t.Fatalf("cursor=%q, want %q: %v", got, want, err)
		}
		if id, err := db.ensureRoomID(c.id, c.AccountID(), "group"); err != nil || id != room {
			t.Fatal("lost original room", err)
		}
	}
	remote := connect(http, "one")
	check(remote, "")
	if err := remote.saveCursor("remote-4"); err != nil {
		t.Fatal(err)
	}
	moved := http
	moved.Endpoint += "/other"
	check(connect(moved, "one"), "")
	check(connect(http, "one"), "remote-4")

	check(connect(linux, "one"), "linux-42")
}

func TestV5AccountMigration(t *testing.T) {
	home := roomTestHome(t)
	if err := os.MkdirAll(filepath.Join(home, "state"), 0700); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(home, "state", "rooms.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err = InitRoomSchema(db); err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`PRAGMA user_version=5;
 ALTER TABLE channel_accounts ADD COLUMN username TEXT;
 CREATE UNIQUE INDEX old_login ON channel_accounts(channel_id,plugin_id,username);
 INSERT INTO channel_accounts(channel_id,account_id,plugin_id,username,icon) VALUES
 ('wecom','12345','wecom-local','local','icon-a'),('wechat','wx-1','wechat-linux','alias','icon-b');
 INSERT INTO channel_cursors VALUES('wecom','12345','wecom-local','42');
 INSERT INTO rooms(room_id,channel_id,account_id,conversation,registered) VALUES ('0123456789abcdef0123456789abcdef','wecom','12345','group',1);`)
	if err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(home, "aicat.yaml"), []byte(`extensions:
  wecom-local:local:
    enabled: true
    channel: {plugin_id: wecom-local, channel_id: wecom, username: local}
    settings: {group_remark_pattern: "^team"}
  wechat-linux:alias:
    enabled: false
    channel: {plugin_id: wechat-linux, channel_id: wechat, username: alias}
    settings: {endpoint: "https://example.org"}
`), 0600); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(home, "credentials", "channels", "wechat-linux", fmt.Sprintf("%x.json", sha256.Sum256([]byte("alias"))))
	if err := writeJSON(old, AccountConfig{Values: map[string]any{"password": "example-secret"}}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		cfg, err := config.Load(home)
		if err != nil {
			t.Fatal(err)
		}
		auto := cfg.Extensions["channel@wecom:12345"]
		if !auto.Enabled || auto.Channel == nil || auto.Channel.Username != "" || auto.Channel.AccountID != "12345" || auto.Values["settings"].(map[string]any)["group_remark_pattern"] != "^team" {
			t.Fatalf("bad local migration: %+v", auto)
		}
		explicit := cfg.Extensions["channel@wechat:wx-1"].Channel
		if explicit == nil || explicit.Username != "" || explicit.AccountID != "wx-1" {
			t.Fatalf("bad credential migration: %+v", explicit)
		}
		data, err := os.ReadFile(explicit.CredentialPath(home))
		if err != nil || !strings.Contains(string(data), "example-secret") {
			t.Fatal("missing credential", err)
		}
		if _, err = os.Stat(old); !os.IsNotExist(err) {
			t.Fatal("legacy credentials retained")
		}
		store, err := openRoomDB(home)
		if err != nil {
			t.Fatal(err)
		}
		if id, err := store.ensureRoomID("wecom", "12345", "group"); err != nil || id != "0123456789abcdef0123456789abcdef" {
			t.Fatal("room changed", id, err)
		}
		c := New(home, *auto.Channel, nil, nil, nil)
		if err = c.checkIdentity(httpConnectResponse{ChannelID: "wecom", AccountID: "12345"}); err != nil {
			t.Fatal(err)
		}
		if got, err := c.loadCursor(); err != nil || got != "42" {
			t.Fatal("lost cursor", got, err)
		}
		if err := c.checkIdentity(httpConnectResponse{ChannelID: "wecom", AccountID: "67890"}); err == nil {
			t.Fatal("accepted another account")
		}
	}
}

func TestRemoveLegacySyncRuleAfterRestart(t *testing.T) {
	home := roomTestHome(t)
	if _, err := config.Load(home); err != nil {
		t.Fatal(err)
	}
	ch := config.Channel{ID: "wecom", PluginID: "wecom-local", AccountID: "A"}
	old := map[string]any{"direct_remark_pattern": "^oldprivate", "group_remark_pattern": "^oldgroup"}
	if err := config.SaveChannel(home, ch, old); err != nil {
		t.Fatal(err)
	}
	c := New(home, ch, nil, nil, nil)
	before, err := c.settings()
	if err != nil {
		t.Fatal(err)
	}
	if before["direct_remark_pattern"] != "^oldprivate" {
		t.Fatal(before)
	}
	m := channelplugin.Manifest{ID: ch.PluginID, ChannelID: ch.ID, Fields: []channelplugin.Field{{Key: "group_remark_pattern", Type: "string"}}}
	next := New(home, ch, nil, nil, nil)
	edited, _, err := next.PrepareManaged(t.Context(), m, map[string]any{"group_remark_pattern": "^newgroup"}, c)
	if err != nil {
		t.Fatal(err)
	}
	if err := next.SaveManaged(m, edited); err != nil {
		t.Fatal(err)
	}
	after, err := next.settings()
	if err != nil {
		t.Fatal(err)
	}
	if after["group_remark_pattern"] != "^newgroup" {
		t.Fatal(after)
	}
	if _, ok := after["direct_remark_pattern"]; ok {
		t.Error("obsolete private rule retained")
	}
}
