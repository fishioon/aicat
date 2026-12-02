package messages

import (
	"encoding/json"
	"testing"

	"github.com/fishioon/aicat/internal/config"
)

func TestProactiveTrigger(t *testing.T) {
	chatOnly := config.RoomTrigger{Chat: config.RoomChatTrigger{Enabled: true}}
	chatAndProactive := config.RoomTrigger{
		Chat:      config.RoomChatTrigger{Enabled: true},
		Proactive: config.RoomProactiveTrigger{Enabled: true},
	}
	regexAndProactive := config.RoomTrigger{
		Chat:      config.RoomChatTrigger{Enabled: true},
		Proactive: config.RoomProactiveTrigger{Enabled: true},
		Regex:     config.RoomPatternTrigger{Enabled: true, Pattern: "urgent"},
	}

	cases := []struct {
		name      string
		trigger   config.RoomTrigger
		message   Message
		wantRun   bool
		wantProac bool
	}{
		{
			name:    "default off ignores plain group",
			trigger: chatOnly,
			message: Message{ID: "m1", RoomType: "group", Type: "text", ArchiveBody: ArchiveBody{Text: &Text{Content: "hello"}}},
		},
		{
			name:      "proactive triggers plain group as proactive",
			trigger:   chatAndProactive,
			message:   Message{ID: "m2", RoomType: "group", Type: "text", ArchiveBody: ArchiveBody{Text: &Text{Content: "hello"}}},
			wantRun:   true,
			wantProac: true,
		},
		{
			name:      "mention stays normal when proactive enabled",
			trigger:   chatAndProactive,
			message:   Message{ID: "m3", RoomType: "group", Type: "text", MentionStatus: "parsed", MentionIDs: []string{"bot"}, ArchiveBody: ArchiveBody{Text: &Text{Content: "@bot hi"}}},
			wantRun:   true,
			wantProac: false,
		},
		{
			name:      "regex match stays normal when proactive enabled",
			trigger:   regexAndProactive,
			message:   Message{ID: "m4", RoomType: "group", Type: "text", ArchiveBody: ArchiveBody{Text: &Text{Content: "urgent issue"}}},
			wantRun:   true,
			wantProac: false,
		},
		{
			name:    "self group message ignored by proactive",
			trigger: chatAndProactive,
			message: Message{ID: "m5", RoomType: "group", Self: true, Type: "text", ArchiveBody: ArchiveBody{Text: &Text{Content: "my own"}}},
		},
		{
			name:      "direct message stays normal",
			trigger:   chatAndProactive,
			message:   Message{ID: "m6", RoomType: "direct", Type: "text", ArchiveBody: ArchiveBody{Text: &Text{Content: "dm"}}},
			wantRun:   true,
			wantProac: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := shouldTrigger(tc.trigger, tc.message, "bot"); got != tc.wantRun {
				t.Fatalf("shouldTrigger() = %v, want %v", got, tc.wantRun)
			}
			if !tc.wantRun {
				return
			}
			raw := triggerPrompt([]queuedTask{{task: Task{Trigger: tc.message, Settings: config.RoomSettings{Trigger: tc.trigger}}}}, "bot")
			var payload struct {
				Messages []map[string]any `json:"trigger_messages"`
			}
			if err := json.Unmarshal([]byte(raw), &payload); err != nil {
				t.Fatalf("unmarshal prompt: %v", err)
			}
			if len(payload.Messages) != 1 {
				t.Fatalf("messages count = %d, want 1", len(payload.Messages))
			}
			gotProac, hasProac := payload.Messages[0]["proactive"].(bool)
			if tc.wantProac != (hasProac && gotProac) {
				t.Fatalf("proactive = (%v, %v), want %v", gotProac, hasProac, tc.wantProac)
			}
		})
	}
}

func TestProactiveRoomOverrides(t *testing.T) {
	defaults := config.DefaultRoomSettings()
	if defaults.Trigger.Proactive.Enabled {
		t.Fatal("default proactive trigger should be disabled")
	}
	settings := defaults
	settings.Trigger.Proactive.Enabled = true
	overrides := diffRoomOverrides(defaults, settings)
	if overrides == nil || overrides.Trigger == nil || overrides.Trigger.Proactive == nil || !*overrides.Trigger.Proactive {
		t.Fatalf("unexpected overrides: %+v", overrides)
	}
	restored := defaults
	applyRoomOverrides(&restored, *overrides)
	if !restored.Trigger.Proactive.Enabled {
		t.Fatal("applied proactive override should be enabled")
	}
}
