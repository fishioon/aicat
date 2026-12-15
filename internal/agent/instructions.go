package agent

import (
	_ "embed"
	"encoding/json"
	"path/filepath"
	"strings"
)

//go:embed room.md
var roomInstructions string

//go:embed proactive.md
var proactiveInstructions string

func (room RoomSession) instructions() string {
	text := "roomid: " + filepath.Base(room.Workspace) + "\n" + strings.TrimSuffix(roomInstructions, "\n")
	if room.Trigger.Proactive.Enabled {
		text += "\n" + strings.TrimSuffix(proactiveInstructions, "\n")
	}
	if room.Prompt != "" {
		text += "\nRoom prompt:\n" + room.Prompt
	}
	return text
}

func (room RoomSession) contextInput() string {
	values := room.Context
	if values == nil {
		values = map[string]string{}
	}
	raw, _ := json.Marshal(struct {
		Context map[string]string `json:"room_context"`
	}{Context: values})
	return string(raw)
}
