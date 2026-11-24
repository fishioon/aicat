package mcpserver

import (
	"github.com/fishioon/aicat/internal/scheduler"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func addSchedules(server *mcp.Server, schedules *scheduler.Service) {
	add(server, "schedules_set", "Create or replace a Room schedule. Reuse its ID to edit or pause it. When due, the schedule triggers the Room agent.", false, false, schedules.Set)
	add(server, "schedules_list", "List schedules for a Room.", true, false, schedules.List)
	add(server, "schedules_delete", "Delete a Room schedule. Previously triggered tasks continue.", false, true, schedules.Delete)
}
