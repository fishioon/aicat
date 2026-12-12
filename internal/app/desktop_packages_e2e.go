//go:build !nogui && e2e

package app

import (
	"context"

	"github.com/fishioon/aicat/internal/channelplugin"
	"github.com/fishioon/aicat/internal/messages"
)

func (d *Desktop) ReadRoomByID(ctx context.Context, id string) (messages.RoomSummary, error) {
	if !d.available() {
		return messages.RoomSummary{}, errNotReady
	}
	return d.app.r.extensions.ReadRoomByID(ctx, id)
}

func (d *Desktop) ChannelTasks(ctx context.Context, id string) ([]messages.Task, error) {
	if !d.available() {
		return nil, errNotReady
	}
	return d.app.r.extensions.ChannelTasks(id)
}

// The preview fixtures use a local registry with pinned package descriptors.
func (d *Desktop) InstallChannelPackage(ctx context.Context, descriptor channelplugin.Descriptor) error {
	if !d.available() {
		return errNotReady
	}
	defer d.app.notifyState()
	return d.app.r.extensions.InstallChannelPackage(ctx, descriptor)
}
