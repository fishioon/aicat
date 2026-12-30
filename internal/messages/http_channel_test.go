package messages

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fishioon/aicat/internal/config"
)

type httpMessagesResponse struct {
	Cursor   string    `json:"cursor"`
	Messages []Message `json:"messages"`
}

func TestHTTPChannelEndToEnd(t *testing.T) {
	home := roomTestHome(t)
	const token = "secret-token-123"
	const extRoomID = "123456@chatroom"
	const remoteID = "https://cdn.example.test/spec%20v1.pdf?key=a%2Bb&part=2"

	var (
		connectCalls atomic.Int32
		mediaCalls   atomic.Int32
		roomCalls    atomic.Int32
		mu           sync.Mutex
		cursors      []string
		sentReqs     []SendRequest
		polledOnce   atomic.Bool
	)

	now := time.Now().UnixMilli()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/connect" {
			if r.Method != http.MethodPost {
				t.Errorf("expected POST, got %s", r.Method)
			}
			var req httpConnectRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Password != token {
				w.WriteHeader(http.StatusUnauthorized)
				_ = json.NewEncoder(w).Encode(map[string]string{"error": "unauthorized"})
				return
			}
			n := connectCalls.Add(1)
			if n == 1 {
				w.WriteHeader(http.StatusServiceUnavailable)
				_ = json.NewEncoder(w).Encode(map[string]string{
					"error": "请先登录微信",
					"url":   "/login",
				})
				return
			}
			_ = json.NewEncoder(w).Encode(httpConnectResponse{
				ChannelID:    "wechat-http",
				Username:     "new-display",
				Name:         "微信 HTTP",
				Token:        "sess-" + token,
				Capabilities: []string{"rooms", "send", "media", "local_file", "local_media"},
				AccountID:    "u1",
			})
			return
		}
		if r.Header.Get("Authorization") != "Bearer sess-"+token {
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "unauthorized"})
			return
		}
		switch r.URL.Path {
		case "/v1/messages":
			cursor := r.URL.Query().Get("cursor")
			mu.Lock()
			cursors = append(cursors, cursor)
			mu.Unlock()
			if cursor == "" && polledOnce.CompareAndSwap(false, true) {
				_ = json.NewEncoder(w).Encode(httpMessagesResponse{
					Cursor: "128",
					Messages: []Message{
						{MessageHeader: MessageHeader{MsgID: "m7",

							From:       "u2",
							MsgTime:    now,
							MentionIDs: []string{"u1"},
							MsgType:    TypeText}, RoomID: extRoomID,

							Content: Content{Payload: Payload{Text: &Text{Content: "收到设计稿了吗？"}}},
						},
						{MessageHeader: MessageHeader{MsgID: "m8",

							From:    "u1",
							MsgTime: now,
							MsgType: TypeImage}, RoomID: extRoomID,

							Content: Content{Payload: Payload{Image: &Image{MediaID: "img3", Width: 100, Height: 80}}},
						},
						{MessageHeader: MessageHeader{MsgID: "m9",

							From:    "u2",
							MsgTime: now,
							MsgType: TypeUnknown}, RoomID: extRoomID,

							Content: Content{Payload: Payload{Unknown: &Unknown{MsgType: "custom_card", Description: "未知卡片"}}},
						},
					},
				})
				return
			}
			select {
			case <-r.Context().Done():
				return
			case <-time.After(150 * time.Millisecond):
				_ = json.NewEncoder(w).Encode(httpMessagesResponse{Cursor: cursor, Messages: []Message{}})
			}
		case "/v1/room":
			roomCalls.Add(1)
			gotID := r.URL.Query().Get("roomid")
			if gotID != extRoomID {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_ = json.NewEncoder(w).Encode(Room{
				ID: extRoomID, RoomProfile: RoomProfile{
					Type: "group",
					Name: "设计讨论",
					Members: []User{
						{ID: "u1", Name: "Fish"},
						{ID: "u2", Name: "Alice", Remark: "设计师"},
					}},
			})
		case "/v1/media":
			if r.Method == http.MethodPost {
				body, err := io.ReadAll(r.Body)
				if err != nil || string(body) != "pdf-bytes" || !strings.Contains(r.Header.Get("Content-Disposition"), "spec.pdf") {
					t.Errorf("invalid media upload: disp=%q body=%q err=%v", r.Header.Get("Content-Disposition"), string(body), err)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				_ = json.NewEncoder(w).Encode(httpUploadMediaResponse{MediaID: remoteID})
				return
			}
			mediaCalls.Add(1)
			if r.URL.Query().Has("roomid") || r.URL.Query().Has("output_dir") || r.URL.Query().Get("media_id") != "img3" {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.Header().Set("Content-Type", "image/png")
			w.Header().Set("Content-Disposition", `attachment; filename="design.png"`)
			_, _ = w.Write([]byte("fake-png-binary-content"))
		case "/v1/messages/send":
			w.WriteHeader(http.StatusNotFound)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	origHandler := srv.Config.Handler
	srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/messages" && r.Method == http.MethodPost {
			if r.Header.Get("Authorization") != "Bearer sess-"+token {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			var req SendRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if req.MsgType == TypeFile {
				if req.File == nil || req.File.MediaID != remoteID || req.RoomID != extRoomID || req.RequestID == "" {
					t.Errorf("invalid file send json %+v", req)
				}
			}
			mu.Lock()
			sentReqs = append(sentReqs, req)
			mu.Unlock()
			if req.MsgType == TypeText {
				_, _ = w.Write([]byte(`{}`))
				return
			}
			_ = json.NewEncoder(w).Encode(httpSendResponse{MsgID: "m10"})
			return
		}
		origHandler.ServeHTTP(w, r)
	})

	var sawLoginURL atomic.Bool
	ch := New(home, config.Channel{ID: "wechat-http", Username: "fish", AccountID: "u1", Endpoint: srv.URL}, nil, func() {}, func() {})
	ch.changed = func() {
		ch.mu.Lock()
		phase, p := ch.state.Phase, ch.state.Progress
		ch.mu.Unlock()
		if phase == "connecting" && sawLoginURL.Load() && p == nil {
			t.Error("login prompt disappeared during retry")
		}
		if p != nil && p.URL == srv.URL+"/login" {
			sawLoginURL.Store(true)
		}
	}

	if err := writeJSON(ch.Account.CredentialPath(home), AccountConfig{Secret: token}); err != nil {
		t.Fatalf("Configure failed: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- ch.Run(ctx, nil)
	}()

	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		has128 := len(cursors) >= 2 && cursors[1] == "128"
		mu.Unlock()
		if has128 && roomCalls.Load() >= 1 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}

	if !sawLoginURL.Load() {
		t.Fatalf("expected 503 login URL %s/login to be reported in Progress", srv.URL)
	}
	mu.Lock()
	if len(cursors) < 2 || cursors[0] != "" || cursors[1] != "128" {
		t.Fatalf("unexpected cursor sequence: %v", cursors)
	}
	mu.Unlock()

	accountID := ch.AccountID()
	internalID, err := ch.resolveID(accountID, extRoomID)
	if err != nil || internalID == "" {
		t.Fatalf("resolveID failed: %q %v", internalID, err)
	}

	msgs, err := ch.readMessages(accountID, extRoomID, 20)
	if err != nil {
		t.Fatalf("readMessages failed: %v", err)
	}
	if len(msgs) != 3 {
		t.Fatalf("expected 3 messages, got %d", len(msgs))
	}
	if msgs[2].MsgType != TypeUnknown || msgs[2].Unknown == nil || msgs[2].Unknown.MsgType != "custom_card" {
		t.Fatalf("expected unknown message preserved, got %+v", msgs[2])
	}

	entry, err := readRoomRow(home, internalID)
	meta := entry.Room
	if err != nil {
		t.Fatalf("readRoomRow failed: %v", err)
	}
	alice, ok := meta.Member("u2")
	if meta.Name != "设计讨论" || meta.Type != "group" || !ok || alice.Name != "Alice" || alice.Remark != "设计师" {
		t.Fatalf("unexpected room meta: %+v", meta)
	}

	if cursor, err := ch.loadCursor(); err != nil || cursor != "128" {
		t.Fatalf("saved cursor = %q, err = %v", cursor, err)
	}

	roomIdent, err := RoomIdentityByID(home, internalID)
	if err != nil {
		t.Fatalf("RoomIdentityByID failed: %v", err)
	}
	media, err := ch.GetRoomMedia(ctx, roomIdent, "img3")
	if err != nil || media.Status != "available" || media.Filename != "design.png" {
		t.Fatalf("GetRoomMedia failed: media=%+v err=%v", media, err)
	}
	media2, err := ch.GetRoomMedia(ctx, roomIdent, "img3")
	if err != nil || media2.Status != "available" || mediaCalls.Load() != 1 {
		t.Fatalf("expected cached media without extra HTTP call: media=%+v calls=%d err=%v", media2, mediaCalls.Load(), err)
	}

	textReceipt, err := ch.Deliver(ctx, roomIdent, "收到了。", "", func() bool { return true })
	if err != nil || textReceipt.Status != "sent" {
		t.Fatalf("text Deliver failed: receipt=%+v err=%v", textReceipt, err)
	}

	roomDir := ch.roomDir(internalID)
	if err := os.WriteFile(filepath.Join(roomDir, "spec.pdf"), []byte("pdf-bytes"), 0600); err != nil {
		t.Fatalf("write room file failed: %v", err)
	}
	fileReceipt, err := ch.Deliver(ctx, roomIdent, "", "spec.pdf", func() bool { return true })
	if err != nil || fileReceipt.Status != "sent" || fileReceipt.MsgID != "m10" {
		t.Fatalf("file Deliver failed: receipt=%+v err=%v", fileReceipt, err)
	}

	mu.Lock()
	if len(sentReqs) != 2 || sentReqs[0].RequestID != textReceipt.ID || textReceipt.ID == fileReceipt.ID || sentReqs[1].RequestID != fileReceipt.ID || sentReqs[0].RoomID != extRoomID || sentReqs[1].MsgType != TypeFile {
		t.Fatalf("unexpected sent requests: %+v", sentReqs)
	}
	mu.Unlock()

	cancel()
	<-done
}

func TestHTTPRejectsMessagesWithoutCursorProgress(t *testing.T) {
	for _, next := range []string{"", "previous"} {
		t.Run("cursor="+next, func(t *testing.T) {
			ch := New(roomTestHome(t), config.Channel{ID: "test", Username: "src"}, nil, func() {}, func() {})
			bindTestAccount(t, ch, "src")
			if err := ch.saveCursor("previous"); err != nil {
				t.Fatal(err)
			}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if got := r.URL.Query().Get("cursor"); got != "previous" {
					t.Errorf("poll cursor = %q, want previous", got)
				}
				_ = json.NewEncoder(w).Encode(httpMessagesResponse{
					Cursor:   next,
					Messages: []Message{{MessageHeader: MessageHeader{MsgID: "m", MsgTime: time.Now().UnixMilli(), MsgType: TypeText}, RoomID: "room", Content: Content{Payload: Payload{Text: &Text{Content: "hi"}}}}},
				})
			}))
			defer srv.Close()
			client, err := newHTTPSourceClient(srv.URL, "")
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			err = ch.pollHTTPLoop(ctx, &httpSession{client: client, selfID: "src"})
			if err == nil || ctx.Err() != nil {
				t.Fatalf("expected immediate cursor error, got %v", err)
			}
			if msgs, err := ch.readMessages("src", "room", 1); err != nil || len(msgs) != 0 {
				t.Fatalf("unexpected stored messages %v, err = %v", msgs, err)
			}
		})
	}
}

