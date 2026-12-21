package extension

import (
	"context"
	"encoding/json"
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
	if !config.ValidRoomID(internalRoomID) {
		t.Fatalf("expected valid 32-hex room id, got %q", internalRoomID)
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

func TestHTTPEndpointChangePreservesRoomAndSchedule(t *testing.T) {
	ctx, home := t.Context(), t.TempDir()
	const service, account, conversation = "fixture.inbox", "alice", "chat-1"

	polls := make(chan string, 16)
	var sentFirst atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/v1/connect") {
			kind, user := service, account
			switch r.Header.Get("Authorization") {
			case "Bearer other":
				user = "bob"
			case "Bearer second":
				kind = "second"
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"id": kind, "me": map[string]string{"id": user}, "name": "Inbox", "capabilities": []string{}})
			return
		}
		cursor := r.URL.Query().Get("cursor")
		polls <- r.URL.Path + "?" + cursor
		if cursor == "" && sentFirst.CompareAndSwap(false, true) {
			io.WriteString(w, `{"cursor":"43","messages":[{"msgid":"m1","roomid":"chat-1","from":"u2","msgtype":"text","text":{"content":"hi"}}]}`)
			return
		}
		<-r.Context().Done()
	}))
	defer server.Close()

	host, err := New(ctx, home, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close()

	reg, err := host.RegisterHTTPChannel(ctx, "", "", server.URL, "", "")
	if err != nil || reg.ID != service {
		t.Fatalf("register failed: %+v %v", reg, err)
	}
	if err := host.SetEnabled(service, true, nil); err != nil {
		t.Fatal(err)
	}
	var roomID string
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(30 * time.Millisecond) {
		if rooms, err := host.ListRooms(ctx); err == nil && len(rooms) == 1 {
			roomID = rooms[0].ID
			break
		}
	}
	if !config.ValidRoomID(roomID) {
		t.Fatalf("expected valid roomID, got %q", roomID)
	}
	schedule := config.Schedule{RoomID: roomID, Spec: config.ScheduleSpec{Enabled: true, Name: "daily", Prompt: "hello", Cron: "0 9 * * *"}}
	if err := config.SetSchedule(home, "daily", &schedule); err != nil {
		t.Fatal(err)
	}

	// Same account with same URL returns Existing.
	if dup, err := host.RegisterHTTPChannel(ctx, "", "", server.URL, "", ""); err != nil || !dup.Existing {
		t.Fatalf("expected Existing, got %+v %v", dup, err)
	}
	// Same account with different URL via add is rejected.
	if _, err := host.RegisterHTTPChannel(ctx, "", "", server.URL+"/moved", "", ""); err == nil {
		t.Fatal("expected error when adding existing account with different URL")
	}
	// Different account or different service gets a separate channel ID.
	if other, err := host.RegisterHTTPChannel(ctx, "", "", server.URL, "other", ""); err != nil || other.ID == service {
		t.Fatalf("other account reg: %+v %v", other, err)
	}
	if second, err := host.RegisterHTTPChannel(ctx, "", "", server.URL, "second", ""); err != nil || second.ID != "second" {
		t.Fatalf("second service reg: %+v %v", second, err)
	}

	// Edit existing channel to new URL preserves room_id and schedule.
	if err := host.SetEnabled(service, false, nil); err != nil {
		t.Fatal(err)
	}
	if edited, err := host.RegisterHTTPChannel(ctx, service, "", server.URL+"/moved", "", ""); err != nil || edited.ID != service {
		t.Fatalf("edit endpoint failed: %+v %v", edited, err)
	}
	if err := host.SetEnabled(service, true, nil); err != nil {
		t.Fatal(err)
	}
	rooms, err := host.ListRooms(ctx)
	if err != nil || len(rooms) != 1 || rooms[0].ID != roomID {
		t.Fatalf("room changed after endpoint edit: %+v %v", rooms, err)
	}
	if err := host.DeliverScheduled(ctx, roomID, scheduler.Occurrence{ScheduleID: "daily", Name: "daily"}); err != nil {
		t.Fatal(err)
	}
	if records, err := host.RecentMessages(service); err != nil || len(records) == 0 {
		t.Fatalf("scheduled delivery missing: %+v %v", records, err)
	}
}
