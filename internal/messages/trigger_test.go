package messages

import (
	"testing"

	"github.com/fishioon/aicat/internal/config"
)

func TestTriggerRules(t *testing.T) {
	chat := config.RoomTrigger{Chat: config.RoomChatTrigger{Enabled: true}}
	proactive := chat
	proactive.Proactive.Enabled = true
	regex := proactive
	regex.Regex = config.RoomPatternTrigger{Enabled: true, Pattern: "urgent"}

	plain := Message{MessageHeader: MessageHeader{From: "alice", MsgType: TypeText}, Content: Content{Payload: Payload{Text: &Text{Content: "hello"}}}}
	mention, urgent, self, anonymous := plain, plain, plain, plain
	mention.MentionIDs = []string{"bot"}
	urgent.Text = &Text{Content: "urgent"}
	self.From, anonymous.From = "bot", ""
	image := Message{MessageHeader: MessageHeader{From: "alice", MsgType: TypeImage}, Content: Content{Payload: Payload{Image: &Image{MediaID: "photo"}}}}
	for _, tc := range []struct {
		name    string
		trigger config.RoomTrigger
		room    string
		message Message
		want    TriggerDecision
	}{
		{"ordinary group", chat, "group", plain, Ignore},
		{"proactive group", proactive, "group", plain, Proactive},
		{"mention takes priority", proactive, "group", mention, Normal},
		{"pattern takes priority", regex, "group", urgent, Normal},
		{"own message", proactive, "group", self, Ignore},
		{"missing sender", proactive, "group", anonymous, Ignore},
		{"direct text", proactive, "direct", plain, Normal},
		{"standalone image", proactive, "direct", image, Ignore},
	} {
		if got := (messageRules{kind: tc.room, trigger: tc.trigger}).compiled().match(tc.message, "bot"); got != tc.want {
			t.Errorf("%s: got %v want %v", tc.name, got, tc.want)
		}
	}
	for _, kind := range []MessageType{TypeSystem, TypeEvent, TypeRevoke, TypeUnknown} {
		m := Message{MessageHeader: MessageHeader{From: "alice", MsgType: kind, MentionIDs: mention.MentionIDs}}
		for _, room := range []string{"group", "direct"} {
			if (messageRules{kind: room, trigger: proactive}).compiled().match(m, "bot") != Ignore {
				t.Errorf("%s should ignore %s", room, kind)
			}
		}
	}
}
