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
	if err := store.register(source, conv, "2026-12-03T10:00:00Z"); err != nil {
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

func TestBatchIngressDeduplicates(t *testing.T) {
	home := t.TempDir()
	store := newRoomStore(home, "wechat-linux")
	inbox := &Inbox{rooms: store}
	source := "aicat-channel://wechat-linux/test"
	conv := "50385201146@chatroom"
	ts := int64(1796313531000)
	makeEvent := func(id, text string) Event {
		return Event{
			SpecVersion: "1.0",
			ID:          id,
			Source:      source,
			Type:        Received,
			ContentType: "application/json",
			Data: Message{
				ID:     id,
				Action: "send",
				From:   "wxid_1",
				RoomID: conv,
				Time:   &ts,
				Type:   "text",
				ArchiveBody: ArchiveBody{
					Text: &Text{Content: text},
				},
			},
		}
	}
	first, err := inbox.receiveAndDispatch(source, "", []Event{
		makeEvent("m1", "a"),
		makeEvent("m1", "a"),
		makeEvent("m2", "b"),
	}, nil, "batch-1")
	if err != nil {
		t.Fatalf("first batch: %v", err)
	}
	if first[1].Status != "duplicate" {
		t.Fatalf("in-batch duplicate status = %q, want duplicate", first[1].Status)
	}
	second, err := inbox.receiveAndDispatch(source, "", []Event{
		makeEvent("m1", "a"),
		makeEvent("m2", "b"),
		makeEvent("m3", "c"),
	}, nil, "batch-2")
	if err != nil {
		t.Fatalf("second batch: %v", err)
	}
	if second[0].Status != "duplicate" || second[1].Status != "duplicate" || second[2].Status == "duplicate" {
		t.Fatalf("unexpected second batch statuses: %q, %q, %q", second[0].Status, second[1].Status, second[2].Status)
	}
	rows, err := inbox.Read(source, conv, 50)
	if err != nil {
		t.Fatalf("read messages: %v", err)
	}
	if len(rows) != 3 || rows[0].ID != "m1" || rows[1].ID != "m2" || rows[2].ID != "m3" {
		t.Fatalf("got %d rows %+v, want m1, m2, m3", len(rows), rows)
	}
}
