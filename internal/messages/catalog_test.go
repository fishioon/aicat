package messages

import (
	"context"
	"testing"
)

func TestReadRoomMessages(t *testing.T) {
	home := t.TempDir()
	store := newRoomStore(home, "wecom-local")
	source := "aicat-channel://wecom-local/test"
	conv := "R:100"
	id := roomID("wecom-local", source, conv)
	db, err := openRoomDB(home)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.recordMessages(store.channel, source, conv, "2026-12-03T10:00:00Z", nil, 0); err != nil {
		t.Fatalf("register room: %v", err)
	}
	empty, err := ReadRoomMessages(context.Background(), home, id, 50)
	if err != nil {
		t.Fatalf("read empty messages: %v", err)
	}
	if len(empty) != 0 {
		t.Fatalf("got %d messages, want 0", len(empty))
	}
	ts := int64(1796285902000)
	for _, item := range []struct {
		id   string
		from string
		text string
	}{
		{"m1", "u1", "first"},
		{"m2", "u2", "second"},
		{"m3", "u3", "third"},
	} {
		err := store.appendRoom(source, conv, []*Record{{
			ID:         item.id,
			RecordedAt: "2026-12-03T10:00:00Z",
			Event: Event{
				SpecVersion: "1.0",
				ID:          item.id,
				Source:      source,
				Type:        Received,
				ContentType: "application/json",
				Data: Message{
					ID:     item.id,
					Action: "send",
					From:   item.from,
					RoomID: conv,
					Time:   &ts,
					Type:   "text",
					ArchiveBody: ArchiveBody{
						Text: &Text{Content: item.text},
					},
					SenderIdentity: &SenderIdentity{
						Authority: "wecom.verified",
						Subject:   item.from,
					},
				},
			},
		}})
		if err != nil {
			t.Fatalf("append %s: %v", item.id, err)
		}
	}
	rows, err := ReadRoomMessages(context.Background(), home, id, 2)
	if err != nil {
		t.Fatalf("read room messages: %v", err)
	}
	if len(rows) != 2 || rows[0].ID != "m2" || rows[1].ID != "m3" {
		t.Fatalf("got %+v, want m2, m3", rows)
	}
	if rows[1].SenderIdentity == nil || rows[1].SenderIdentity.Subject != "u3" {
		t.Fatalf("missing sender identity: %+v", rows[1].SenderIdentity)
	}
}
