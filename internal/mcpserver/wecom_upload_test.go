package mcpserver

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
	"testing"

	"github.com/fishioon/aicat/internal/config"
)

func testRoomHeaders(room, kind, peer string) http.Header {
	h := make(http.Header)
	h.Set("X-Aicat-Room", room)
	h.Set("X-Aicat-Room-Kind", kind)
	h.Set("X-Aicat-Channel", "wecom-local")
	h.Set("X-Aicat-Scope", "aicat-channel://wecom-local/corp1")
	if peer != "" {
		h.Set("X-Aicat-Peer", peer)
		h.Set("X-Aicat-Peer-Identity", "10001/"+peer)
	}
	return h
}

func TestWeComUploadValidationAndSandbox(t *testing.T) {
	home := t.TempDir()
	roomA := strings.Repeat("a", 64)
	roomB := strings.Repeat("b", 64)
	dirA := filepath.Join(home, "rooms", roomA)
	dirB := filepath.Join(home, "rooms", roomB)
	if err := os.MkdirAll(filepath.Join(dirA, "sub"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dirB, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dirA, "empty.mp4"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dirA, "big.mp4"), make([]byte, 2048), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dirB, "secret.mp4"), []byte("other-room"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dirB, "secret.mp4"), filepath.Join(dirA, "escape.mp4")); err != nil {
		t.Fatal(err)
	}

	u := &wecomUploader{
		home: home,
		cfg: config.WeComUpload{
			TokenURL:  "http://127.0.0.1:1/token",
			TokenEnv:  "TEST_WECOM_SVC_TOKEN",
			UploadURL: "http://127.0.0.1:1/upload",
		},
		client:   &http.Client{},
		maxBytes: 1024,
	}

	cases := []struct {
		name    string
		headers http.Header
		path    string
	}{
		{name: "group chat denied", headers: testRoomHeaders(roomA, "group", ""), path: "big.mp4"},
		{name: "missing peer denied", headers: testRoomHeaders(roomA, "direct", ""), path: "big.mp4"},
		{name: "invalid room id denied", headers: testRoomHeaders("not-a-hex-room", "direct", "u1"), path: "big.mp4"},
		{name: "parent traversal denied", headers: testRoomHeaders(roomA, "direct", "u1"), path: "../" + roomB + "/secret.mp4"},
		{name: "absolute path denied", headers: testRoomHeaders(roomA, "direct", "u1"), path: filepath.Join(dirA, "big.mp4")},
		{name: "symlink escape denied", headers: testRoomHeaders(roomA, "direct", "u1"), path: "escape.mp4"},
		{name: "empty file denied", headers: testRoomHeaders(roomA, "direct", "u1"), path: "empty.mp4"},
		{name: "oversized file denied", headers: testRoomHeaders(roomA, "direct", "u1"), path: "big.mp4"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := withRoomHeaders(context.Background(), tc.headers)
			if _, err := u.upload(ctx, WeComUploadInput{Path: tc.path}); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}
}

