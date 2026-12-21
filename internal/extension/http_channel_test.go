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
	const password = "host-e2e-password-1234567890"
	const sessionToken = "sess-wechat-1"
	const extRoomID = "998877@chatroom"

	var (
		polled atomic.Bool
		mu     sync.Mutex
		sent   []map[string]any
	)
	now := time.Now().UnixMilli()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/v1/connect" {
			var req struct {
				Username string `json:"username"`
				Password string `json:"password"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Password != password || req.Username == "" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"channel_id":   "wechat-linux",
				"username":     req.Username,
				"name":         "微信",
				"token":        sessionToken,
				"capabilities": []string{"rooms", "send", "media"},
				"me":           map[string]any{"id": "wxid_me", "name": "Fish"},
			})
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+sessionToken {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch {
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

	if _, err := host.RegisterHTTPChannel(ctx, "", "test", "invalid", "fish", password); err == nil {
		t.Fatal("accepted invalid URL")
	}
	if _, err := host.RegisterHTTPChannel(ctx, "", "test", srv.URL, "", password); err == nil {
		t.Fatal("accepted empty username")
	}
	if registration, err := host.RegisterHTTPChannel(ctx, "", "Linux 微信", srv.URL, "fish", password); err != nil || registration.ID != "wechat-linux" {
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
	const channelID, username, account, conversation = "fixture.inbox", "alice", "u-10001", "chat-1"

	var sentFirst atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/v1/connect") {
			var req struct {
				Username string `json:"username"`
				Password string `json:"password"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			kind := channelID
			if req.Password == "second" {
				kind = "second"
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"channel_id":   kind,
				"username":     req.Username,
				"name":         "Inbox",
				"token":        "sess-" + req.Username,
				"capabilities": []string{},
				"me":           map[string]string{"id": account},
			})
			return
		}
		cursor := r.URL.Query().Get("cursor")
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

	reg, err := host.RegisterHTTPChannel(ctx, "", "", server.URL, username, "")
	if err != nil || reg.ID != channelID {
		t.Fatalf("register failed: %+v %v", reg, err)
	}
	if err := host.SetEnabled(channelID, true, nil); err != nil {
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

	// Same (channel_id, username) with same or different URL returns Existing without overwriting.
	if dup, err := host.RegisterHTTPChannel(ctx, "", "", server.URL, username, ""); err != nil || !dup.Existing || dup.ID != channelID {
		t.Fatalf("expected Existing for same URL, got %+v %v", dup, err)
	}
	if movedDup, err := host.RegisterHTTPChannel(ctx, "", "", server.URL+"/moved", username, ""); err != nil || !movedDup.Existing || movedDup.ID != channelID {
		t.Fatalf("expected Existing for different URL, got %+v %v", movedDup, err)
	}
	// Different username (even returning same platform account_id) gets a separate channel.
	if other, err := host.RegisterHTTPChannel(ctx, "", "", server.URL, "bob", ""); err != nil || other.ID == channelID || other.Existing {
		t.Fatalf("other username reg: %+v %v", other, err)
	}
	// Different channel_id with same username gets a separate channel.
	if second, err := host.RegisterHTTPChannel(ctx, "", "", server.URL, username, "second"); err != nil || second.ID != "second" || second.Existing {
		t.Fatalf("second channel reg: %+v %v", second, err)
	}

	// Edit existing channel to new URL preserves room_id and schedule.
	if err := host.SetEnabled(channelID, false, nil); err != nil {
		t.Fatal(err)
	}
	if edited, err := host.RegisterHTTPChannel(ctx, channelID, "", server.URL+"/moved", username, ""); err != nil || edited.ID != channelID {
		t.Fatalf("edit endpoint failed: %+v %v", edited, err)
	}
	if err := host.SetEnabled(channelID, true, nil); err != nil {
		t.Fatal(err)
	}
	rooms, err := host.ListRooms(ctx)
	if err != nil || len(rooms) != 1 || rooms[0].ID != roomID {
		t.Fatalf("room changed after endpoint edit: %+v %v", rooms, err)
	}
	if err := host.DeliverScheduled(ctx, roomID, scheduler.Occurrence{ScheduleID: "daily", Name: "daily"}); err != nil {
		t.Fatal(err)
	}
	if records, err := host.RecentMessages(channelID); err != nil || len(records) == 0 {
		t.Fatalf("scheduled delivery missing: %+v %v", records, err)
	}
}
