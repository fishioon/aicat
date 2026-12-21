package messages

import (
	"context"
	"testing"
	"time"

	"github.com/fishioon/aicat/internal/config"
)

func setupRelayFixture(t *testing.T) (*Channel, string, string, RoomIdentity, RoomIdentity) {
	t.Helper()
	home := t.TempDir()
	const (
		chID     = "wecom-local"
		username = "local"
		selfID   = "bot-1"
		peerID   = "user-alice"
		group    = "R:group-1"
		direct   = "S:bot-1_user-alice"
	)
	ch := New(home, config.Channel{ID: chID, Username: username}, nil, func() {}, func() {})
	ch.dispatcher = newDispatcher(context.Background(), ch, username, selfID)

	ch.state.Phase = "connected"
	ch.httpSession = &httpSession{username: username, selfID: selfID}

	now := time.Now().UTC().UnixMilli()
	if err := ch.saveRooms(username, []Room{
		{
			ID: group, RoomProfile: RoomProfile{Name: "测试群", Type: "group",
				Members: []User{{ID: selfID, Name: "助手"}, {ID: peerID, Name: "Alice"}}},
		},
		{
			ID: direct, RoomProfile: RoomProfile{Name: "Alice", Type: "direct",
				Members: []User{{ID: selfID, Name: "助手"}, {ID: peerID, Name: "Alice"}}},
		},
	}); err != nil {
		t.Fatal(err)
	}

	directMsg := Message{MessageHeader: MessageHeader{MsgID: "d-msg-1", From: peerID,
		MsgTime: now, MsgType: TypeText,
		SenderIdentity: &SenderIdentity{Authority: "corp-1", Subject: "alice"}}, RoomID: direct,
		Content: Content{Payload: Payload{Text: &Text{Content: "你好"}}},
	}
	if err := ch.receiveRoom(username, selfID, direct, []Message{directMsg}, nil); err != nil {
		t.Fatal(err)
	}

	groupSeed := Message{MessageHeader: MessageHeader{MsgID: "g-gif-1", From: "user-bob",
		MsgTime: now, MsgType: TypeEmotion}, RoomID: group,
		Content: Content{Payload: Payload{Emotion: &Emotion{MediaID: "emo-gif-1", Type: 2}}},
	}
	groupReq := Message{MessageHeader: MessageHeader{MsgID: "g-req-1", From: peerID,
		ReplyTo: "g-gif-1", MsgTime: now, MsgType: TypeText,
		SenderIdentity: &SenderIdentity{Authority: "corp-1", Subject: "alice"}}, RoomID: group,
		Content: Content{Payload: Payload{Text: &Text{Content: "@助手 帮我处理这个动图"}}},
	}
	if err := ch.receiveRoom(username, selfID, group, []Message{groupSeed, groupReq}, nil); err != nil {
		t.Fatal(err)
	}

	groupID, err := ch.rooms.resolveID(username, group)
	if err != nil {
		t.Fatal(err)
	}
	groupRoom, err := RoomIdentityByID(home, groupID)
	if err != nil {
		t.Fatal(err)
	}
	directID, err := ch.rooms.resolveID(username, direct)
	if err != nil {
		t.Fatal(err)
	}
	directRoom, err := RoomIdentityByID(home, directID)
	if err != nil {
		t.Fatal(err)
	}
	auto := true
	if err := UpdateRoomSettings(context.Background(), home, directRoom.ID, RoomPatch{RoomTemplate: config.RoomTemplate{Automatic: &auto}}); err != nil {
		t.Fatal(err)
	}
	return ch, home, username, groupRoom, directRoom
}

func TestScheduleHasNoPeer(t *testing.T) {
	schedule := Message{MessageHeader: MessageHeader{From: InternalFrom, MsgType: TypeSchedule}}
	if c := caller(schedule, "direct", "bot"); c.peer != "" || c.identity != "" {
		t.Fatal("schedule assumed a private identity", c)
	}
}

func TestRelayDirectFlow(t *testing.T) {
	ch, home, _, groupRoom, directRoom := setupRelayFixture(t)
	ctx := context.Background()

	res, err := ch.ReceiveRelay(ctx, groupRoom, RelayRequest{
		SourceMessageID: "g-req-1",
		Message:         "用户需要个人权限处理引用的动图",
	})
	if err != nil {
		t.Fatalf("ReceiveRelay failed: %v", err)
	}
	if res.Status != "relayed" || res.RelayID == "" {
		t.Fatalf("unexpected relay result: %+v", res)
	}

	rows, err := ReadRoomMessages(ctx, home, directRoom.ID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatalf("expected 2 messages in direct room, got %d", len(rows))
	}
	relayed := rows[1]
	if relayed.From != InternalFrom || relayed.MsgType != TypeRelay || relayed.Relay == nil || relayed.Text != nil {
		t.Fatalf("unexpected relayed message: %+v", relayed)
	}
	if relayed.Relay.Message.SenderIdentity == nil || relayed.Relay.Message.SenderIdentity.Authority != "corp-1" || relayed.Relay.Message.SenderIdentity.Subject != "alice" {
		t.Fatalf("expected realtime sender_identity on relay.message, got %+v", relayed.Relay.Message.SenderIdentity)
	}
	if relayed.Relay.Message.MsgID != "g-req-1" || len(relayed.Relay.Context) != 1 || relayed.Relay.Context[0].MsgID != "g-gif-1" {
		t.Fatalf("expected main message and reply_to context, got %+v", relayed.Relay)
	}

	c := caller(relayed, "direct", "bot-1")
	if c.kind != "direct" || c.peer != "user-alice" || c.identity != "corp-1/alice" {
		t.Fatalf("unexpected caller for relayed message: %+v", c)
	}

}

func TestRelayRejectsArchiveOnlySources(t *testing.T) {
	ch, home, username, group, direct := setupRelayFixture(t)
	for kind, payload := range map[MessageType]Payload{
		TypeSystem: {System: &System{}}, TypeEvent: {Event: &Event{}}, TypeRevoke: {Revoke: &Revoke{}}, TypeUnknown: {Unknown: &Unknown{MsgType: "other"}},
	} {
		m := Message{
			MessageHeader: MessageHeader{MsgID: string(kind), MsgTime: time.Now().UnixMilli(), From: "user-alice", MsgType: kind},
			RoomID:        group.Conversation, Content: Content{Payload: payload},
		}
		if err := m.validateExternal(); err != nil {
			t.Fatal(err)
		}
		if _, err := ch.rooms.appendRoom(username, group.Conversation, "bot-1", []Message{m}); err != nil {
			t.Fatal(err)
		}
		if _, err := ch.ReceiveRelay(t.Context(), group, RelayRequest{SourceMessageID: m.MsgID}); err == nil {
			t.Errorf("relayed %s", kind)
		}
	}
	if rows, err := ReadRoomMessages(t.Context(), home, direct.ID, 10); err != nil || len(rows) != 1 {
		t.Fatalf("unexpected direct history: %v, %v", rows, err)
	}
}
