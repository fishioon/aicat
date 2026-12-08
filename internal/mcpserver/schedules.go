package mcpserver

import (
	"context"
	"github.com/fishioon/aicat/internal/scheduler"
)

func addSchedules(server *builtinTools, schedules *scheduler.Service) {
	add(server, "schedules_set", "Create or replace a Room schedule. Reuse its ID to edit or pause it. When due, the schedule triggers the Room agent.", false, false, schedules.Set)
	add(server, "schedules_list", "List schedules for a Room.", true, false, func(ctx context.Context, in scheduler.RoomInput) (listOutput[scheduler.View], error) {
		items, err := schedules.List(ctx, in)
		return listOutput[scheduler.View]{Items: items}, err
	})
	add(server, "schedules_delete", "Delete a Room schedule. Previously triggered tasks continue.", false, true, schedules.Delete)
}