func TestHTTPReconnectRejectsChangedAccount(t *testing.T) {
	home := roomTestHome(t)
	const token = "edge-token-123"

	var (
		accountPhase atomic.Int32
		polled2      atomic.Bool
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/v1/connect" {
			var req httpConnectRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Password != token {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			me := "u1"
			if accountPhase.Load() != 0 {
				me = "u2"
			}
			_ = json.NewEncoder(w).Encode(httpConnectResponse{
				ChannelID: "wechat-http", Username: "new-display", Name: "微信", Token: "sess-" + token, Capabilities: []string{}, AccountID: me,
			})
			return
		}
		if r.Header.Get("Authorization") != "Bearer sess-"+token {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if accountPhase.Swap(1) != 0 {
			polled2.Store(true)
		}
		w.WriteHeader(http.StatusServiceUnavailable)
		io.WriteString(w, `{"error":"请先登录微信","url":"/login"}`)
	}))
	defer srv.Close()

	var loginHint string
	var mu sync.Mutex
	ch := New(home, config.Channel{ID: "wechat-http", Username: "fish", AccountID: "u1", Endpoint: srv.URL}, nil, func() {}, func() {})
	ch.changed = func() {
		ch.mu.Lock()
		p := ch.state.Progress
		ch.mu.Unlock()
		if p != nil && p.URL != "" {
			mu.Lock()
			loginHint = p.Hint
			mu.Unlock()
		}
	}
	if err := writeJSON(ch.Account.CredentialPath(home), AccountConfig{Secret: token}); err != nil {
		t.Fatalf("Configure failed: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- ch.Run(ctx, nil) }()

	deadline := time.Now().Add(5 * time.Second)
	for {
		ch.mu.Lock()
		blocked := ch.state.Phase == "error" && strings.Contains(ch.state.Error, "账号已变化")
		ch.mu.Unlock()
		if blocked {
			break
		}
		if time.Now().After(deadline) || polled2.Load() {
			t.Fatal("another account was allowed to poll")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if ch.AccountID() != "u1" {
		t.Fatal("binding changed on reconnect")
	}
	mu.Lock()
	hint := loginHint
	mu.Unlock()
	if hint == "" || hint == "请先登录微信" {
		t.Fatalf("expected login hint with {url} placeholder, got %q", hint)
	}

	cancel()
	<-done
}

func TestHTTPAcceptedReceipt(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusAccepted)
		io.WriteString(w, `{}`)
	}))
	defer srv.Close()
	client, err := newHTTPSourceClient(srv.URL, "")
	if err != nil {
		t.Fatal(err)
	}
	receipt := client.SendMessage(t.Context(), SendRequest{RequestID: "req-202", RoomID: "dm_alice", MsgType: TypeText, Text: &Text{Content: "test 202"}})
	if receipt.Status != "unknown" || receipt.ID != "req-202" {
		t.Fatalf("HTTP 202 receipt=%+v", receipt)
	}
}