func TestWeComUploadSuccessAndConcurrentIsolation(t *testing.T) {
	home := t.TempDir()
	roomA := strings.Repeat("a", 64)
	roomB := strings.Repeat("b", 64)
	for _, item := range []struct {
		room    string
		content string
	}{
		{roomA, "video-payload-user-a"},
		{roomB, "video-payload-user-b"},
	} {
		dir := filepath.Join(home, "rooms", item.room)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "clip.mp4"), []byte(item.content), 0600); err != nil {
			t.Fatal(err)
		}
	}

	const serviceSecret = "svc-secret-token-xyz"
	tokenFile := filepath.Join(home, "svc-token")
	if err := os.WriteFile(tokenFile, []byte(serviceSecret+"\n"), 0600); err != nil {
		t.Fatal(err)
	}

	tokenServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+serviceSecret {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch r.Header.Get("X-Aicat-Peer") {
		case "alice":
			_ = json.NewEncoder(w).Encode(map[string]any{"status": "connected", "accessToken": "wecom-token-alice"})
		case "bob":
			_ = json.NewEncoder(w).Encode(map[string]any{"status": "connected", "accessToken": "wecom-token-bob"})
		case "unbound":
			_ = json.NewEncoder(w).Encode(map[string]any{"status": "not_bound", "bind_url": "https://tiny.yun/console/profile#wecom"})
		default:
			http.Error(w, "forbidden", http.StatusForbidden)
		}
	}))
	defer tokenServer.Close()

	var mu sync.Mutex
	seenUploads := map[string]string{}
	uploadServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		mr, err := r.MultipartReader()
		if err != nil {
			http.Error(w, "bad multipart", http.StatusBadRequest)
			return
		}
		var fileBytes []byte
		var fileName string
		var fieldType string
		for {
			part, err := mr.NextPart()
			if err == io.EOF {
				break
			}
			if err != nil {
				http.Error(w, "read part failed", http.StatusBadRequest)
				return
			}
			data, _ := io.ReadAll(part)
			switch part.FormName() {
			case "media":
				fileBytes = data
				fileName = part.FileName()
			case "type":
				fieldType = string(data)
			}
		}
		if fieldType != "file" || fileName != "clip.mp4" {
			http.Error(w, "unexpected form fields", http.StatusBadRequest)
			return
		}
		mu.Lock()
		seenUploads[auth] = string(fileBytes)
		mu.Unlock()

		var mediaID string
		switch auth {
		case "Bearer wecom-token-alice":
			mediaID = "media-alice-001"
		case "Bearer wecom-token-bob":
			mediaID = "media-bob-002"
		default:
			http.Error(w, "unknown token", http.StatusUnauthorized)
			return
		}
		inner, _ := json.Marshal(map[string]any{"result": map[string]any{"media_id": mediaID}})
		_ = json.NewEncoder(w).Encode(map[string]any{"errcode": 0, "results_json": string(inner)})
	}))
	defer uploadServer.Close()

	u := &wecomUploader{
		home: home,
		cfg: config.WeComUpload{
			TokenURL:  tokenServer.URL,
			TokenFile: tokenFile,
			UploadURL: uploadServer.URL,
		},
		client:   &http.Client{},
		maxBytes: maxWeComUploadBytes,
	}

	var wg sync.WaitGroup
	results := make([]WeComUploadOutput, 2)
	errs := make([]error, 2)
	jobs := []struct {
		idx  int
		room string
		peer string
	}{
		{0, roomA, "alice"},
		{1, roomB, "bob"},
	}
	for _, job := range jobs {
		wg.Add(1)
		go func(j struct {
			idx  int
			room string
			peer string
		}) {
			defer wg.Done()
			ctx := withRoomHeaders(context.Background(), testRoomHeaders(j.room, "direct", j.peer))
			results[j.idx], errs[j.idx] = u.upload(ctx, WeComUploadInput{Path: "clip.mp4"})
		}(job)
	}
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("job %d failed: %v", i, err)
		}
	}
	if results[0].MediaID != "media-alice-001" || results[0].FileName != "clip.mp4" || results[0].Size != int64(len("video-payload-user-a")) {
		t.Fatalf("unexpected alice result: %+v", results[0])
	}
	if results[1].MediaID != "media-bob-002" || results[1].FileName != "clip.mp4" || results[1].Size != int64(len("video-payload-user-b")) {
		t.Fatalf("unexpected bob result: %+v", results[1])
	}
	if seenUploads["Bearer wecom-token-alice"] != "video-payload-user-a" {
		t.Fatalf("alice payload mismatch: %q", seenUploads["Bearer wecom-token-alice"])
	}
	if seenUploads["Bearer wecom-token-bob"] != "video-payload-user-b" {
		t.Fatalf("bob payload mismatch: %q", seenUploads["Bearer wecom-token-bob"])
	}

	rawOut, _ := json.Marshal(results)
	for _, secret := range []string{serviceSecret, "wecom-token-alice", "wecom-token-bob"} {
		if strings.Contains(string(rawOut), secret) {
			t.Fatalf("secret leaked in output: %s", secret)
		}
	}

	unboundCtx := withRoomHeaders(context.Background(), testRoomHeaders(roomA, "direct", "unbound"))
	unboundOut, err := u.upload(unboundCtx, WeComUploadInput{Path: "clip.mp4"})
	if err != nil {
		t.Fatalf("unbound failed: %v", err)
	}
	if unboundOut.Status != "not_bound" || unboundOut.BindURL != "https://tiny.yun/console/profile#wecom" {
		t.Fatalf("unexpected unbound result: %+v", unboundOut)
	}
}
