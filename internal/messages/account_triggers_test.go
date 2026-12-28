package messages

import (
	"testing"
	"time"

	"github.com/fishioon/aicat/internal/config"
)

func TestAccountTriggerDefaults(t *testing.T) {
	_, home, account, group, direct := setupRelayFixture(t)
	ch := config.Channel{ID: group.Channel, AccountID: account, Endpoint: "http://127.0.0.1:8080"}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(config.SaveChannel(home, ch, nil))
	c := New(home, ch, nil, nil, nil)
	read := func(id string) config.RoomSettings {
		t.Helper()
		room, err := ReadRoom(t.Context(), home, id)
		must(err)
		return room.Settings
	}
	if read(group.ID).Automatic || read(direct.ID).Automatic {
		t.Fatal("new accounts must wait for explicit activation")
	}
	msg := Message{MessageHeader: MessageHeader{From: "peer", MsgType: TypeText, MsgTime: time.Now().UnixMilli()}, Content: Content{Payload: Payload{Text: &Text{Content: "next task"}}}}
	c.dispatcher = newDispatcher(t.Context(), c, account)
	session := &httpSession{selfID: account}
	msg.RoomID = direct.Conversation
	checkTrigger := func(want bool) {
		t.Helper()
		must(c.receiveMessages(t.Context(), session, []Message{msg}))
		if got := c.dispatcher.queues[direct.ID] != nil; got != want {
			t.Fatalf("trigger for %q = %t, want %t", msg.TextContent(), got, want)
		}
		clear(c.dispatcher.queues)
	}
	checkTrigger(false)
	must(c.UpdateRoomDefaults(t.Context(), "direct", RoomPatch{RoomTemplate: config.RoomTemplate{Automatic: new(true)}}))
	checkTrigger(true)
	must(config.SaveChannel(home, ch, nil))
	if read(group.ID).Automatic || !read(direct.ID).Automatic {
		t.Fatal("private opt-in must survive account edits without enabling groups")
	}
	regex := func(enabled bool, pattern string) RoomPatch {
		return RoomPatch{RoomTemplate: config.RoomTemplate{Trigger: &config.RoomTriggerTemplate{Regex: &config.RoomPatternTrigger{Enabled: enabled, Pattern: pattern}}}}
	}
	chat := func(enabled bool) RoomPatch {
		return RoomPatch{RoomTemplate: config.RoomTemplate{Trigger: &config.RoomTriggerTemplate{Chat: &config.RoomChatTrigger{Enabled: enabled}}}}
	}
	if c.UpdateRoomDefaults(t.Context(), "group", regex(true, "[")) == nil || c.UpdateRoomDefaults(t.Context(), "other", chat(false)) == nil {
		t.Fatal("invalid account rules accepted")
	}
	must(c.UpdateRoomDefaults(t.Context(), "direct", chat(false)))
	must(c.UpdateRoomDefaults(t.Context(), "direct", regex(true, "^order")))
	must(UpdateRoomSettings(t.Context(), home, direct.ID, regex(true, "^local"), nil))
	must(c.UpdateRoomDefaults(t.Context(), "direct", regex(false, "^later")))
	must(c.UpdateRoomDefaults(t.Context(), "direct", chat(true)))
	must(c.UpdateRoomDefaults(t.Context(), "group", RoomPatch{RoomTemplate: config.RoomTemplate{Automatic: new(true)}}))
	must(config.SaveChannel(home, ch, nil))
	rooms, err := ListRooms(t.Context(), home)
	must(err)
	if len(rooms) != 2 {
		t.Fatal(rooms)
	}
	for _, r := range rooms {
		s := read(r.ID)
		if !s.Automatic || s.Trigger != r.Settings.Trigger || !s.Trigger.Chat.Enabled || s.Trigger.Regex.Enabled {
			t.Fatal(s)
		}
		if (r.ID == group.ID && s.Trigger.Regex.Pattern != "") || (r.ID == direct.ID && s.Trigger.Regex.Pattern != "^local") {
			t.Fatal(s.Trigger)
		}
	}
	must(UpdateRoomSettings(t.Context(), home, direct.ID, regex(false, "^later"), nil))
	must(c.UpdateRoomDefaults(t.Context(), "direct", regex(true, "^next")))
	must(c.UpdateRoomDefaults(t.Context(), "direct", chat(false)))
	checkTrigger(true)
	msg.Text.Content = "local"
	checkTrigger(false)
	must(c.UpdateRoomDefaults(t.Context(), "direct", regex(false, "^next")))
	must(UpdateRoomSettings(t.Context(), home, direct.ID, regex(true, "^next"), nil))
	must(c.UpdateRoomDefaults(t.Context(), "direct", regex(false, "")))
	checkTrigger(false)
	if read(direct.ID).Trigger.Regex.Enabled {
		t.Fatal("empty inherited pattern must never trigger")
	}
	must(c.UpdateRoomDefaults(t.Context(), "direct", regex(false, "^valid")))
	msg.Text.Content = "valid"
	checkTrigger(true)
	if !read(direct.ID).Trigger.Regex.Enabled {
		t.Fatal("Room override lost")
	}
}

func TestAccountPromptAndContext(t *testing.T) {
	_, home, account, group, direct := setupRelayFixture(t)
	ch := config.Channel{ID: group.Channel, AccountID: account, Endpoint: "http://127.0.0.1:8080"}
	c := New(home, ch, nil, nil, nil)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	check := func(id, prompt, key string) {
		t.Helper()
		r, err := ReadRoom(t.Context(), home, id)
		must(err)
		if r.Settings.Prompt != prompt || r.Settings.Context["key"] != key {
			t.Fatal(r.Settings)
		}
	}
	patch := func(prompt, key string) RoomPatch {
		return RoomPatch{RoomTemplate: config.RoomTemplate{Prompt: &prompt, Context: map[string]string{"key": key}}}
	}
	must(config.SaveChannel(home, ch, nil))
	must(c.UpdateRoomDefaults(t.Context(), "direct", patch("one", "A")))
	must(config.SaveChannel(home, ch, nil))
	check(direct.ID, "one", "A")
	check(group.ID, "", "")
	must(UpdateRoomSettings(t.Context(), home, direct.ID, RoomPatch{RoomTemplate: config.RoomTemplate{Prompt: new("local")}}, nil))
	must(c.UpdateRoomDefaults(t.Context(), "direct", patch("two", "B")))
	check(direct.ID, "local", "B")
	must(UpdateRoomSettings(t.Context(), home, direct.ID, RoomPatch{RoomTemplate: config.RoomTemplate{Prompt: new("two"), Context: map[string]string{}}}, nil))
	must(c.UpdateRoomDefaults(t.Context(), "direct", patch("three", "C")))
	check(direct.ID, "three", "")
	if c.UpdateRoomDefaults(t.Context(), "direct", patch("bad\x00prompt", "bad")) == nil {
		t.Fatal("invalid prompt persisted")
	}
	check(direct.ID, "three", "")
}