func TestConnectRequiresAccount(t *testing.T) {
	for _, field := range []string{`"account_id":null`, `"account_id":""`, `"account_id":" "`, `"me":{"id":"wxid_legacy"}`} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			io.WriteString(w, `{"channel_id":"wechat-linux","username":"alice","name":"Inbox","token":"sess-1","capabilities":[],`+field+`}`)
		}))
		_, err := ConnectHTTP(t.Context(), srv.URL, "")
		srv.Close()
		if err == nil || !strings.Contains(err.Error(), "account_id") {
			t.Fatalf("field=%s err=%v", field, err)
		}
	}
}

func TestPartialBatchRetriesOnlyFailedRoom(t *testing.T) {
	home := roomTestHome(t)
	ch := New(home, config.Channel{ID: "inbox", Username: "alice"}, nil, func() {}, func() {})
	src := "alice"
	ch.dispatcher = newDispatcher(t.Context(), ch, src)
	if err := ch.saveRooms(src, []Room{
		{ID: "A", RoomProfile: RoomProfile{Type: "direct", Name: "A"}},
		{ID: "B", RoomProfile: RoomProfile{Type: "direct", Name: "B"}},
		{ID: "C", RoomProfile: RoomProfile{Type: "direct", Name: "C"}},
	}); err != nil {
		t.Fatal(err)
	}
	id, err := ch.resolveID(src, "B")
	if err != nil {
		t.Fatal(err)
	}
	dir := ch.roomDir(id)
	if err = os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	blocker := filepath.Join(dir, "context")
	if err = os.WriteFile(blocker, []byte("block"), 0600); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UnixMilli()
	var batch []Message
	for _, s := range []string{"A", "B", "C"} {
		batch = append(batch, Message{MessageHeader: MessageHeader{MsgID: "m" + s, From: "bob", MsgTime: now, MsgType: TypeText}, RoomID: s, Content: Content{Payload: Payload{Text: &Text{Content: "hi"}}}})
	}
	blocked := false
	ch.changed = func() {
		if ch.state.Error == "" {
			return
		}
		blocked = true
		if rows, err := ch.readMessages(src, "C", 5); err != nil || len(rows) != 1 {
			t.Fatalf("healthy room behind failure blocked: %v %v", rows, err)
		}
		if err := os.Remove(blocker); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err = ch.receiveMessages(ctx, &httpSession{selfID: src}, batch); err != nil || !blocked {
		t.Fatalf("storage retry: blocked=%t, err=%v", blocked, err)
	}
	for _, msg := range batch {
		rows, err := ch.readMessages(src, msg.RoomID, 5)
		if err != nil || len(rows) != 1 || rows[0].MsgID != msg.MsgID {
			t.Errorf("history for %s: %v %v", msg.RoomID, rows, err)
		}
		id, err := ch.resolveID(src, msg.RoomID)
		if err != nil {
			t.Fatal(err)
		}
		q := ch.dispatcher.queues[id]
		if q == nil || len(q.pending) != 1 || q.pending[0].message.MsgID != msg.MsgID {
			t.Errorf("expected one dispatch for %s", msg.MsgID)
		}
	}
}

func TestRoomRefreshOnNewSenderAndExpiry(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch calls.Add(1) {
		case 1:
			io.WriteString(w, `{"id":"r","type":"group","members":[{"id":"a","name":"Ana"},{"id":"b","name":"Bob"}]}`)
		case 2:
			io.WriteString(w, `{"id":"r","type":"group","members":[{"id":"a","name":"Ana"},{"id":"c","name":"Chris"}]}`)
		default:
			w.WriteHeader(409)
			io.WriteString(w, `{"error":"ACCOUNT_CHANGED"}`)
		}
	}))
	defer srv.Close()
	ch := New(roomTestHome(t), config.Channel{ID: "inbox", AccountID: "me"}, nil, nil, nil)
	client, _ := newHTTPSourceClient(srv.URL, "")
	s := &httpSession{client: client, selfID: "me", info: httpConnectResponse{Capabilities: []string{"rooms"}}, rooms: make(map[string]sessionRoom)}
	refresh := func(from string) error {
		var batch []Message
		for _, id := range from {
			batch = append(batch, Message{MessageHeader: MessageHeader{From: string(id)}, RoomID: "r"})
		}
		return ch.refreshHTTPRooms(t.Context(), s, map[string][]Message{"r": batch})
	}
	for _, from := range []string{"a", "aa", "abab", "bb"} {
		if err := refresh(from); err != nil || calls.Load() != 1 {
			t.Fatal(from, calls.Load(), err)
		}
	}
	if err := refresh("acc"); err != nil || calls.Load() != 2 {
		t.Fatal(calls.Load(), err)
	}
	cached := s.rooms["r"]
	cached.expires = time.Now().Add(-time.Minute)
	s.rooms["r"] = cached
	if err := refresh("c"); err == nil || calls.Load() != 3 {
		t.Fatal("cached Room silently ignored expiry or 409")
	}
}

