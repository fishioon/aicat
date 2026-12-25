package mcpserver

import (
	"context"
	"testing"

	"github.com/fishioon/aicat/internal/messages"
)

type noticeSink struct{ room, status string }

func (s *noticeSink) SendRoomMessage(_ context.Context, room, text string) (messages.Receipt, error) {
	s.room = room
	return messages.Receipt{Status: s.status}, nil
}

func TestOnlyPrivateRoomMayPresentURL(t *testing.T) {
	sink := &noticeSink{}
	get := PrivatePresenter(sink)
	r := RoomContext{Room: "a", RoomKind: "direct", AccountID: "self", Peer: "peer"}
	for _, scope := range []authScope{
		{authorized: true, room: r},
		{authorized: true, isRoom: true, room: RoomContext{Room: "a", RoomKind: "group", AccountID: "self", Peer: "peer"}},
		{authorized: true, isRoom: true, room: RoomContext{Room: "a", RoomKind: "direct", AccountID: "self"}},
		{authorized: true, isRoom: true, room: RoomContext{Room: "a", RoomKind: "direct", AccountID: "self", Peer: "self"}},
	} {
		if get(withAuthScope(t.Context(), scope)) != nil {
			t.Fatal("invalid presenter")
		}
	}
	send := get(withAuthScope(t.Context(), authScope{authorized: true, isRoom: true, room: r}))
	if send("test") == nil {
		t.Fatal("uncertain receipt accepted")
	}
	sink.status = "sent"
	if err := send("test"); err != nil || sink.room != "a" {
		t.Fatal(err, sink.room)
	}
}
