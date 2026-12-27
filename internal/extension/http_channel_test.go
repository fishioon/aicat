package extension

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fishioon/aicat/internal/channelplugin"
	"github.com/fishioon/aicat/internal/config"
	"github.com/fishioon/aicat/internal/messages"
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
				Password string `json:"password"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Password != password {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"channel_id":   "wechat",
				"name":         "微信",
				"token":        sessionToken,
				"capabilities": []string{"rooms", "send", "media"},
				"account_id":   "wxid_me",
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

	if _, err := host.RegisterHTTPChannel(ctx, "", "test", "invalid", password); err == nil {
		t.Fatal("accepted invalid URL")
	}
	ch := config.Channel{ID: "wechat", AccountID: "wxid_me", Username: "fish", Endpoint: srv.URL}
	if registration, err := host.RegisterHTTPChannel(ctx, "", "Linux 微信", srv.URL, password); err != nil || registration.ID != ch.ExtensionID() {
		t.Fatalf("registration %+v, err=%v", registration, err)
	}
	if err := host.SetEnabled(ch.ExtensionID(), true); err != nil {
		t.Fatalf("SetEnabled failed: %v", err)
	}

	var internalRoomID string
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		rooms, err := host.ListRooms(ctx)
		if err == nil && len(rooms) == 1 && rooms[0].Room.Name == "HTTP 联调群" {
			internalRoomID = rooms[0].ID
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !config.ValidRoomID(internalRoomID) {
		t.Fatalf("expected valid room id, got %q", internalRoomID)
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

	if err := host.SetEnabled(ch.ExtensionID(), false); err != nil {
		t.Fatalf("disable failed: %v", err)
	}
	if err := host.RemoveHTTPChannel(ch.ExtensionID()); err != nil {
		t.Fatalf("RemoveHTTPChannel failed: %v", err)
	}
	if _, err := os.Stat(ch.CredentialPath(home)); !os.IsNotExist(err) {
		t.Fatal("credentials retained after removal")
	}
	cfg, err := config.Load(home)
	if err != nil || cfg.Extensions[ch.ExtensionID()].Channel != nil {
		t.Fatalf("expected channel removed after removal: %+v err=%v", cfg.Extensions, err)
	}
}

func TestHTTPEndpointChangePreservesRoomAndSchedule(t *testing.T) {
	ctx, home := t.Context(), t.TempDir()
	const channelID, account, conversation = "fixture.inbox", "u-10001", "chat-1"

	var sentFirst atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/v1/connect") {
			var req struct {
				Password string `json:"password"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			kind := channelID
			if req.Password == "second" {
				kind = "second"
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"channel_id":   kind,
				"name":         "Inbox",
				"token":        "sess-alice",
				"capabilities": []string{},
				"account_id":   account,
			})
			return
		}
		if r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/v1/room") {
			io.WriteString(w, `{"id":"chat-1","type":"direct","name":"Chat 1"}`)
			return
		}
		cursor := r.URL.Query().Get("cursor")
		if cursor == "" && sentFirst.CompareAndSwap(false, true) {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"cursor": "43",
				"messages": []map[string]any{{
					"msgid": "m1", "roomid": "chat-1", "from": "u2", "msgtime": time.Now().UnixMilli(),
					"msgtype": "text", "text": map[string]string{"content": "hi"},
				}},
			})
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

	reg, err := host.RegisterHTTPChannel(ctx, "", "", server.URL, "")
	key := "channel@" + channelID + ":" + account
	if err != nil || reg.ID != key {
		t.Fatalf("register failed: %+v %v", reg, err)
	}
	if err := host.SetEnabled(key, true); err != nil {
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

	// Same (channel_id, account_id) with same or different URL returns Existing without overwriting.
	if dup, err := host.RegisterHTTPChannel(ctx, "", "", server.URL, ""); err != nil || !dup.Existing || dup.ID != key {
		t.Fatalf("expected Existing for same URL, got %+v %v", dup, err)
	}
	if movedDup, err := host.RegisterHTTPChannel(ctx, "", "", server.URL+"/moved", ""); err != nil || !movedDup.Existing || movedDup.ID != key {
		t.Fatalf("expected Existing for different URL, got %+v %v", movedDup, err)
	}

	if second, err := host.RegisterHTTPChannel(ctx, "", "", server.URL, "second"); err != nil || second.ID != "channel@second:"+account || second.Existing {
		t.Fatalf("second channel reg: %+v %v", second, err)
	}

	// Edit existing channel to new URL preserves room_id and schedule.
	if err := host.SetEnabled(key, false); err != nil {
		t.Fatal(err)
	}
	if edited, err := host.RegisterHTTPChannel(ctx, key, "", server.URL+"/moved", ""); err != nil || edited.ID != key {
		t.Fatalf("edit endpoint failed: %+v %v", edited, err)
	}
	if err := host.SetEnabled(key, true); err != nil {
		t.Fatal(err)
	}
	rooms, err := host.ListRooms(ctx)
	if err != nil || len(rooms) != 1 || rooms[0].ID != roomID {
		t.Fatalf("room changed after endpoint edit: %+v %v", rooms, err)
	}
	if err := host.DeliverScheduled(ctx, roomID, scheduler.Occurrence{ScheduleID: "daily", Name: "daily"}); err != nil {
		t.Fatal(err)
	}
}

