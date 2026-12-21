package messages

import (
	"context"
	"testing"
)

func TestRoomPreviewFollowsLatestMessage(t *testing.T) {
	home := t.TempDir()
	store := newRoomStore(home, "wecom-local")
	const source, conv = "local", "group"
	var id string
	appendMessage := func(msg Message) {
		t.Helper()
		msg.RoomID = conv
		var err error
		if id, err = store.appendRoom(source, conv, "self", []Message{msg}); err != nil {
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
	appendMessage(Message{MessageHeader: MessageHeader{MsgID: "m1", MsgTime: 1, MsgType: TypeImage}, Content: Content{Payload: Payload{Image: &Image{MediaID: "img1"}}}})
	check("image", "")
	appendMessage(Message{MessageHeader: MessageHeader{MsgID: "m2", MsgTime: 2, MsgType: TypeText}, Content: Content{Payload: Payload{Text: &Text{Content: "上一条"}}}})
	check("text", "上一条")
	appendMessage(Message{MessageHeader: MessageHeader{MsgID: "m3", MsgTime: 3, MsgType: TypeImage}, Content: Content{Payload: Payload{Image: &Image{MediaID: "img2"}}}})
	appendMessage(Message{MessageHeader: MessageHeader{MsgID: "m4", MsgTime: 1, MsgType: TypeText}, Content: Content{Payload: Payload{Text: &Text{Content: "后到的历史消息"}}}})
	check("image", "")

	appendMessage(Message{MessageHeader: MessageHeader{MsgID: "m5", MsgTime: 4, MsgType: TypeFile}, Content: Content{Payload: Payload{File: &File{Filename: "报价单.pdf"}}}})
	check("file", "报价单.pdf")
	appendMessage(Message{MessageHeader: MessageHeader{MsgID: "m6", MsgTime: 5, MsgType: TypeLink}, Content: Content{Payload: Payload{Link: &Link{Title: "设计稿", LinkURL: "https://example.com"}}}})
	check("link", "设计稿 https://example.com")
}

func TestReadRoomMessages(t *testing.T) {
	home := t.TempDir()
	store := newRoomStore(home, "wecom-local")
	source := "aicat-channel://wecom-local/test"
	conv := "R:100"
	id, err := store.ensureID(source, conv)
	if err != nil {
		t.Fatal(err)
	}
	db, err := openRoomDB(home)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.recordMessages(id, store.channel, source, conv, "self", "2026-12-03T10:00:00Z", nil, 0); err != nil {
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
		_, err := store.appendRoom(source, conv, "self", []Message{{MessageHeader: MessageHeader{MsgID: item.id,
			From: item.from,

			MsgTime: ts,
			MsgType: TypeText,

			SenderIdentity: &SenderIdentity{
				Authority: "wecom.verified",
				Subject:   item.from,
			}}, RoomID: conv,

			Content: Content{Payload: Payload{Text: &Text{Content: item.text}}},
		}})
		if err != nil {
			t.Fatalf("append %s: %v", item.id, err)
		}
	}
	rows, err := ReadRoomMessages(context.Background(), home, id, 2)
	if err != nil {
		t.Fatalf("read room messages: %v", err)
	}
	if len(rows) != 2 || rows[0].MsgID != "m2" || rows[1].MsgID != "m3" {
		t.Fatalf("got %+v, want m2, m3", rows)
	}
	if rows[1].SenderIdentity == nil || rows[1].SenderIdentity.Subject != "u3" {
		t.Fatalf("missing sender identity: %+v", rows[1].SenderIdentity)
	}
}
