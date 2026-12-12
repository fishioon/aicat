package messages

import (
	"context"
	"errors"
	"log/slog"
)

func checkRoomBinding(channel, source string, event Event) error {
	if event.Subject != "" && event.Subject != roomID(channel, source, event.Data.RoomID) {
		return errors.New("发送绑定的 Room 或账号已发生变化")
	}
	return nil
}

func (c *Channel) Deliver(ctx context.Context, source string, event Event, beforeSend func() error) (Receipt, error) {
	if err := checkRoomBinding(c.id, source, event); err != nil {
		return Receipt{}, err
	}
	m := event.Data
	if event.SpecVersion != "1.0" || event.Type != SendRequested || event.ContentType != "application/json" ||
		(event.Source != "aicat-agent://mcp" && event.Source != "aicat-ui://desktop") ||
		event.ID == "" || len(event.ID) > 256 || m.Action != "send" || m.ID != "" || m.From != "" ||
		m.Time != nil || m.Schedule != nil || m.ContextKey != "" || m.Self || m.RoomID == "" || len(m.RoomID) > 256 {
		return Receipt{}, errors.New("无效外发请求")
	}
	switch m.Type {
	case "text":
		if !validOutgoingText(m.TextContent()) {
			return Receipt{}, errors.New("无效外发请求")
		}
	case "file":
		if event.Source != "aicat-agent://mcp" || event.Subject == "" || m.TextContent() != "" {
			return Receipt{}, errors.New("无效的文件发送请求")
		}
	default:
		return Receipt{}, errors.New("不支持的外发消息类型")
	}
	room := roomID(c.id, source, m.RoomID)
	if _, err := loadRoom(c.home, room); err != nil {
		return Receipt{}, err
	}
	var receipt Receipt
	sendErr := beforeSend()
	if sendErr == nil {
		receipt, sendErr = c.send(ctx, source, event)
	}
	if sendErr != nil || receipt.Status != "sent" {
		if receipt.Status != "failed" {
			receipt.Status = "unknown"
		}
		if sendErr != nil {
			receipt.Error = sendErr.Error()
		}
	}
	receipt.ID, receipt.Source = event.ID, event.Source
	attrs := []any{"channel", c.id, "room", room, "request", event.ID, "source", event.Source, "status", receipt.Status}
	if receipt.Status == "sent" {
		slog.Info("room message sent", attrs...)
	} else {
		slog.Warn("room message not confirmed", append(attrs, "error", receipt.Error)...)
	}
	return receipt, nil
}
