package messages

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"

	layout "github.com/fishioon/aicat/internal/home"
)

func TestMessageFormatCache(t *testing.T) {
	home := t.TempDir()
	path := layout.MessageFormat(home)
	ensure := func() os.FileInfo {
		t.Helper()
		if err := EnsureMessageFormat(home); err != nil {
			t.Fatal(err)
		}
		if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, messageFormat) {
			t.Fatalf("shared reference differs from embedded format: %v", err)
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		return info
	}
	if !os.SameFile(ensure(), ensure()) {
		t.Fatal("unchanged guide was replaced")
	}
	if err := os.WriteFile(path, bytes.Repeat([]byte{'x'}, len(messageFormat)), 0600); err != nil {
		t.Fatal(err)
	}
	ensure()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	ensure()
}

func TestMessageFormatReference(t *testing.T) {
	doc := string(messageFormat)
	for _, kind := range payloadTypes {
		if !strings.Contains(doc, "| `"+string(kind)+"` |") {
			t.Errorf("missing message type %s", kind)
		}
	}
	blocks := strings.Split(doc, "```json\n")
	if len(blocks) < 2 {
		t.Fatal("no message examples")
	}
	for _, block := range blocks[1:] {
		example, _, _ := strings.Cut(block, "\n```")
		var m Message
		if err := json.Unmarshal([]byte(example), &m); err != nil {
			t.Fatal(err)
		}
		m.MsgID, m.RoomID, m.MsgTime = "id", "room", 1
		if err := m.validateExternal(); err != nil {
			t.Errorf("invalid example %q: %v", example, err)
		}
	}
}
