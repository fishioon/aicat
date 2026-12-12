package extension

import (
	"context"
	"errors"

	"github.com/fishioon/aicat/internal/messages"
	"github.com/fishioon/aicat/internal/scheduler"
)

func (h *Host) ScheduledRoomExists(_ context.Context, id string) error {
	_, err := messages.RoomIdentityByID(h.home, id)
	return err
}

func (h *Host) DeliverScheduled(ctx context.Context, id string, occurrence scheduler.Occurrence) error {
	room, err := messages.RoomIdentityByID(h.home, id)
	if err != nil {
		return err
	}
	it := h.find(room.Channel)
	if it == nil || !it.on.Load() {
		return errors.New("消息渠道未启用，跳过本次定时消息")
	}
	if it.parts.Messages == nil {
		return errors.New("消息渠道不支持定时消息")
	}
	return it.parts.Messages.ReceiveScheduled(ctx, room, occurrence)
}