func TestHTTPTriggerWindowAndReplay(t *testing.T) {
	ch := New(roomTestHome(t), config.Channel{ID: "inbox", Username: "alice"}, nil, func() {}, func() {})
	if err := ch.saveRooms("platform", []Room{{ID: "chat", RoomProfile: RoomProfile{Type: "direct", Name: "Chat"}}}); err != nil {
		t.Fatal(err)
	}
	recent, old := time.Now().Add(-5*time.Minute).UnixMilli(), time.Now().Add(-15*time.Minute).UnixMilli()
	var batch []Message
	for _, id := range []string{"recent", "old", "anonymous", "self"} {
		m := Message{MessageHeader: MessageHeader{MsgID: id, From: "peer", MsgTime: recent, MsgType: TypeText}, RoomID: "chat", Content: Content{Payload: Payload{Text: &Text{Content: "hi"}}}}
		switch id {
		case "old":
			m.MsgTime = old
		case "anonymous":
			m.From = ""
		case "self":
			m.From = "platform"
		}
		batch = append(batch, m)
	}
	rowsRoomID, err := ch.resolveID("platform", "chat")
	if err != nil {
		t.Fatal(err)
	}
	for i, stage := range []string{"initial", "next", "reconnect"} {
		if stage != "next" {
			ch.dispatcher = newDispatcher(t.Context(), ch, "platform")
		}
		if err := ch.receiveMessages(t.Context(), &httpSession{selfID: "platform"}, batch); err != nil {
			t.Fatal(err)
		}
		rows, err := ch.readMessages("platform", "chat", 40)
		if err != nil || len(rows) != len(batch)*(i+1) {
			t.Fatalf("%s: archived %d messages: %v", stage, len(rows), err)
		}
		ch.mu.Lock()
		q := ch.dispatcher.queues[rowsRoomID]
		ch.mu.Unlock()
		if q == nil || len(q.pending) != []int{1, 2, 1}[i] {
			t.Fatalf("%s: unexpected dispatch count", stage)
		}
		for _, item := range q.pending {
			if item.message.MsgID != "recent" {
				t.Fatalf("%s: triggered %s", stage, item.message.MsgID)
			}
		}
	}
}

