package extension

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fishioon/aicat/internal/config"
	"github.com/fishioon/aicat/internal/scheduler"
)

func TestHostHTTPChannelLifecycle(t *testing.T) {
	home := t.TempDir()
	const token = "host-e2e-token-1234567890"
	const extRoomID = "998877@chatroom"

	var (
		polled atomic.Bool
		mu     sync.Mutex
		sent   []map[string]any
	)
	now := time.Now().UnixMilli()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/connect":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":           "wechat-linux",
				"name":         "微信",
				"capabilities": []string{"rooms", "send", "media"},
				"me":           map[string]any{"id": "wxid_me", "name": "Fish"},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/messages":
			cursor := r.URL.Query().Get("cursor")
			if cursor == "" && polled.CompareAndSwap(false, true) {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"cursor": "10",
					"messages": []map[string]any{{
						"msgid":   "m1",
						"roomid":  extRoomID,
						"from":    "wxid_alice",
						"msgtime": now,
						"msgtype": "text",
						"text":    map[string]string{"content": "hello from http v1"},
					}},
				})
				return
			}
			select {
			case <-r.Context().Done():
			case <-time.After(100 * time.Millisecond):
				_ = json.NewEncoder(w).Encode(map[string]any{"cursor": cursor, "messages": []any{}})
			}
		case r.Method == http.MethodGet && r.URL.Path == "/v1/room":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":   extRoomID,
				"type": "group",
				"name": "HTTP 联调群",
				"members": []map[string]any{
					{"id": "wxid_me", "name": "Fish"},
					{"id": "wxid_alice", "name": "Alice"},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/messages":
			var req map[string]any
			_ = json.NewDecoder(r.Body).Decode(&req)
			mu.Lock()
			sent = append(sent, req)
			mu.Unlock()
			_, _ = w.Write([]byte(`{}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	host, err := New(ctx, home, nil, nil)
	if err != nil {
		t.Fatalf("New host failed: %v", err)
	}
	defer host.Close()

	if _, err := host.RegisterHTTPChannel(ctx, "", "test", "invalid", token, ""); err == nil {
		t.Fatal("accepted invalid URL")
	}
	if registration, err := host.RegisterHTTPChannel(ctx, "", "Linux 微信", srv.URL, token, ""); err != nil || registration.ID != "wechat-linux" {
		t.Fatalf("registration %+v, err=%v", registration, err)
	}
	if err := host.SetEnabled("wechat-linux", true, nil); err != nil {
		t.Fatalf("SetEnabled failed: %v", err)
	}

	var internalRoomID string
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		rooms, err := host.ListRooms(ctx)
		if err == nil && len(rooms) == 1 && rooms[0].Presentation.Name == "HTTP 联调群" {
			internalRoomID = rooms[0].ID
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if internalRoomID == "" {
		t.Fatalf("expected room to be created and presentation populated")
	}

	receipt, err := host.SendRoomMessage(ctx, internalRoomID, "reply via mcp")
	if err != nil || receipt.Status != "sent" {
		t.Fatalf("SendRoomMessage failed: receipt=%+v err=%v", receipt, err)
	}
	mu.Lock()
	if len(sent) != 1 || sent[0]["roomid"] != extRoomID {
		t.Fatalf("unexpected outbound payload: %+v", sent)
	}
	mu.Unlock()

	if err := host.SetEnabled("wechat-linux", false, nil); err != nil {
		t.Fatalf("disable failed: %v", err)
	}
	if err := host.RemoveHTTPChannel("wechat-linux"); err != nil {
		t.Fatalf("RemoveHTTPChannel failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, "credentials", "http", "wechat-linux.json")); !os.IsNotExist(err) {
		t.Fatal("credentials retained after removal")
	}
	cfg, err := config.Load(home)
	if err != nil || len(cfg.HTTPChannels) != 0 {
		t.Fatalf("expected httpChannels empty after removal: %+v err=%v", cfg.HTTPChannels, err)
	}
}

func TestHTTPAdoptsNativeRoomAndSchedule(t *testing.T) {
	ctx, home := t.Context(), t.TempDir()
	const service, account, conversation = "fixture.inbox", "alice", "chat-1"
	source := fmt.Sprintf("aicat-channel://%s/%x", service, sha256.Sum256([]byte(account)))
	id := fmt.Sprintf("%x", sha256.Sum256([]byte(service+"\x00"+source+"\x00"+conversation)))
	host, err := New(ctx, home, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = host.ListRooms(ctx); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(home, "rooms.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(`INSERT INTO rooms(id,channel,source,conversation,registered,kind,settings_json) VALUES(?,?,?,?,1,'group','{"prompt":"keep"}')`, id, service, source, conversation); err != nil {
		t.Fatal(err)
	}
	schedule := config.Schedule{RoomID: id, Spec: config.ScheduleSpec{Enabled: true, Name: "daily", Prompt: "hello", Cron: "0 9 * * *"}}
	if err = config.SetSchedule(home, "daily", &schedule); err != nil {
		t.Fatal(err)
	}
	if err = config.SetExtensionEnabled(home, service, true); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(home, "state", service, fmt.Sprintf("%x", sha256.Sum256([]byte(service))))
	if err = os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "cursor-alice.json"), []byte(`{"cursor":"42","baseline":123}`), 0600); err != nil {
		t.Fatal(err)
	}
	polls := make(chan string, 8)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/v1/connect") {
			kind, user := service, account
			switch r.Header.Get("Authorization") {
			case "Bearer other":
				user = "bob"
			case "Bearer second":
				kind = "second"
			}
			json.NewEncoder(w).Encode(map[string]any{"id": kind, "me": map[string]string{"id": user}, "name": "Inbox", "capabilities": []string{"native_cursor"}})
			return
		}
		if r.Header.Get("X-Aicat-Account") != account {
			t.Error("missing account binding on poll")
		}
		cursor := r.URL.Query().Get("cursor")
		polls <- r.URL.Path + "?" + cursor
		if cursor == "42" {
			io.WriteString(w, `{"cursor":"43","messages":[{"msgid":"m","roomid":"chat-1","msgtype":"text","historical":true}]}`)
			return
		}
		<-r.Context().Done()
	}))

	defer server.Close()
	defer host.Close()
	register := func(endpoint, token, confirmation string) HTTPRegistration {
		t.Helper()
		reg, err := host.RegisterHTTPChannel(ctx, "", "", server.URL+endpoint, token, confirmation)
		if err != nil {
			t.Fatal(err)
		}
		return reg
	}
	expectPoll := func(want string) {
		t.Helper()
		select {
		case got := <-polls:
			if got != want {
				t.Fatalf("poll %q, want %q", got, want)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("missing poll %s", want)
		}
	}
	confirm := register("", "", "")
	if confirm.Confirmation == "" || host.IsChannel(service) {
		t.Fatalf("expected confirmation before adoption: %+v", confirm)
	}
	if _, err := host.RegisterHTTPChannel(ctx, "", "", server.URL, "other", confirm.Confirmation); err == nil {
		t.Fatal("accepted a different account during confirmation")
	}
	if reg := register("", "", confirm.Confirmation); reg.ID != service || reg.Confirmation != "" {
		t.Fatal(reg)
	}
	expectPoll("/v1/messages?42")
	expectPoll("/v1/messages?43")
	if reg := register("", "", ""); !reg.Existing || reg.ID != service {
		t.Fatal(reg)
	}
	if reg := register("", "other", ""); reg.ID == service || reg.Confirmation != "" {
		t.Fatal(reg)
	}
	if reg := register("", "second", ""); reg.ID != "second" || reg.Confirmation != "" {
		t.Fatal(reg)
	}
	move := register("/moved", "", "")
	if move.Confirmation == "" || move.Previous != server.URL {
		t.Fatal(move)
	}
	if reg := register("/moved", "", move.Confirmation); reg.ID != service || reg.Confirmation != "" {
		t.Fatal(reg)
	}
	expectPoll("/moved/v1/messages?43")
	host.Close()
	host, err = New(ctx, home, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close()
	if err = host.Set(service, true); err != nil {
		t.Fatal(err)
	}
	expectPoll("/moved/v1/messages?43")
	rooms, err := host.ListRooms(ctx)
	if err != nil || len(rooms) != 1 || rooms[0].ID != id || rooms[0].Settings.Prompt != "keep" {
		t.Fatalf("original room: %+v %v", rooms, err)
	}
	cfg, err := config.Load(home)
	if err != nil || cfg.Schedules["daily"] != schedule {
		t.Fatalf("schedule changed: %+v %v", cfg.Schedules, err)
	}
	if err = host.DeliverScheduled(ctx, cfg.Schedules["daily"].RoomID, scheduler.Occurrence{ScheduleID: "daily", Name: "daily"}); err != nil {
		t.Fatal(err)
	}
	records, err := host.RecentMessages(service)
	if err != nil || len(records) != 1 || records[0].Message.RoomID != conversation || records[0].Message.Schedule.ScheduleID != "daily" {
		t.Fatalf("delivery: %+v %v", records, err)
	}
}
