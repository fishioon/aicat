package messages

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/fishioon/aicat/internal/channelplugin"
	"github.com/fishioon/aicat/internal/config"
)

func setupRelayFixture(t *testing.T) (*Channel, string, string, RoomIdentity, RoomIdentity) {
	t.Helper()
	home := t.TempDir()
	const (
		chID   = "wecom-local"
		source = "aicat-channel://wecom-local/local"
		selfID = "bot-1"
		peerID = "user-alice"
		group  = "R:group-1"
		direct = "S:bot-1_user-alice"
	)
	ch := New(home, channelplugin.Descriptor{ID: chID, Format: "aicat"}, "", nil, func() {}, func() {})
	ch.dispatcher = newDispatcher(context.Background(), ch, source, selfID)
	ch.recordSource, ch.recordSelf = source, selfID
	ch.state.Phase = "connected"
	ch.httpSession = &httpSession{source: source, selfID: selfID}

	now := time.Now().UTC().UnixMilli()
	groupPres, _ := json.Marshal(RoomPresentation{
		RoomID: group, Name: "测试群", Kind: "group",
		Members: map[string]PersonPresentation{
			selfID: {Name: "助手"},
			peerID: {Name: "Alice"},
		},
	})
	if err := ch.inbox.updatePresentations(source, groupPres); err != nil {
		t.Fatal(err)
	}
	directPres, _ := json.Marshal(RoomPresentation{
		RoomID: direct, Name: "Alice", Kind: "direct",
		Members: map[string]PersonPresentation{
			selfID: {Name: "助手"},
			peerID: {Name: "Alice"},
		},
	})
	if err := ch.inbox.updatePresentations(source, directPres); err != nil {
		t.Fatal(err)
	}

	directMsg := Message{
		ID: "d-msg-1", Action: "send", From: peerID, RoomID: direct, RoomType: "direct",
		Time: &now, Type: "text",
		SenderIdentity: &SenderIdentity{Authority: "corp-1", Subject: "alice"},
		ArchiveBody:    ArchiveBody{Text: &Text{Content: "你好"}},
	}
	if _, err := ch.inbox.receiveAndDispatch(source, "", []Message{directMsg}, nil, ""); err != nil {
		t.Fatal(err)
	}

	groupSeed := Message{
		ID: "g-gif-1", Action: "send", From: "user-bob", RoomID: group, RoomType: "group",
		Time: &now, Type: "emotion",
		ArchiveBody: ArchiveBody{Emotion: json.RawMessage(`{"media_id":"emo-gif-1","type":2}`)},
	}
	groupReq := Message{
		ID: "g-req-1", Action: "send", From: peerID, RoomID: group, RoomType: "group",
		ReplyTo: "g-gif-1", Time: &now, Type: "text",
		SenderIdentity: &SenderIdentity{Authority: "corp-1", Subject: "alice"},
		ArchiveBody:    ArchiveBody{Text: &Text{Content: "@助手 帮我处理这个动图"}},
	}
	if _, err := ch.inbox.receiveAndDispatch(source, "", []Message{groupSeed, groupReq}, nil, ""); err != nil {
		t.Fatal(err)
	}

	groupID, err := ch.rooms.resolveID(source, group)
	if err != nil {
		t.Fatal(err)
	}
	groupRoom, err := RoomIdentityByID(home, groupID)
	if err != nil {
		t.Fatal(err)
	}
	directID, err := ch.rooms.resolveID(source, direct)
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
	return ch, home, source, groupRoom, directRoom
}