func TestCursorWriteRetryDoesNotRepollBatch(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	var ch *Channel
	var db *roomDB
	ch = New(roomTestHome(t), config.Channel{ID: "inbox", Username: "alice"}, nil, func() {
		if ch.state.Error != "" {
			if _, err := db.sql.Exec("DROP TRIGGER deny_cursor"); err != nil {
				t.Error(err)
			}
		}
	}, func() {})
	db = bindTestAccount(t, ch, "platform")
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/room" {
			io.WriteString(w, `{"id":"chat","type":"direct","name":"Chat"}`)
			return
		}
		if calls.Add(1) == 1 {
			if _, err := db.sql.Exec("CREATE TRIGGER deny_cursor BEFORE INSERT ON channel_cursors BEGIN SELECT RAISE(FAIL,'blocked'); END"); err != nil {
				t.Error(err)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"cursor": "page+A/2",
				"messages": []map[string]any{{
					"msgid": "a", "roomid": "chat", "from": "peer", "msgtime": time.Now().UnixMilli(),
					"msgtype": "text", "text": map[string]string{"content": "hi"},
				}},
			})
			return
		}
		if got := r.URL.Query().Get("cursor"); got != "page+A/2" {
			t.Errorf("cursor=%q", got)
		}
		cancel()
	}))
	defer srv.Close()
	client, err := newHTTPSourceClient(srv.URL, "")
	if err != nil {
		t.Fatal(err)
	}
	ch.pollHTTPLoop(ctx, &httpSession{client: client, selfID: "platform", rooms: map[string]sessionRoom{}})
	cur, err := ch.loadCursor()
	rows, readErr := ch.readMessages("platform", "chat", 5)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if err != nil || cur != "page+A/2" || calls.Load() != 2 || len(rows) != 1 {
		t.Fatalf("cursor=%q, calls=%d, records=%d, err=%v", cur, calls.Load(), len(rows), err)
	}
}

func TestPollSkipsInvalidMessagesWithoutRooms(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ch := New(roomTestHome(t), config.Channel{ID: "inbox", Username: "alice"}, nil, func() {}, func() {})
	bindTestAccount(t, ch, "me")
	var logs strings.Builder
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	defer slog.SetDefault(prev)

	var polls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/messages" {
			t.Errorf("unexpected request: %s", r.URL)
			http.NotFound(w, r)
			return
		}
		switch polls.Add(1) {
		case 2:
			if r.URL.Query().Get("cursor") != "page/1" {
				t.Error("mixed page did not advance cursor")
			}
			io.WriteString(w, `{"cursor":"page/2","messages":[null]}`)
			return
		case 3:
			if r.URL.Query().Get("cursor") != "page/2" {
				t.Error("invalid-only page did not advance cursor")
			}
			io.WriteString(w, `{"cursor":"page/3","messages":[`)
			return
		}
		io.WriteString(w, `{"cursor":"page/1","messages":[
			{"msgid":"a","roomid":"r","msgtime":1,"msgtype":"text","text":{"content":"first"}},
			{"msgid":"b","roomid":"r","msgtime":"invalid","msgtype":"text","text":{"content":"private-body"}},
			{"msgid":"c","roomid":"r","msgtime":1,"msgtype":"text","image":{}},
			{"msgid":"d","roomid":"r","msgtime":1,"from":"aicat","msgtype":"schedule","schedule":{}},
			{"msgid":"e","roomid":"r","msgtime":1,"msgtype":"unknown","unknown":{"msgtype":"unparsed","description":"`+strings.Repeat("A", MaxMessageBytes)+`"}},
			{"msgid":"f","roomid":"r","msgtime":2,"msgtype":"unknown","unknown":{"msgtype":"other","description":"unrecognized","raw":"private-body"}},
			{"msgid":"g","roomid":"r","msgtime":3,"msgtype":"text","text":{"content":"last"}}
		]}`)
	}))
	defer srv.Close()
	client, err := newHTTPSourceClient(srv.URL, "")
	if err != nil {
		t.Fatal(err)
	}
	err = ch.pollHTTPLoop(ctx, &httpSession{client: client, selfID: "me"})
	if err == nil || ctx.Err() != nil || polls.Load() != 3 {
		t.Fatalf("expected invalid page error, got %v after %d polls", err, polls.Load())
	}
	if cur, err := ch.loadCursor(); err != nil || cur != "page/2" {
		t.Fatalf("cursor after malformed page: %q, %v", cur, err)
	}
	rows, err := ch.readMessages("me", "r", 10)
	if err != nil || len(rows) != 3 || rows[0].MsgID != "a" || rows[1].MsgType != TypeUnknown || rows[2].MsgID != "g" {
		t.Fatalf("history: %v %v", rows, err)
	}
	id, err := ch.resolveID("me", "r")
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(ch.roomDir(id), "context", "messages.log"))
	if err != nil || strings.Contains(string(data), "private-body") {
		t.Fatalf("invalid message body or unknown.raw persisted: %v", err)
	}
	if strings.Count(logs.String(), "level=WARN") != 5 || !strings.Contains(logs.String(), "channel=inbox index=1 error=") || strings.Contains(logs.String(), "private-body") {
		t.Error("expected one warning per skipped message without message content")
	}
}

