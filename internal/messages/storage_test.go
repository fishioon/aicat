package messages

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestRoomLogFailedCommit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "messages.log")
	const prior = "{\"msgid\":\"first\"}\n"
	if err := os.WriteFile(path, []byte(prior+"incomplete"), 0600); err != nil {
		t.Fatal(err)
	}
	failed := errors.New("failed commit")
	batch := []Message{{MessageHeader: MessageHeader{MsgID: "retry"}}}
	if err := appendJSONL(path, batch, func(int64) error { return failed }); !errors.Is(err, failed) {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != prior {
		t.Fatalf("log after rollback %q %v", data, err)
	}
	var size int64
	if err := appendJSONL(path, batch, func(n int64) error { size = n; return nil }); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(path); err != nil || int64(len(data)) != size || size <= int64(len(prior)) {
		t.Fatalf("retry %q %d %v", data, size, err)
	}
}

func TestRoomMediaCache(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	const dir = "attachments/cache"
	if _, err = storeRoomMedia(root, dir, "../file", nil); !errors.Is(err, ErrInvalidAttachment) {
		t.Fatal(err)
	}
	saved, err := storeRoomMedia(root, dir, "pic.png", []byte("data"))
	if err != nil {
		t.Fatal(err)
	}
	if got, err := cachedRoomMedia(root, dir, 4); err != nil || got != saved {
		t.Fatalf("cache hit: %v %v", got, err)
	}
	if _, err = cachedRoomMedia(root, dir, 3); !errors.Is(err, ErrInvalidAttachment) {
		t.Fatal(err)
	}
	if err = root.WriteFile(dir+"/extra", nil, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = cachedRoomMedia(root, dir, 4); !errors.Is(err, ErrInvalidAttachment) {
		t.Fatal(err)
	}
	if err = root.Remove(dir + "/extra"); err != nil {
		t.Fatal(err)
	}
	if err = root.Symlink("cache", "attachments/link"); err != nil {
		t.Fatal(err)
	}
	if _, err = cachedRoomMedia(root, "attachments/link", 4); !errors.Is(err, ErrInvalidAttachment) {
		t.Fatal(err)
	}
}
