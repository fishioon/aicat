package messages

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
)

func TestHTTPChannelEndToEnd(t *testing.T) {
	home := t.TempDir()
	const token = "secret-token-123"
	const extRoomID = "123456@chatroom"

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
		if r.Header.Get("Authorization") != "Bearer "+token {
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "unauthorized"})
			return
		}
		switch r.URL.Path {
		case "/v1/connect":
			if r.Method != http.MethodPost {
				t.Errorf("expected POST, got %s", r.Method)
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
				ID:           "wechat-http",
				Name:         "微信 HTTP",
				Capabilities: []string{"rooms", "send", "media"},
				Me:           httpUser{ID: "u1", Name: "Fish"},
			})
		case "/v1/messages":
			cursor := r.URL.Query().Get("cursor")
			mu.Lock()
			cursors = append(cursors, cursor)
			mu.Unlock()
			if cursor == "" && polledOnce.CompareAndSwap(false, true) {
				_ = json.NewEncoder(w).Encode(httpMessagesResponse{
					Cursor: "128",
					Messages: []Message{
						{
							ID:         "m7",
							RoomID:     extRoomID,
							From:       "u2",
							Time:       &now,
							MentionIDs: []string{"u1"},
							Type:       "text",
							ArchiveBody: ArchiveBody{
								Text: &Text{Content: "收到设计稿了吗？"},
							},
						},
						{
							ID:     "m8",
							RoomID: extRoomID,
							From:   "u1",
							Time:   &now,
							Type:   "image",
							ArchiveBody: ArchiveBody{
								Image: json.RawMessage(`{"media_id":"img3","width":100,"height":80}`),
							},
						},
						{
							ID:     "m9",
							RoomID: extRoomID,
							From:   "u2",
							Time:   &now,
							Type:   "unknown",
							ArchiveBody: ArchiveBody{
								Unknown: json.RawMessage(`{"msgtype":"custom_card","description":"未知卡片"}`),
							},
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
			_ = json.NewEncoder(w).Encode(httpRoomResponse{
				ID:   extRoomID,
				Type: "group",
				Name: "设计讨论",
				Members: []httpUser{
					{ID: "u1", Name: "Fish"},
					{ID: "u2", Name: "Alice"},
				},
			})
		case "/v1/media":
			mediaCalls.Add(1)
			if r.URL.Query().Get("media_id") != "img3" {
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

	// Wrap handler to also support POST /v1/messages.
	origHandler := srv.Config.Handler
	srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/messages" && r.Method == http.MethodPost {
			if r.Header.Get("Authorization") != "Bearer "+token {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			var req SendRequest
			if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data;") {
				file, header, err := r.FormFile("attachment")
				if err != nil {
					t.Error(err)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				defer file.Close()
				body, err := io.ReadAll(file)
				if err != nil || string(body) != "pdf-bytes" || header.Filename != "spec.pdf" {
					t.Errorf("invalid upload %s, %v", header.Filename, err)
				}
				if err := json.Unmarshal([]byte(r.FormValue("message")), &req); err != nil || req.File != nil || req.RoomID != extRoomID || req.RequestID != "req-file-1" {
					t.Errorf("invalid upload metadata %+v, %v", req, err)
				}
			} else if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			mu.Lock()
			sentReqs = append(sentReqs, req)
			mu.Unlock()
			if req.MsgType == "text" {
				// Test HTTP 200 with omitted msgid.
				_, _ = w.Write([]byte(`{}`))
				return
			}
			_ = json.NewEncoder(w).Encode(httpSendResponse{MsgID: "m10"})
			return
		}
		origHandler.ServeHTTP(w, r)
	})

	var sawLoginURL atomic.Bool
	ch := NewHTTP(home, "wechat-http", nil, func() {}, func() {})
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

	if err := writeJSON(ch.httpBindingPath(), HTTPBinding{Endpoint: srv.URL, Token: token, Service: "wechat-http", AccountID: "u1", Source: ch.accountSource("u1")}); err != nil {
		t.Fatalf("Configure failed: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- ch.Run(ctx, nil)
	}()

	// Wait until connected and cursor "128" has been sent on the follow-up poll.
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

	source, err := ch.BoundSource()
	if err != nil {
		t.Fatalf("BoundSource failed: %v", err)
	}
	internalID := roomID("wechat-http", source, extRoomID)

	// Verify messages stored, Self computed from me.id, and RoomPresentation refreshed.
	msgs, err := ch.rooms.readMessages(source, extRoomID, 20)
	if err != nil {
		t.Fatalf("readMessages failed: %v", err)
	}
	if len(msgs) != 3 {
		t.Fatalf("expected 3 messages, got %d", len(msgs))
	}
	if msgs[0].Self || !msgs[1].Self {
		t.Fatalf("expected msgs[0].Self=false and msgs[1].Self=true, got %v, %v", msgs[0].Self, msgs[1].Self)
	}
	if msgs[2].Type != "unknown" || len(msgs[2].Unknown) == 0 {
		t.Fatalf("expected unknown message preserved, got type=%q unknown=%s", msgs[2].Type, string(msgs[2].Unknown))
	}

	pres, err := readPresentation(home, internalID)
	if err != nil {
		t.Fatalf("readPresentation failed: %v", err)
	}
	if pres.Name != "设计讨论" || pres.Kind != "group" || pres.Members["u2"].Name != "Alice" {
		t.Fatalf("unexpected presentation: %+v", pres)
	}

	if cursor, err := ch.loadCursor(source); err != nil || cursor != "128" {
		t.Fatalf("saved cursor = %q, err = %v", cursor, err)
	}

	// Verify media download and caching.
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

	// Verify POST /v1/messages for text (empty {} response -> sent).
	textReceipt, err := ch.Deliver(ctx, internalID, source, SendRequest{
		RequestID:  "req-text-1",
		RoomID:     extRoomID,
		ReplyTo:    "m7",
		MentionIDs: []string{"u2"},
		MsgType:    "text",
		Text:       &Text{Content: "收到了。"},
	}, func() error { return nil })
	if err != nil || textReceipt.Status != "sent" {
		t.Fatalf("text Deliver failed: receipt=%+v err=%v", textReceipt, err)
	}

	// Verify POST /v1/messages for local file inside Room dir.
	roomDir := ch.rooms.directory(source, extRoomID)
	if err := os.WriteFile(filepath.Join(roomDir, "spec.pdf"), []byte("pdf-bytes"), 0600); err != nil {
		t.Fatalf("write room file failed: %v", err)
	}
	fileReceipt, err := ch.Deliver(ctx, internalID, source, SendRequest{
		RequestID: "req-file-1",
		RoomID:    extRoomID,
		MsgType:   "file",
		File:      json.RawMessage(`{"path":"spec.pdf"}`),
	}, func() error { return nil })
	if err != nil || fileReceipt.Status != "sent" || fileReceipt.Result == nil || fileReceipt.Result.MessageID != "m10" {
		t.Fatalf("file Deliver failed: receipt=%+v err=%v", fileReceipt, err)
	}

	mu.Lock()
	if len(sentReqs) != 2 || sentReqs[0].RequestID != "req-text-1" || sentReqs[0].RoomID != extRoomID || sentReqs[1].MsgType != "file" {
		t.Fatalf("unexpected sent requests: %+v", sentReqs)
	}
	mu.Unlock()

	cancel()
	<-done
}

func TestHTTPRejectsMessagesWithoutCursorProgress(t *testing.T) {
	for _, next := range []string{"", "previous"} {
		t.Run("cursor="+next, func(t *testing.T) {
			ch := NewHTTP(t.TempDir(), "test", nil, func() {}, func() {})
			if err := ch.saveCursor("src", "previous"); err != nil {
				t.Fatal(err)
			}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if got := r.URL.Query().Get("cursor"); got != "previous" {
					t.Errorf("poll cursor = %q, want previous", got)
				}
				_ = json.NewEncoder(w).Encode(httpMessagesResponse{
					Cursor:   next,
					Messages: []Message{{ID: "m", RoomID: "room", Type: "text", ArchiveBody: ArchiveBody{Text: &Text{Content: "hi"}}}},
				})
			}))
			defer srv.Close()
			client, err := newHTTPSourceClient(srv.URL, "")
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			err = ch.pollHTTPLoop(ctx, &httpSession{client: client, source: "src"})
			if err == nil || ctx.Err() != nil {
				t.Fatalf("expected immediate cursor error, got %v", err)
			}
			if msgs, err := ch.rooms.readMessages("src", "room", 1); err != nil || len(msgs) != 0 {
				t.Fatalf("unexpected stored messages %v, err = %v", msgs, err)
			}
		})
	}
}

func TestHTTPChannelTriggerAndEdgeCases(t *testing.T) {
	home := t.TempDir()
	const token = "edge-token-123"
	now := time.Now().UnixMilli()

	var (
		accountPhase atomic.Int32
		polled1      atomic.Bool
		polled2      atomic.Bool
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/connect":
			p := accountPhase.Load()
			if p == 0 {
				_ = json.NewEncoder(w).Encode(httpConnectResponse{
					ID: "wechat-http", Name: "微信", Capabilities: []string{"rooms", "send"},
					Me: httpUser{ID: "u1", Name: "Fish"},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(httpConnectResponse{
				ID: "wechat-http", Name: "微信", Capabilities: []string{"rooms", "send"},
				Me: httpUser{ID: "u2", Name: "Other"},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/room":
			rid := r.URL.Query().Get("roomid")
			if rid == "dm_alice" {
				_ = json.NewEncoder(w).Encode(httpRoomResponse{ID: rid, Type: "direct", Name: "Alice"})
				return
			}
			_ = json.NewEncoder(w).Encode(httpRoomResponse{ID: rid, Type: "group", Name: "设计群"})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/messages":
			if accountPhase.Load() == 0 {
				if polled1.CompareAndSwap(false, true) {
					_ = json.NewEncoder(w).Encode(httpMessagesResponse{
						Cursor: "10",
						Messages: []Message{
							{ID: "dm1", RoomID: "dm_alice", From: "alice", Time: &now, Type: "text", ArchiveBody: ArchiveBody{Text: &Text{Content: "私聊你好"}}},
							{ID: "dm1", RoomID: "dm_alice", From: "alice", Time: &now, Type: "text", ArchiveBody: ArchiveBody{Text: &Text{Content: "私聊你好"}}},
							{ID: "gp1", RoomID: "grp_1", From: "bob", Time: &now, MentionIDs: []string{"u1"}, Type: "text", ArchiveBody: ArchiveBody{Text: &Text{Content: "@Fish 看一下"}}},
							{ID: "gp2", RoomID: "grp_1", From: "bob", Time: &now, Type: "text", ArchiveBody: ArchiveBody{Text: &Text{Content: "普通群聊"}}},
						},
					})
					return
				}
				// Trigger account switch via 503 relogin.
				accountPhase.Store(1)
				w.WriteHeader(http.StatusServiceUnavailable)
				_ = json.NewEncoder(w).Encode(map[string]string{"error": "请先登录微信", "url": "/login"})
				return
			}
			if polled2.CompareAndSwap(false, true) {
				_ = json.NewEncoder(w).Encode(httpMessagesResponse{Cursor: "20", Messages: []Message{}})
				return
			}
			select {
			case <-r.Context().Done():
			case <-time.After(100 * time.Millisecond):
				_ = json.NewEncoder(w).Encode(httpMessagesResponse{Cursor: "20", Messages: []Message{}})
			}
		}
	}))
	defer srv.Close()

	var loginHint string
	var mu sync.Mutex
	ch := NewHTTP(home, "wechat-http", nil, func() {}, func() {})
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
	if err := writeJSON(ch.httpBindingPath(), HTTPBinding{Endpoint: srv.URL, Token: token, Service: "wechat-http", AccountID: "u1", Source: ch.accountSource("u1")}); err != nil {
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
	if src, err := ch.BoundSource(); err != nil || src != ch.accountSource("u1") {
		t.Fatal("binding changed on reconnect")
	}
	// Verify 503 progress hint contains {url} placeholder for ExtensionHint.vue.
	mu.Lock()
	hint := loginHint
	mu.Unlock()
	if hint == "" || hint == "请先登录微信" {
		t.Fatalf("expected login hint with {url} placeholder, got %q", hint)
	}

	u1Source := ch.accountSource("u1")
	dmMsgs, err := ch.rooms.readMessages(u1Source, "dm_alice", 10)
	if err != nil || len(dmMsgs) != 2 || dmMsgs[0].ID != "dm1" || dmMsgs[1].ID != "dm1" {
		t.Fatalf("expected both deliveries of dm1, got %+v (err=%v)", dmMsgs, err)
	}
	if dmMsgs[0].RoomType != "direct" || !chatAddressed(dmMsgs[0], "u1") {
		t.Fatalf("expected DM message to trigger chatAddressed: %+v", dmMsgs[0])
	}
	grpMsgs, err := ch.rooms.readMessages(u1Source, "grp_1", 10)
	if err != nil || len(grpMsgs) != 2 {
		t.Fatalf("expected 2 group messages, got %d (err=%v)", len(grpMsgs), err)
	}
	if grpMsgs[0].RoomType != "group" || grpMsgs[0].MentionStatus != "parsed" || !chatAddressed(grpMsgs[0], "u1") {
		t.Fatalf("expected mentioned group message to trigger chatAddressed: %+v", grpMsgs[0])
	}
	if chatAddressed(grpMsgs[1], "u1") {
		t.Fatalf("expected non-mentioned group message NOT to trigger chatAddressed: %+v", grpMsgs[1])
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
	ch := NewHTTP(t.TempDir(), "inbox", nil, func() {}, func() {})
	client, err := newHTTPSourceClient(srv.URL, "")
	if err != nil {
		t.Fatal(err)
	}
	source := ch.accountSource("u1")
	ch.httpSession = &httpSession{client: client, source: source, info: httpConnectResponse{Capabilities: []string{"send"}}}
	ch.state.Phase = "connected"
	receipt, err := ch.sendHTTP(t.Context(), source, SendRequest{RequestID: "req-202", RoomID: "dm_alice", MsgType: "text", Text: &Text{Content: "test 202"}})
	if err != nil || receipt.Status != "unknown" {
		t.Fatalf("HTTP 202 receipt=%+v err=%v", receipt, err)
	}
}

func TestConnectRequiresAccount(t *testing.T) {
	for _, me := range []string{`null`, `{}`, `{"id":" "}`} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			io.WriteString(w, `{"id":"inbox","name":"Inbox","capabilities":[],"me":`+me+`}`)
		}))
		_, err := ConnectHTTP(t.Context(), srv.URL, "")
		srv.Close()
		if err == nil || !strings.Contains(err.Error(), "me.id") {
			t.Fatalf("me=%s err=%v", me, err)
		}
	}
}

func TestLegacyHTTPRoomSurvivesEndpointChange(t *testing.T) {
	const id, endpoint, account = "http-123", "http://old.example", "alice"
	ch := NewHTTP(t.TempDir(), id, nil, func() {}, func() {})
	if _, err := config.Load(ch.home); err != nil {
		t.Fatal(err)
	}
	if err := writeJSON(ch.credentialPath(), AccountConfig{AccountID: endpoint, Secret: "saved"}); err != nil {
		t.Fatal(err)
	}
	source := ch.accountSource(endpoint + "\x00" + account)
	if err := ch.inbox.savePresentations(source, []RoomPresentation{{RoomID: "chat", Kind: "direct", Name: "Bob"}}); err != nil {
		t.Fatal(err)
	}
	b, err := ch.HTTPBinding()
	if err != nil || b.Endpoint != endpoint || b.Token != "saved" {
		t.Fatal(b, err)
	}
	info := httpConnectResponse{ID: "inbox", Me: httpUser{ID: "bob"}}
	if ch.checkHTTPIdentity(&b, info) == nil {
		t.Fatal("accepted unrelated account")
	}
	info.Me.ID = account
	if err := ch.checkHTTPIdentity(&b, info); err != nil {
		t.Fatal(err)
	}
	b.Endpoint = "https://new.example"
	if err := ch.RegisterHTTP(config.HTTPChannel{ID: id}, HTTPHandshake{HTTPBinding: b}); err != nil {
		t.Fatal(err)
	}
	got, err := NewHTTP(ch.home, id, nil, nil, nil).BoundSource()
	if err != nil || got != source {
		t.Fatalf("source changed: %q %v", got, err)
	}
	info.ID = "other"
	if ch.checkHTTPIdentity(&b, info) == nil {
		t.Fatal("accepted different service")
	}
}