func TestInvalidExternalMessage(t *testing.T) {
	for _, body := range []string{
		`"msgtype":"text","image":{}`, `"msgtype":"text","text":{},"image":{}`,
		`"msgtype":"text","text":{},"relay":{}`,
		`"from":"aicat","msgtype":"text","text":{}`,
		`"from":"peer","msgtype":"schedule","schedule":{}`,
		`"from":"peer","msgtype":"relay","relay":{}`,
		`"msgtype":"mixed","mixed":{"item":[{"msgtype":"text","file":{}}]}`,
		`"msgtype":"chatrecord","chatrecord":{"item":[{"msgtype":"schedule","schedule":{}}]}`,
		`"msgtype":"mixed","mixed":{"item":[]}`,
		`"msgtype":"unknown","unknown":{}`, `"msgtype":"meeting","meeting":{}`,
	} {
		var m Message
		if err := json.Unmarshal([]byte(`{"msgid":"a","roomid":"r","msgtime":1,`+body+"}"), &m); err != nil {
			t.Fatal(err)
		}
		if m.validateExternal() == nil {
			t.Errorf("accepted %s", body)
		}
	}
}

func TestFileDeliveryStopsWhenSessionChanges(t *testing.T) {
	ch := New(roomTestHome(t), config.Channel{ID: "inbox", Username: "alice"}, nil, func() {}, func() {})
	bindTestAccount(t, ch, "alice")
	room := RoomIdentity{ID: newID(), Channel: ch.id, AccountID: "alice", Conversation: "chat"}
	dir := ch.roomDir(room.ID)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "test.txt"), []byte("test"), 0600); err != nil {
		t.Fatal(err)
	}
	var uploads atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/media" {
			t.Errorf("unexpected send to %s", r.URL)
			return
		}
		uploads.Add(1)
		ch.mu.Lock()
		ch.httpSession = &httpSession{selfID: "bob"}
		ch.mu.Unlock()
		io.WriteString(w, `{"media_id":"media"}`)
	}))
	defer srv.Close()
	client, err := newHTTPSourceClient(srv.URL, "")
	if err != nil {
		t.Fatal(err)
	}
	ch.state.Phase = "connected"
	ch.httpSession = &httpSession{selfID: "alice", client: client, info: httpConnectResponse{Capabilities: []string{"send", "media"}}}
	if _, err := ch.Deliver(t.Context(), room, "", "test.txt", func() bool { return true }); err == nil || uploads.Load() != 1 {
		t.Fatalf("session change during upload: %v, uploads=%d", err, uploads.Load())
	}
}

func bindTestAccount(t *testing.T, ch *Channel, id string) *roomDB {
	t.Helper()
	ch.Account.AccountID = id
	if err := ch.checkIdentity(httpConnectResponse{ChannelID: ch.id, Username: ch.Account.Username, AccountID: id}); err != nil {
		t.Fatal(err)
	}
	db, err := openRoomDB(ch.home)
	if err != nil {
		t.Fatal(err)
	}
	return db
}