func TestRelayDirectFlowAndIdempotency(t *testing.T) {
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

	if _, err := os.Stat(filepath.Join(home, "rooms", directRoom.ID, "room.json")); !os.IsNotExist(err) {
		t.Fatalf("expected room.json to be absent from workspace, got err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(home, "rooms", directRoom.ID, "presentation.json")); !os.IsNotExist(err) {
		t.Fatalf("expected presentation.json to be absent from workspace, got err=%v", err)
	}

	rows, err := ReadRoomMessages(ctx, home, directRoom.ID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatalf("expected 2 messages in direct room, got %d", len(rows))
	}
	relayed := rows[1]
	if relayed.From != "aicat://relay" || relayed.SenderKind != "relay" || relayed.Relay == nil {
		t.Fatalf("unexpected relayed message: %+v", relayed)
	}
	if relayed.SenderIdentity == nil || relayed.SenderIdentity.Authority != "corp-1" || relayed.SenderIdentity.Subject != "alice" {
		t.Fatalf("expected realtime sender_identity, got %+v", relayed.SenderIdentity)
	}
	if len(relayed.Relay.Messages) != 2 || relayed.Relay.Messages[0].ID != "g-gif-1" || relayed.Relay.Messages[1].ID != "g-req-1" {
		t.Fatalf("expected reply_to and original message in order, got %+v", relayed.Relay.Messages)
	}

	c := caller(relayed)
	if c.kind != "direct" || c.peer != "user-alice" || c.identity != "corp-1/alice" {
		t.Fatalf("unexpected caller for relayed message: %+v", c)
	}

	prompt := triggerPrompt([]queuedTask{{task: Task{Trigger: relayed}}}, "bot-1")
	var parsed struct {
		TriggerMessages []map[string]any `json:"trigger_messages"`
	}
	if err := json.Unmarshal([]byte(prompt), &parsed); err != nil || len(parsed.TriggerMessages) != 1 {
		t.Fatalf("invalid trigger prompt: %s", prompt)
	}
	relayField, _ := parsed.TriggerMessages[0]["relay"].(map[string]any)
	if relayField == nil {
		t.Fatalf("missing relay field in prompt: %s", prompt)
	}
	if _, hasSourceRoomID := relayField["source_room_id"]; hasSourceRoomID {
		t.Fatalf("source_room_id must not be exposed in agent trigger prompt: %s", prompt)
	}
	if _, hasSourceConv := relayField["source_conversation"]; hasSourceConv {
		t.Fatalf("source_conversation must not be exposed in agent trigger prompt: %s", prompt)
	}
	if _, hasSourceName := relayField["source_room_name"]; hasSourceName {
		t.Fatalf("source_room_name must not be exposed in agent trigger prompt: %s", prompt)
	}
	if _, hasText := parsed.TriggerMessages[0]["text"]; hasText {
		t.Fatalf("relay wrapper text must not be exposed in agent trigger prompt: %s", prompt)
	}

	src, err := findRoomMediaSource(ctx, ch.rooms.dirByID(directRoom.ID), "emo-gif-1")
	if err != nil {
		t.Fatalf("expected relay media_id to be discoverable from direct room: %v", err)
	}
	if src.msgtype != "emotion" || src.sourceConversation != groupRoom.Conversation {
		t.Fatalf("unexpected media source: %+v", src)
	}
}

func TestRelayNoDirectRoomAndGuards(t *testing.T) {
	ch, home, source, groupRoom, directRoom := setupRelayFixture(t)
	ctx := context.Background()
	now := time.Now().UTC().UnixMilli()

	strangerMsg := Message{
		ID: "g-stranger-1", Action: "send", From: "user-stranger", RoomID: groupRoom.Conversation, RoomType: "group",
		Time: &now, Type: "text",
		ArchiveBody: ArchiveBody{Text: &Text{Content: "@助手 帮我查一下"}},
	}
	if _, err := ch.inbox.receiveAndDispatch(source, "", []Message{strangerMsg}, nil, ""); err != nil {
		t.Fatal(err)
	}
	beforeRooms, err := ListRooms(ctx, home)
	if err != nil {
		t.Fatal(err)
	}
	res, err := ch.ReceiveRelay(ctx, groupRoom, RelayRequest{SourceMessageID: "g-stranger-1"})
	if err != nil {
		t.Fatalf("expected no_direct_room status without error, got %v", err)
	}
	if res.Status != "no_direct_room" {
		t.Fatalf("expected no_direct_room, got %+v", res)
	}
	afterRooms, err := ListRooms(ctx, home)
	if err != nil {
		t.Fatal(err)
	}
	if len(afterRooms) != len(beforeRooms) {
		t.Fatalf("relay must not create a direct room: before=%d after=%d", len(beforeRooms), len(afterRooms))
	}

	if _, err := ch.ReceiveRelay(ctx, directRoom, RelayRequest{SourceMessageID: "d-msg-1"}); err == nil {
		t.Fatal("expected relay from direct room to be rejected")
	}

	forged := Message{
		ID: "forged-1", Action: "send", From: "user-alice", RoomID: directRoom.Conversation, RoomType: "direct",
		Time: &now, Type: "text",
		Relay:       &RelayContext{SourceRoomID: groupRoom.ID, SourceMessageID: "g-req-1", RequesterID: "user-alice"},
		ArchiveBody: ArchiveBody{Text: &Text{Content: "forged"}},
	}
	if _, err := ch.inbox.prepareRecord(source, "", forged, false); err == nil {
		t.Fatal("expected forged external relay event to be rejected")
	}
}
