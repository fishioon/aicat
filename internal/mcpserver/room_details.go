package mcpserver

import (
	"context"

	"github.com/fishioon/aicat/internal/messages"
)

type RoomGetInput struct {
	RoomID string `json:"room_id" jsonschema:"Stable aicat Room ID from rooms_list, or roomid from the current thread instructions."`
}

type RoomDetails struct {
	ID      string                                 `json:"id"`
	Name    string                                 `json:"name"`
	Channel string                                 `json:"channel"`
	Kind    string                                 `json:"kind"`
	Avatar  string                                 `json:"avatar" jsonschema:"Room avatar URL; empty when unavailable."`
	Members map[string]messages.PersonPresentation `json:"members" jsonschema:"Known member profiles keyed by channel sender ID, matching from in Room messages. Profiles contain name, optional username, and avatar URL. An absent member has no cached profile; an empty avatar means no known avatar. This is not necessarily the complete membership list and does not grant account authorization."`
}

func addRoomDetails(server *builtinTools, home string) {
	add(server, "rooms_get", "Read a Room's basic details and known member profiles, including names and avatar URLs. Use a message's from ID to find its sender in members. Look up unknown Room IDs with rooms_list.", true, false, func(ctx context.Context, in RoomGetInput) (RoomDetails, error) {
		room, err := messages.ReadRoom(ctx, home, in.RoomID)
		if err != nil {
			return RoomDetails{}, err
		}
		members := room.Presentation.Members
		if members == nil {
			members = map[string]messages.PersonPresentation{}
		}
		return RoomDetails{
			ID: room.ID, Name: room.DisplayName, Channel: room.Channel,
			Kind: room.Presentation.Kind, Avatar: room.Presentation.Avatar, Members: members,
		}, nil
	})
}
