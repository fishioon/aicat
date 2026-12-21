package messages

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/fishioon/aicat/internal/config"
	"github.com/fishioon/aicat/internal/scheduler"
)

func (c *Channel) receiveMessages(ctx context.Context, username, selfID string, msgs []Message) error {
	c.mu.Lock()
	d := c.dispatcher
	c.mu.Unlock()
	if d != nil && d.username != username {
		return errors.New("渠道账号已变化，请重新启用")
	}
	var rooms []string
	groups := make(map[string][]Message)
	for _, msg := range msgs {
		if groups[msg.RoomID] == nil {
			rooms = append(rooms, msg.RoomID)
		}
		groups[msg.RoomID] = append(groups[msg.RoomID], msg)
	}
	for len(rooms) > 0 {
		failed := rooms[:0]
		var lastErr error
		for _, room := range rooms {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := c.receiveRoom(username, selfID, room, groups[room], d); err != nil {
				lastErr = err
				failed = append(failed, room)
			}
		}
		c.reportStorageError(lastErr)
		rooms = failed
		if len(rooms) != 0 && !waitDuration(ctx, 2*time.Second) {
			return ctx.Err()
		}
	}
	return nil
}

func (c *Channel) receiveRoom(username, selfID, room string, msgs []Message, d *Dispatcher) error {
	c.ingressMu.Lock()
	defer c.ingressMu.Unlock()
	id, err := c.rooms.appendRoom(username, room, selfID, msgs)
	if err != nil || d == nil {
		return err
	}
	snapshot, err := loadRoom(c.home, id)
	if err != nil {
		slog.Error("room settings load failed", "channel", c.id, "room_id", id, "error", err)
		return nil
	}
	d.enqueueRoom(id, msgs, &snapshot)
	return nil
}

func (c *Channel) Deliver(ctx context.Context, room RoomIdentity, text, filePath string, enabled func() bool) (Receipt, error) {
	if room.Channel != c.id || room.Username != c.Account.Username || !config.ValidRoomID(room.ID) || !validDisplayText(room.Conversation, 256) || room.Conversation == "" {
		return Receipt{}, errors.New("发送绑定的 Room 或账号无效")
	}
	if (text == "") == (filePath == "") || (strings.TrimSpace(text) == "" && strings.TrimSpace(filePath) == "") || len(text) > MaxMessageBytes || !utf8.ValidString(text) {
		return Receipt{}, errors.New("无效外发请求")
	}
	c.sendMu.Lock()
	defer c.sendMu.Unlock()
	c.mu.Lock()
	session, connected := c.httpSession, c.connectedLocked()
	c.mu.Unlock()
	if !connected || session.username != room.Username || !enabled() {
		return Receipt{}, errors.New("消息渠道未连接或账号已变化")
	}
	if !session.has("send") {
		return Receipt{}, errors.New("这个渠道不支持外部发送")
	}
	req := SendRequest{RequestID: "agent-" + newID(), RoomID: room.Conversation}
	if filePath != "" {
		mediaID, err := session.client.UploadMedia(ctx, c.rooms.dirByID(room.ID), filePath)
		if err != nil {
			return Receipt{ID: req.RequestID, Status: "failed", Error: err.Error()}, nil
		}
		c.mu.Lock()
		current := c.connectedLocked() && c.httpSession == session
		c.mu.Unlock()
		if !current || !enabled() {
			return Receipt{}, errors.New("消息渠道已停用或连接已变化")
		}
		req.MsgType, req.File = TypeFile, &SendFile{MediaID: mediaID}
	} else {
		req.MsgType, req.Text = TypeText, &Text{Content: text}
	}
	receipt := session.client.SendMessage(ctx, req)
	attrs := []any{"channel", c.id, "room_id", room.ID, "conversation", req.RoomID, "request", req.RequestID, "status", receipt.Status}
	if receipt.Status == "sent" {
		slog.Info("room message sent", append(attrs, "msgid", receipt.MsgID)...)
	} else {
		slog.Warn("room message not confirmed", append(attrs, "error", receipt.Error)...)
	}
	return receipt, nil
}

func (c *Channel) receiveInternal(room RoomIdentity, snapshot *roomSnapshot, d *Dispatcher, msg Message) error {
	msg.From = InternalFrom
	msg.RoomID = room.Conversation
	if msg.MsgTime <= 0 {
		msg.MsgTime = time.Now().UTC().UnixMilli()
	}
	if err := msg.ValidateMessage(); err != nil {
		return err
	}
	c.ingressMu.Lock()
	defer c.ingressMu.Unlock()
	if msg.ShouldArchive() {
		_, err := c.rooms.appendRoom(room.Username, room.Conversation, d.selfID, []Message{msg})
		if err != nil {
			return err
		}
	}
	d.enqueueRoom(room.ID, []Message{msg}, snapshot)
	return nil
}

func (c *Channel) ReceiveScheduled(ctx context.Context, room RoomIdentity, occurrence scheduler.Occurrence) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	username := c.Account.Username
	if room.Channel != c.id || room.Username != username {
		return errors.New("定时任务绑定的 Room 不属于当前渠道账号")
	}
	snapshot, err := loadRoom(c.home, room.ID)
	if err != nil {
		return err
	}
	if !snapshot.settings.Automatic {
		return errors.New("Room 已关闭自动处理，跳过本次定时消息")
	}
	c.mu.Lock()
	d := c.dispatcher
	ready := d != nil && d.username == username && c.connectedLocked()
	c.mu.Unlock()
	if !ready {
		return errors.New("消息渠道未连接，跳过本次定时消息")
	}
	id := "schedule-" + newID()
	msg := Message{
		MessageHeader: MessageHeader{MsgID: id, MsgType: TypeSchedule},
		Content:       Content{Schedule: &occurrence},
	}
	slog.Info("room schedule triggered", "channel", c.id, "room_id", room.ID, "conversation", room.Conversation, "schedule", occurrence.ScheduleID, "trigger", id, "scheduledFor", occurrence.ScheduledFor)
	return c.receiveInternal(room, &snapshot, d, msg)
}