func TestChannelIdentityContinuity(t *testing.T) {
	for _, mode := range []string{"accountChange", "reorder", "authFailure", "rename"} {
		t.Run(mode, func(t *testing.T) {
			var platform atomic.Value
			platform.Store("u1")
			var first atomic.Bool
			polls := make(chan string, 10)
			var connects atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/v1/connect":
					var input struct{ Password string }
					json.NewDecoder(r.Body).Decode(&input)
					connects.Add(1)
					json.NewEncoder(w).Encode(map[string]any{"channel_id": "review-inbox", "username": "label-" + input.Password, "token": "mock", "name": "Fixture", "account_id": platform.Load().(string), "capabilities": []string{"send"}})
				case "/v1/room":
					io.WriteString(w, `{"id":"chat-1","type":"direct","name":"Chat 1"}`)
				case "/v1/messages":
					if r.Method == "POST" {
						w.WriteHeader(401)
						io.WriteString(w, `{"error":"session expired"}`)
						return
					}
					if first.CompareAndSwap(false, true) {
						_ = json.NewEncoder(w).Encode(map[string]any{
							"cursor": "43",
							"messages": []map[string]any{{
								"msgid": "m1", "roomid": "chat-1", "from": "u2", "msgtime": time.Now().UnixMilli(),
								"msgtype": "text", "text": map[string]string{"content": "hi"},
							}},
						})
						return
					}
					polls <- r.URL.Query().Get("cursor")
					<-r.Context().Done()
				default:
					w.WriteHeader(404)
				}
			}))
			defer srv.Close()
			home := t.TempDir()
			ctx := t.Context()
			h, err := New(ctx, home, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer h.Close()
			reg := func() (HTTPRegistration, error) { return h.RegisterHTTPChannel(ctx, "", "", srv.URL, "") }
			poll := func() string {
				select {
				case v := <-polls:
					return v
				case <-time.After(3 * time.Second):
					t.Fatal("no poll")
					return ""
				}
			}
			one, e := reg()
			if e != nil {
				t.Fatal(e)
			}
			if err = h.SetEnabled(one.ID, true); err != nil {
				t.Fatal(err)
			}
			if poll() != "43" {
				t.Fatal("cursor not saved")
			}
			rooms, err := h.ListRooms(ctx)
			if err != nil || len(rooms) != 1 {
				t.Fatal(err, len(rooms))
			}
			rid := rooms[0].ID
			schedule := config.Schedule{RoomID: rid, Spec: config.ScheduleSpec{Enabled: true, Name: "daily", Prompt: "hello", Cron: "0 9 * * *"}}
			if err = config.SetSchedule(home, "daily", &schedule); err != nil {
				t.Fatal(err)
			}
			if mode == "authFailure" {
				before := connects.Load()
				_, _ = h.SendRoomMessage(ctx, rid, "mock")
				if poll() != "43" || connects.Load() == before {
					t.Fatal("expired session was not replaced")
				}
				return
			}
			if err = h.SetEnabled(one.ID, false); err != nil {
				t.Fatal(err)
			}
			if mode == "rename" {
				renamed, err := h.RegisterHTTPChannel(ctx, one.ID, "", srv.URL, "new-key")
				if err != nil {
					t.Fatal(err)
				}
				if h.find(renamed.ID).channel.Account.Username != "label-new-key" {
					t.Fatal("display label not refreshed")
				}
				if err = h.SetEnabled(renamed.ID, true); err != nil {
					t.Fatal(err)
				}
				rooms, err = h.ListRooms(ctx)
				if err != nil || len(rooms) != 1 || rooms[0].ID != rid || rooms[0].AccountID != "u1" || poll() != "43" {
					t.Fatal("rename lost history or cursor", rooms, err)
				}
				if err = h.DeliverScheduled(ctx, rid, scheduler.Occurrence{ScheduleID: "daily", Name: "daily"}); err != nil {
					t.Fatal(err)
				}
				return
			}
			if err = h.RemoveHTTPChannel(one.ID); err != nil {
				t.Fatal(err)
			}
			if mode == "accountChange" {
				platform.Store("u2")
			} else {
				platform.Store("u-other")
				if _, err = reg(); err != nil {
					t.Fatal(err)
				}
				platform.Store("u1")
			}
			next, err := reg()
			if err != nil {
				t.Fatal(err)
			}
			if (next.ID == one.ID) == (mode == "accountChange") {
				t.Fatal("unexpected binding", next)
			}
			if err = h.SetEnabled(next.ID, true); err != nil {
				t.Fatal(err)
			}
			cur := poll()
			err = h.DeliverScheduled(ctx, rid, scheduler.Occurrence{ScheduleID: "daily", Name: "daily"})
			if mode == "accountChange" {
				if cur != "" || err == nil {
					t.Fatal("different account inherited old cursor or schedule", cur, err)
				}
				return
			}
			if cur != "43" || err != nil {
				t.Fatalf("resume cursor=%q, schedule delivery: %v", cur, err)
			}
		})
	}
}

