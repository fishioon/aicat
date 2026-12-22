package messages

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fishioon/aicat/internal/config"
)

func TestAccountMigration(t *testing.T) {
	for _, scenario := range []string{"existing", "duplicate", "missing"} {
		t.Run(scenario, func(t *testing.T) {
			home := t.TempDir()
			ch := config.Channel{ID: "xchat", Username: "old-name"}
			id := strings.Repeat("a", 64)
			db, err := sql.Open("sqlite", filepath.Join(home, "rooms.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			_, err = db.Exec(`PRAGMA user_version=3;
 CREATE TABLE channel_accounts(channel_id text,username text,account_id text,primary key(channel_id,username));
 INSERT INTO channel_accounts VALUES('xchat','old-name','123');
 CREATE TABLE rooms AS SELECT 7 id,? room_id,'xchat' channel_id,'old-name' username,'chat' conversation,
 1 registered,'direct' kind,'456' peer_id,'Alice' name,'' avatar,'hello' last_message,'text' last_message_type,
 123 message_bytes,'yesterday' created_at,1000 updated_at_ms,'[]' members_json,'{"automatic":false}' settings_json,
 '{"threadId":"thread-1"}' runtime_json;`, id)
			if err != nil {
				t.Fatal(err)
			}
			if scenario != "existing" {
				stmt := "DELETE FROM channel_accounts"
				if scenario == "duplicate" {
					stmt = "INSERT INTO channel_accounts VALUES('xchat','other','123')"
				}
				if _, err := db.Exec(stmt); err != nil {
					t.Fatal(err)
				}
				if _, err := openRoomDB(home); err == nil {
					t.Fatal("accepted ambiguous owner")
				}
				var name string
				if err := db.QueryRow("select username from rooms where id=7").Scan(&name); err != nil || name != ch.Username {
					t.Fatal("migration did not roll back", err)
				}
				return
			}
			for path, data := range map[string]string{
				filepath.Join(ch.StateDir(home), "cursor.json"):             `{"cursor":"42"}`,
				filepath.Join(ch.StateDir(home), "icon"):                    "saved-icon",
				filepath.Join(home, "rooms", id, "context", "messages.log"): `{"msgid":"1","roomid":"chat","from":"456","msgtime":1,"msgtype":"text","text":{"content":"hello"}}` + "\n",
			} {
				if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(data), 0600); err != nil {
					t.Fatal(err)
				}
			}
			store, err := openRoomDB(home)
			if err != nil {
				t.Fatal(err)
			}
			c := New(home, ch, nil, nil, nil)
			if cur, err := c.loadCursor(); err != nil || cur != "42" || c.state.Icon != "saved-icon" {
				t.Fatal(cur, err)
			}
			row, err := store.getRegistered(id)
			if err != nil || row.AccountID != "123" || row.Username != ch.Username || row.Runtime == nil || row.Runtime.ThreadID != "thread-1" || row.Settings == nil || *row.Settings.Automatic {
				t.Fatal(row, err)
			}
			msgs, err := ReadRoomMessages(t.Context(), home, id, 10)
			if err != nil || len(msgs) != 1 || msgs[0].MsgID != "1" {
				t.Fatal(msgs, err)
			}
			if direct, err := store.findDirectRoom(t.Context(), "xchat", "123", "456"); err != nil || direct.ID != id {
				t.Fatal(direct, err)
			}
		})
	}
}