func TestRoomImagePreviewUpgrade(t *testing.T) {
	ch := New(roomTestHome(t), config.Channel{ID: "inbox", Username: "alice"}, nil, func() {}, func() {})
	room := RoomIdentity{ID: newID(), Channel: ch.id, AccountID: "alice", Conversation: "chat"}
	dir := ch.roomDir(room.ID)
	if err := os.MkdirAll(filepath.Join(dir, "context"), 0700); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch calls.Add(1) {
		case 1, 3:
			w.Header().Set("Content-Disposition", `attachment; filename="image-preview.jpg"`)
			io.WriteString(w, "preview")
		case 2:
			w.WriteHeader(http.StatusServiceUnavailable)
		case 4:
			w.Header().Set("Content-Disposition", `attachment; filename="image.png"`)
			io.WriteString(w, "original")
		default:
			t.Error("retrieved cached original again")
		}
	}))
	defer srv.Close()
	client, err := newHTTPSourceClient(srv.URL, "")
	if err != nil {
		t.Fatal(err)
	}
	ch.httpSession = &httpSession{selfID: room.AccountID, client: client, info: httpConnectResponse{Capabilities: []string{"media"}}}
	for i, want := range []string{"preview", "preview", "preview", "original", "original"} {
		media, err := ch.GetRoomMedia(t.Context(), room, "photo")
		if err != nil || media.Status != "available" {
			t.Fatalf("read %d: %+v, %v", i, media, err)
		}
		got, err := os.ReadFile(filepath.Join(dir, media.Path))
		if err != nil || string(got) != want {
			t.Fatalf("read %d: got %q, %v, want %q", i, got, err, want)
		}
	}
	if calls.Load() != 4 {
		t.Fatalf("expected four downloads, got %d", calls.Load())
	}
}

func TestManagedFileDeliveryUsesRoomOriginal(t *testing.T) {
	ch := New(roomTestHome(t), config.Channel{ID: "inbox", PluginID: "inbox-local", Username: "alice"}, nil, func() {}, func() {})
	bindTestAccount(t, ch, "alice")
	room := RoomIdentity{ID: newID(), Channel: ch.id, AccountID: "alice", Conversation: "chat"}
	dir := ch.roomDir(room.ID)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	name, err := SaveGeneratedImage(ch.home, room, []byte("original"))
	if err != nil || !strings.HasPrefix(name, "output/image-") {
		t.Fatalf("generated path %q: %v", name, err)
	}
	original := filepath.Join(dir, name)
	before, err := os.Stat(original)
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var req SendRequest
		if r.Method != "POST" || r.URL.Path != "/v1/messages" || json.NewDecoder(r.Body).Decode(&req) != nil ||
			req.RoomID != room.Conversation || req.MsgType != TypeFile || req.File == nil ||
			!strings.HasPrefix(req.File.MediaID, "file:///") {
			t.Errorf("unexpected delivery: %s %+v", r.URL.Path, req.File)
			return
		}
		u, err := url.Parse(req.File.MediaID)
		if err != nil || u.Host != "" || u.RawQuery != "" || u.Fragment != "" ||
			strings.TrimPrefix(u.Path, "/") != strings.TrimPrefix(filepath.ToSlash(original), "/") {
			t.Errorf("file ID does not identify the original: %q", req.File.MediaID)
		}
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	client, err := newHTTPSourceClient(srv.URL, "managed")
	if err != nil {
		t.Fatal(err)
	}
	ch.state.Phase = "connected"
	ch.httpSession = &httpSession{selfID: "alice", client: client, info: httpConnectResponse{Capabilities: []string{"send", "local_file"}}}
	send := func(path string) Receipt {
		receipt, err := ch.Deliver(t.Context(), room, "", path, func() bool { return true })
		if err != nil {
			t.Fatal(err)
		}
		return receipt
	}
	if receipt := send(name); receipt.Status != "unknown" {
		t.Fatalf("unconfirmed delivery: %+v", receipt)
	}
	if after, err := os.Stat(original); err != nil || !os.SameFile(before, after) {
		t.Fatal("delivery replaced or removed the original")
	}
	for _, path := range []string{original, "file://" + original, "https://cdn.example.test/report", "../" + room.ID + "/" + name, "output/../" + name, "output/missing"} {
		if receipt := send(path); receipt.Status != "failed" {
			t.Fatalf("accepted %q", path)
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("unexpected uploads or sends: %d", calls.Load())
	}
}

func TestRoomOutputRejectsLinkedDirectory(t *testing.T) {
	home := roomTestHome(t)
	room := RoomIdentity{ID: newID()}
	dir := filepath.Join(home, "rooms", room.ID)
	other := t.TempDir()
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, filepath.Join(dir, "output")); err != nil {
		t.Skip(err)
	}
	if _, err := SaveGeneratedImage(home, room, []byte("private")); err == nil {
		t.Fatal("wrote through linked output directory")
	}
	if files, err := os.ReadDir(other); err != nil || len(files) != 0 {
		t.Fatalf("unexpected output: %v %v", files, err)
	}
}

