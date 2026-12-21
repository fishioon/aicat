package messages

import (
	"context"
	"testing"
)

func TestRoomPreviewFollowsLatestMessage(t *testing.T) {
	home := t.TempDir()
	store := newRoomStore(home, "wecom-local")
	const source, conv = "local", "group"
	id := roomID(store.channel, source, conv)
	appendMessage := func(ms int64, kind, summary, content string) {
		t.Helper()
		msg := Message{Time: &ms, Type: kind, Summary: summary, RoomID: conv}
		if content != "" {
			msg.Text = &Text{Content: content}
		}
		if err := store.appendRoom(source, conv, []*Record{{Message: msg}}); err != nil {
			t.Fatal(err)
		}
	}
	check := func(kind, preview string) {
		t.Helper()
		room, err := ReadRoom(context.Background(), home, id)
		if err != nil {
			t.Fatal(err)
		}
		if room.LastMessageType != kind || room.LastMessage != preview {
			t.Fatalf("preview = (%q, %q), want (%q, %q)", room.LastMessageType, room.LastMessage, kind, preview)
		}
	}
	appendMessage(1, "image", "", "")
	check("image", "")
	appendMessage(2, "text", "", "上一条")
	check("text", "上一条")
	appendMessage(3, "image", "  ", "")
	appendMessage(1, "text", "", "后到的历史消息")
	check("image", "")

	// Version 1 could retain the previous text when an image had no summary.
	db, err := openRoomDB(home)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.sql.Exec(`ALTER TABLE rooms DROP COLUMN last_message_type;
		UPDATE rooms SET last_message = '上一条'; PRAGMA user_version = 1;`); err != nil {
		t.Fatal(err)
	}
	if err := initRoomSchema(db.sql, home); err != nil {
		t.Fatal(err)
	}
	check("image", "")
	appendMessage(4, "file", "报价单.pdf", "")
	check("file", "报价单.pdf")
	appendMessage(5, "image", "", "图片说明")
	check("image", "图片说明")
}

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
			Message: Message{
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
