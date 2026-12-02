package messages

import (
	"regexp"
	"slices"
	"strings"

	"github.com/fishioon/aicat/internal/config"
)

func shouldTrigger(trigger config.RoomTrigger, message Message, self string) bool {
	return matchesNormalTrigger(trigger, message, self) || matchesProactiveTrigger(trigger, message)
}

func matchesNormalTrigger(trigger config.RoomTrigger, message Message, self string) bool {
	if message.Schedule != nil {
		return true
	}
	if message.Self {
		return matchesPattern(trigger.Self, message)
	}
	return (trigger.Chat.Enabled && chatAddressed(message, self)) || matchesPattern(trigger.Regex, message)
}

func matchesProactiveTrigger(trigger config.RoomTrigger, message Message) bool {
	return trigger.Proactive.Enabled && !message.Self && message.RoomType == "group"
}

func chatAddressed(message Message, self string) bool {
	switch message.RoomType {
	case "direct", "private":
		return strings.TrimSpace(message.TextContent()) != "" || message.MediaStatus == "available" || imageMediaID(message) == ""
	case "group":
		return message.MentionStatus == "parsed" && self != "" && slices.Contains(message.MentionIDs, self)
	default:
		return false
	}
}

func matchesPattern(trigger config.RoomPatternTrigger, message Message) bool {
	return trigger.Enabled && message.Type == "text" && regexp.MustCompile(trigger.Pattern).MatchString(message.TextContent())
}
