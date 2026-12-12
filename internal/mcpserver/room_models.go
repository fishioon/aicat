package mcpserver

import (
	"context"
	"errors"

	"github.com/fishioon/aicat/internal/agent"
	"github.com/fishioon/aicat/internal/messages"
)

type SetRoomModelInput struct {
	Model string `json:"model" jsonschema:"Exact model ID returned by rooms_models_list. Ask the user to choose if their requested name matches multiple models."`
}

type SetRoomModelOutput struct {
	RoomID        string `json:"room_id"`
	Model         string `json:"model"`
	EffectiveFrom string `json:"effective_from"`
}

func addRoomModels(server *builtinTools, home string, rooms AgentRooms) {
	add(server, "rooms_models_list", "List selectable models from the message Agent execution backend. Use exact model IDs when switching; availability in this list does not guarantee a successful inference request.", true, false, func(ctx context.Context, _ struct{}) (listOutput[agent.Model], error) {
		items, err := messages.ListRoomModels(ctx, home, roomHeadersFromContext(ctx).Room)
		return listOutput[agent.Model]{Items: items}, err
	})
	add(server, "rooms_model_set", "Persist the current Room's model for subsequent independent turns, only when the user requests a switch. The current turn continues with its original model. The next turn creates a new thread if the model changed; Room message history remains available. The current Room comes from host-injected MCP headers, not tool arguments. After success, confirm via messages_send that the new model applies from the next message. Report errors without claiming success.", false, false, func(ctx context.Context, in SetRoomModelInput) (SetRoomModelOutput, error) {
		headers := roomHeadersFromContext(ctx)
		if headers.Room == "" || headers.Channel == "" || headers.Scope == "" {
			return SetRoomModelOutput{}, errors.New("current Room context is required")
		}
		identity, err := messages.RoomIdentityByID(home, headers.Room)
		if err != nil {
			return SetRoomModelOutput{}, err
		}
		if identity.Channel != headers.Channel || identity.Source != headers.Scope {
			return SetRoomModelOutput{}, errors.New("current Room context does not match its binding")
		}
		if err := rooms.SetRoomModel(ctx, identity.ID, in.Model); err != nil {
			return SetRoomModelOutput{}, err
		}
		return SetRoomModelOutput{RoomID: identity.ID, Model: in.Model, EffectiveFrom: "next_turn"}, nil
	})
}
