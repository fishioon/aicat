//go:build !nogui

package app

import (
	"context"
	"errors"

	"github.com/fishioon/aicat/internal/agent"
	"github.com/fishioon/aicat/internal/config"
	"github.com/fishioon/aicat/internal/messages"
	"github.com/fishioon/aicat/internal/scheduler"
)

func (d *Desktop) ListRoomModels(ctx context.Context, id string) ([]agent.Model, error) {
	if !d.app.ready.Load() || d.app.quitting.Load() {
		return nil, errors.New("应用尚未就绪或正在退出")
	}
	return messages.ListRoomModels(ctx, d.app.r.home, id)
}

func (d *Desktop) ListRoomAgents(ctx context.Context) ([]config.MessageAgent, error) {
	if !d.app.ready.Load() || d.app.quitting.Load() {
		return nil, errors.New("应用尚未就绪或正在退出")
	}
	cfg, err := config.Load(d.app.r.home)
	if err != nil {
		return nil, err
	}
	return cfg.MessageExecution.Agents(), nil
}

func (d *Desktop) ListRooms(ctx context.Context) ([]messages.RoomSummary, error) {
	if !d.app.ready.Load() || d.app.quitting.Load() {
		return nil, errors.New("应用尚未就绪或正在退出")
	}
	return d.app.r.extensions.ListRooms(ctx)
}

func (d *Desktop) ReadRoomByID(ctx context.Context, id string) (messages.RoomSummary, error) {
	if !d.app.ready.Load() || d.app.quitting.Load() {
		return messages.RoomSummary{}, errors.New("应用尚未就绪或正在退出")
	}
	return d.app.r.extensions.ReadRoomByID(ctx, id)
}

func (d *Desktop) ListRoomMessages(ctx context.Context, id string, limit int) ([]messages.Message, error) {
	if !d.app.ready.Load() || d.app.quitting.Load() {
		return nil, errors.New("应用尚未就绪或正在退出")
	}
	return messages.ReadRoomMessages(ctx, d.app.r.home, id, limit)
}

func (d *Desktop) UpdateRoomSettings(ctx context.Context, id string, settings config.RoomSettings) error {
	if !d.app.ready.Load() || d.app.quitting.Load() {
		return errors.New("应用尚未就绪或正在退出")
	}
	if err := messages.UpdateRoomSettings(ctx, d.app.r.home, id, settings); err != nil {
		return err
	}
	d.app.notifyState()
	return nil
}

func (d *Desktop) ListSchedules(ctx context.Context) ([]scheduler.View, error) {
	if !d.app.ready.Load() || d.app.quitting.Load() {
		return nil, errors.New("应用尚未就绪或正在退出")
	}
	return d.app.r.schedules.ListAll(ctx)
}

func (d *Desktop) SetScheduleEnabled(ctx context.Context, roomID, id string, enabled bool) (scheduler.View, error) {
	if !d.app.ready.Load() || d.app.quitting.Load() {
		return scheduler.View{}, errors.New("应用尚未就绪或正在退出")
	}
	return d.app.r.schedules.SetEnabled(ctx, roomID, id, enabled)
}

func (d *Desktop) DeleteSchedule(ctx context.Context, roomID, id string) error {
	if !d.app.ready.Load() || d.app.quitting.Load() {
		return errors.New("应用尚未就绪或正在退出")
	}
	_, err := d.app.r.schedules.Delete(ctx, scheduler.DeleteInput{RoomID: roomID, ID: id})
	return err
}