func TestDisplayNameDoesNotIdentifyAccounts(t *testing.T) {
	var display atomic.Value
	home := t.TempDir()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		label := display.Load().(string)
		var req struct{ Password string }
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		account := "first"
		if req.Password == "secret-b" {
			account = "second"
		}
		json.NewEncoder(w).Encode(map[string]any{"channel_id": "test", "account_id": account, "username": label, "token": "session", "capabilities": []string{}, "name": "Test"})
	}))
	defer srv.Close()
	h, err := New(t.Context(), home, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	open := func(user, pw string) HTTPRegistration {
		display.Store(user)
		r, err := h.RegisterHTTPChannel(t.Context(), "", "", srv.URL, pw)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	a := open("shared", "secret-a")
	b := open("shared", "secret-b")
	if a.ID == b.ID || b.Existing {
		t.Fatal("two platform accounts with same login were merged")
	}
	if again := open("another", "secret-a"); !again.Existing || again.ID != a.ID {
		t.Fatal("alias created a second copy of one account")
	}
	h.Close()
	h, err = New(t.Context(), home, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	for id, want := range map[string]string{a.ID: "secret-a", b.ID: "secret-b"} {
		ch := h.find(id).channel
		data, err := os.ReadFile(ch.Account.CredentialPath(home))
		if err != nil || !strings.Contains(string(data), want) || ch.AccountID() != ch.Account.AccountID {
			t.Fatal("wrong account after restart", id, err)
		}
	}
}

func TestDuplicateSourcePreservesCredentials(t *testing.T) {
	home := t.TempDir()
	if _, err := config.Load(home); err != nil {
		t.Fatal(err)
	}
	ch := config.Channel{ID: "wechat", PluginID: "wechat-linux", Username: "a", AccountID: "A"}
	m := channelplugin.Manifest{ID: ch.PluginID, ChannelID: ch.ID, Fields: []channelplugin.Field{{Key: "password", Type: "secret", Required: true}}}
	c := messages.New(home, ch, nil, nil, nil)
	if err := c.SaveManaged(m, map[string]any{"password": "old-test", "group_remark_pattern": "^team"}); err != nil {
		t.Fatal(err)
	}
	h, err := New(t.Context(), home, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"channel_id":"wechat","account_id":"A","name":"fake","username":"a","capabilities":[],"token":"test"}`)
	}))
	defer srv.Close()
	res, err := h.RegisterHTTPChannel(t.Context(), "", "", srv.URL, "new-test")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(home)
	if err != nil {
		t.Fatal(err)
	}
	e := cfg.Extensions[ch.ExtensionID()]
	data, err := os.ReadFile(ch.CredentialPath(home))
	if err != nil {
		t.Fatal(err)
	}

	if !res.Existing || !strings.Contains(string(data), "old-test") || e.Values["settings"] == nil || e.Channel.PluginID != ch.PluginID {
		t.Error("add replaced saved plugin")
	}
}
