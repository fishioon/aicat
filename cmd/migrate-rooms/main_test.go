package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fishioon/aicat/internal/config"
	"github.com/fishioon/aicat/internal/extension"
	"github.com/fishioon/aicat/internal/scheduler"
)

func TestOfflineMigration(t *testing.T) {
	base := t.TempDir()
	home, out := filepath.Join(base, "old"), filepath.Join(base, "new")
	old := strings.Repeat("a", 64)
	history := filepath.Join("rooms", old, "context", "messages.log")
	put := func(name, s string) {
		file := filepath.Join(home, name)
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(s), 0600); err != nil {
			t.Fatal(err)
		}
	}
	put(history, old)
	put("aicat.yaml", fmt.Sprintf("extensions:\n  inbox:\n    enabled: true\nschedules:\n  %s/daily:\n    roomId: %s\n    schedule:\n      name: Daily\n      enabled: true\n      cron: '0 9 * * *'\n      prompt: Keep %s\n", old, old, old))
	put("state/inbox/old/cursor-a.json", `{"position":"42"}`)
	put("state/inbox/old/oauth.json", `{"mock":true}`)
	db, err := sql.Open("sqlite", filepath.Join(home, "rooms.db"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`PRAGMA user_version=1;
 CREATE TABLE rooms AS SELECT ? id,'inbox' channel,'account-a' source,'chat' conversation,1 registered,'group' kind,'' peer_id,'Test' name,'' avatar,'history' last_message,54 message_bytes,'' created_at,123 updated_at_ms,'{}' members_json,'{"automatic":true}' settings_json,'{"threadId":"abc"}' runtime_json
 UNION ALL SELECT ?,'inbox','account-a','unopened',0,'direct','','Peer','','',0,'',0,'{}','',''`, old, strings.Repeat("b", 64))
	if err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	polls := make(chan string, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/connect" {
			io.WriteString(w, `{"channel_id":"inbox","username":"alice","me":{"id":"u1"},"token":"test","name":"Inbox","capabilities":[]}`)
			return
		}
		polls <- r.URL.Query().Get("cursor")
		<-r.Context().Done()
	}))
	defer server.Close()
	ch := config.Channel{ID: "inbox", Username: "alice", Endpoint: server.URL}
	a := binding{Old: "inbox", Source: "account-a", Me: "u1", Channel: ch, State: "state/inbox/old", Cursor: "state/inbox/old/cursor-a.json"}
	wrong := a
	wrong.Source = "wrong"
	noCursor := a
	noCursor.Cursor = ""
	noState := a
	noState.State = ""
	for _, m := range [][]binding{{wrong}, {a, a}, {noCursor}, {noState}} {
		if err = migrate(home, out, m); err == nil {
			t.Fatal("invalid mapping accepted")
		}
		if _, err = os.Stat(out); !os.IsNotExist(err) {
			t.Fatal("partial output published")
		}
	}
	if err = migrate(home, out, []binding{a}); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(out)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(out, "room-id-map.json"))
	if err != nil {
		t.Fatal(err)
	}
	var ids map[string]string
	if err = json.Unmarshal(data, &ids); err != nil {
		t.Fatal(err)
	}
	id := ids[old]
	if len(ids) != 2 || !config.ValidRoomID(id) || cfg.Schedules[id+"/daily"].Spec.Prompt != "Keep "+old {
		t.Fatal("bad room mapping", ids, cfg.Schedules)
	}
	for _, file := range []string{filepath.Join(home, history), filepath.Join(out, strings.Replace(history, old, id, 1))} {
		if b, err := os.ReadFile(file); err != nil || string(b) != old {
			t.Fatal("history changed", err)
		}
	}
	if _, err = os.Stat(filepath.Join(ch.StateDir(out), "oauth.json")); err != nil {
		t.Fatal(err)
	}
	host, err := extension.New(t.Context(), out, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close()
	if err = host.SetEnabled(ch.Key(), true, nil); err != nil {
		t.Fatal(err)
	}
	select {
	case cursor := <-polls:
		if cursor != "42" {
			t.Fatal("cursor", cursor)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("poll not started")
	}
	if err = host.DeliverScheduled(t.Context(), id, scheduler.Occurrence{ScheduleID: "daily", Name: "Daily"}); err != nil {
		t.Fatal(err)
	}
	records, err := host.RecentMessages(ch.Key())
	if err != nil || len(records) != 1 || records[0].Message.RoomID != "chat" {
		t.Fatal("schedule routed incorrectly", err)
	}
}