func TestHTTPWebPage(t *testing.T) {
	for _, tc := range []struct {
		path, link, want string
	}{
		{"/desktop", "/login#ticket", "/login#ticket"},
		{"/desktop", "//other.example/login", ""},
		{"/desktop", "file:///tmp/page", ""},
		{"/desktop", "https://user:password@other.example/", ""},
		{"/desktop", "", ""},
		{"/redirect", "", ""},
		{"/invalid-session", "", ""},
		{"", "", ""},
		{"//other.example/desktop", "", ""},
		{"https://other.example/desktop", "", ""},
		{"/../outside", "", ""},
		{"/v1/connect", "", ""},
		{"/desktop?token=unsafe", "", ""},
	} {
		t.Run(tc.path+"-"+tc.link, func(t *testing.T) {
			var calls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/service/v1/connect":
					if r.Header.Get("Authorization") != "Bearer host-token" {
						t.Error("wrong handshake token")
					}
					json.NewEncoder(w).Encode(httpConnectResponse{ChannelID: "fixture", Username: "alice", Name: "Inbox", AccountID: "alice", Token: "session", Capabilities: []string{}, URL: tc.path})
				case "/service/redirect":
					http.Redirect(w, r, "/elsewhere", http.StatusFound)
				case "/service/invalid-session":
					w.WriteHeader(http.StatusUnauthorized)
				case "/service/desktop":
					calls.Add(1)
					if r.Method != "POST" || r.Header.Get("Authorization") != "Bearer session" || r.URL.RawQuery != "" {
						t.Error("wrong web request")
					}
					json.NewEncoder(w).Encode(map[string]string{"url": tc.link})
				default:
					t.Error("unexpected request", r.URL.Path)
					w.WriteHeader(404)
				}
			}))
			defer srv.Close()
			client, err := newHTTPSourceClient(srv.URL+"/service", "host-token")
			if err != nil {
				t.Fatal(err)
			}
			info, err := client.Connect(t.Context(), httpConnectRequest{})
			if err != nil {
				t.Fatal(err)
			}
			ch := &Channel{httpSession: &httpSession{client: client, info: info}, state: State{Phase: "connected"}}
			advertised := tc.path == "/desktop" || tc.path == "/redirect" || tc.path == "/invalid-session"
			if (info.URL != "") != advertised || calls.Load() != 0 {
				t.Fatal("wrong web page advertisement")
			}
			got, err := ch.WebURL(t.Context())
			if tc.want == "" {
				if err == nil || got != "" {
					t.Fatalf("unexpected link: %q", got)
				}
			} else if err != nil || got != srv.URL+tc.want || calls.Load() != 1 {
				t.Fatalf("link=%q err=%v", got, err)
			}
			ch.state.Phase = "stopped"
			if _, err := ch.WebURL(t.Context()); err == nil {
				t.Fatal("opened while stopped")
			}
		})
	}
}

func (s *Channel) resolveID(account, conv string) (string, error) {
	db, err := openRoomDB(s.home)
	if err != nil {
		return "", err
	}
	id, _, err := db.roomID(s.id, account, conv)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return id, err
}

func (s *Channel) readMessages(account, conv string, limit int) ([]Message, error) {
	id, err := s.resolveID(account, conv)
	if err != nil || id == "" {
		return nil, err
	}
	return ReadRoomMessages(context.Background(), s.home, id, limit)
}

func (c *Channel) saveRooms(account string, rooms []Room) error {
	db, err := openRoomDB(c.home)
	if err != nil {
		return err
	}
	for _, r := range rooms {
		if _, err = db.saveRoom(c.id, account, r); err != nil {
			return err
		}
	}
	return nil
}

func TestManagedMediaOutput(t *testing.T) {
	ch := New(roomTestHome(t), config.Channel{ID: "inbox", Username: "alice"}, nil, func() {}, func() {})
	ch.managed = true
	room := RoomIdentity{ID: newID(), Channel: ch.id, AccountID: "alice", Conversation: "S:alice+bob"}
	dir := ch.roomDir(room.ID)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		q := r.URL.Query()
		output := q.Get("output_dir")
		if filepath.Dir(output) != filepath.Join(dir, "attachments") || q.Has("roomid") {
			t.Errorf("unexpected media target %v", q)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		file := filepath.Join(output, "video.mp4")
		data := []byte("fixture")
		switch q.Get("media_id") {
		case "empty":
			data = nil
		case "wrong":
			file += ".part"
		case "fail":
			if err := os.WriteFile(file, data, 0600); err != nil {
				t.Error(err)
			}
			w.WriteHeader(http.StatusNotFound)
			return
		case "opaque:+/%data":
		default:
			t.Errorf("unexpected ID %v", q)
		}
		if err := os.WriteFile(file, data, 0600); err != nil {
			t.Error(err)
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"filename": "video.mp4"})
	}))
	defer srv.Close()
	client, err := newHTTPSourceClient(srv.URL, "")
	if err != nil {
		t.Fatal(err)
	}
	ch.httpSession = &httpSession{selfID: room.AccountID, client: client, info: httpConnectResponse{Capabilities: []string{"media", "local_media"}}}
	for _, id := range []string{"empty", "wrong", "fail"} {
		if _, err := ch.GetRoomMedia(t.Context(), room, id); err == nil {
			t.Errorf("invalid output for %s accepted", id)
		}
	}
	files, err := os.ReadDir(filepath.Join(dir, "attachments"))
	if err != nil || len(files) != 0 {
		t.Fatalf("stale downloads: %v, %v", files, err)
	}
	for range 2 {
		media, err := ch.GetRoomMedia(t.Context(), room, "opaque:+/%data")
		if err != nil || media.Filename != "video.mp4" {
			t.Fatalf("%+v: %v", media, err)
		}
		data, err := os.ReadFile(filepath.Join(dir, media.Path))
		if err != nil || string(data) != "fixture" {
			t.Fatalf("file: %s %v", data, err)
		}
	}
	if calls.Load() != 4 {
		t.Fatalf("unexpected requests: %d", calls.Load())
	}
}
