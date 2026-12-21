package messages

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/fishioon/aicat/internal/scheduler"
)

type Inbox struct {
	rooms     *roomStore
	ingressMu sync.Mutex
}

func (s *Inbox) receiveAndDispatch(source, attachmentDirectory string, msgs []Message, d *Dispatcher, batch string) ([]Record, error) {
	s.ingressMu.Lock()
	defer s.ingressMu.Unlock()
	records := make([]Record, len(msgs))
	var rooms []string
	groups := make(map[string][]*Record)
	for i, msg := range msgs {
		record, err := s.prepareRecord(source, attachmentDirectory, msg, batch != "")
		if err != nil {
			return nil, err
		}
		records[i] = record
		room := msg.RoomID
		if groups[room] == nil {
			rooms = append(rooms, room)
		}
		groups[room] = append(groups[room], &records[i])
	}
	for _, room := range rooms {
		if err := s.rooms.appendRoom(source, room, groups[room]); err != nil {
			return nil, fmt.Errorf("Room %s, message %s: %w", room, groups[room][0].Message.ID, err)
		}
	}
	for _, room := range rooms {
		if d != nil && slices.ContainsFunc(groups[room], func(record *Record) bool { return !record.Message.Historical }) {
			snapshot, err := loadRoom(s.rooms.home, roomID(s.rooms.channel, source, room))
			d.enqueueRoom(groups[room], batch, &snapshot, err)
		}
	}
	return records, nil
}

func (s *Inbox) prepareRecord(source, attachmentDirectory string, incoming Message, direct bool) (Record, error) {
	if incoming.RoomID == "" || len(incoming.RoomID) > 256 || incoming.Type == "" || incoming.Schedule != nil || incoming.Relay != nil ||
		len(incoming.ReplyTo) > 256 || (incoming.ReplyTo != "" && incoming.ReplyTo == incoming.ID) {
		return Record{}, errors.New("无效入站消息")
	}
	if incoming.Action == "" {
		incoming.Action = "send"
	}
	if !direct {
		raw, err := json.Marshal(incoming)
		if err != nil || len(raw) > MaxEventBytes || incoming.ID == "" || len(incoming.Summary) > 8<<10 {
			return Record{}, errors.New("无效入站消息")
		}
		if incoming.Time != nil && (*incoming.Time < 0 || *incoming.Time > 253402300799999) {
			return Record{}, errors.New("无效消息时间")
		}
	}
	attachment, err := normalizeImageAttachment(&incoming, attachmentDirectory)
	if err != nil {
		return Record{}, err
	}
	if incoming.Time == nil {
		val := time.Now().UTC().UnixMilli()
		incoming.Time = &val
	}
	if attachment != nil {
		if err = attachment.store(attachmentDirectory, s.rooms.directory(source, incoming.RoomID)); err != nil {
			return Record{}, err
		}
	}
	return Record{ID: newID(), RecordedAt: time.Now().UTC().Format(time.RFC3339Nano), Message: incoming}, nil
}

func (s *Inbox) Room(source, room string) (map[string]any, error) {
	rows, err := s.rooms.readMessages(source, room, 100)
	if err != nil {
		return nil, err
	}
	tasks := []Task{}
	for _, t := range s.rooms.tasks.list(source) {
		if t.Room == room {
			tasks = append(tasks, t)
		}
	}
	return map[string]any{"roomId": room, "messages": rows, "tasks": tasks}, nil
}

func (c *Channel) Deliver(ctx context.Context, targetRoomID, source string, req SendRequest, beforeSend func() error) (Receipt, error) {
	if targetRoomID != roomID(c.id, source, req.RoomID) {
		return Receipt{}, errors.New("发送绑定的 Room 或账号已发生变化")
	}
	if req.RequestID == "" || len(req.RequestID) > 256 || req.RoomID == "" || len(req.RoomID) > 256 || strings.ContainsAny(req.RoomID, "\r\n") {
		return Receipt{}, errors.New("无效外发请求")
	}
	switch req.MsgType {
	case "text":
		if req.Text == nil || strings.TrimSpace(req.Text.Content) == "" || len(req.Text.Content) > 256<<10 || !utf8.ValidString(req.Text.Content) {
			return Receipt{}, errors.New("无效外发请求")
		}
	case "file", "image":
		if req.Text != nil && req.Text.Content != "" {
			return Receipt{}, errors.New("无效的文件发送请求")
		}
	default:
		return Receipt{}, errors.New("不支持的外发消息类型")
	}
	room := roomID(c.id, source, req.RoomID)
	if _, err := loadRoom(c.home, room); err != nil {
		return Receipt{}, err
	}
	c.mu.Lock()
	d := c.dispatcher
	c.mu.Unlock()
	var receipt Receipt
	sendErr := beforeSend()
	if sendErr == nil {
		receipt, sendErr = c.send(ctx, source, req)
	}
	if sendErr != nil || receipt.Status != "sent" {
		if receipt.Status != "failed" {
			receipt.Status = "unknown"
		}
		if sendErr != nil {
			receipt.Error = sendErr.Error()
		}
	}
	receipt.ID, receipt.Source = req.RequestID, "aicat-agent://mcp"
	record := Record{
		ID:         req.RequestID,
		Outbound:   true,
		RecordedAt: time.Now().UTC().Format(time.RFC3339Nano),
		Status:     receipt.Status,
		Error:      receipt.Error,
		Message: Message{
			Action:      "send",
			RoomID:      req.RoomID,
			ReplyTo:     req.ReplyTo,
			MentionIDs:  req.MentionIDs,
			Type:        req.MsgType,
			ArchiveBody: ArchiveBody{Text: req.Text, File: req.File, Image: req.Image},
		},
	}
	if receipt.Result != nil {
		record.Confirmation = receipt.Result.Confirmation
	}
	if d != nil && d.source == source {
		c.remember(d, record)
	}
	attrs := []any{"channel", c.id, "room_id", room, "conversation", req.RoomID, "request", req.RequestID, "status", receipt.Status}
	if receipt.Status == "sent" {
		slog.Info("room message sent", append(attrs, "confirmation", record.Confirmation)...)
	} else {
		slog.Warn("room message not confirmed", append(attrs, "error", receipt.Error)...)
	}
	return receipt, nil
}

func (c *Channel) send(ctx context.Context, source string, req SendRequest) (Receipt, error) {
	if c.httpMode {
		return c.sendHTTP(ctx, source, req)
	}
	c.sendMu.Lock()
	defer c.sendMu.Unlock()
	c.mu.Lock()
	a, phase := c.account, c.state.Phase
	c.mu.Unlock()
	if a == nil || phase != "connected" {
		return Receipt{}, errors.New("账号尚未连接")
	}
	if a.Source != source {
		return Receipt{Delivery: Delivery{Status: "failed"}}, errors.New("发送绑定的 Room 或账号已发生变化")
	}
	if req.MsgType == "file" {
		rejected := Receipt{Delivery: Delivery{Status: "failed"}}
		if !a.SendFile {
			return rejected, errors.New("这个渠道不支持发送文件")
		}
		file, err := roomFilePath(c.rooms.directory(a.Source, req.RoomID), req.File)
		if err != nil {
			return rejected, err
		}
		req.File, _ = json.Marshal(outboundFile{Path: file})
	}
	receipt := Receipt{Delivery: Delivery{Source: "aicat-agent://mcp", ID: req.RequestID}}
	sendCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	raw, sendErr := a.Send(sendCtx, req)
	cancel()
	var platformResult PlatformResult
	if sendErr == nil {
		sendErr = json.Unmarshal(raw, &platformResult)
		if sendErr == nil && platformResult.Confirmation == "" && platformResult.MessageID == "" {
			sendErr = errors.New("渠道没有返回发送确认")
		}
	}
	if sendErr != nil {
		receipt.Status, receipt.Error = "unknown", "发送结果不明，请勿重新发送"
		slog.Error("message send failed", "channel", c.id, "request", req.RequestID, "error", sendErr)
	} else {
		receipt.Status, receipt.Result = "sent", &platformResult
	}
	return receipt, nil
}

func (c *Channel) ReceiveScheduled(ctx context.Context, room RoomIdentity, occurrence scheduler.Occurrence) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	source, err := c.BoundSource()
	if err != nil {
		return err
	}
	if room.Channel != c.id || room.Source != source {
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
	ready := d != nil && d.source == source && c.connectedLocked()
	c.mu.Unlock()
	if !ready {
		return errors.New("消息渠道未连接，跳过本次定时消息")
	}
	now := time.Now().UTC()
	stamp := now.UnixMilli()
	id := "schedule-" + newID()
	msg := Message{
		ID: id, Action: "send", From: "aicat://scheduler", RoomID: room.Conversation,
		Time: &stamp, Type: "text", SenderKind: "system", Schedule: &occurrence,
		ArchiveBody: ArchiveBody{Text: &Text{Content: "定时任务：" + occurrence.Name + "\n" + occurrence.Prompt}},
	}
	slog.Info("room schedule triggered", "channel", c.id, "room_id", room.ID, "conversation", room.Conversation, "schedule", occurrence.ScheduleID, "trigger", id, "scheduledFor", occurrence.ScheduledFor)
	record := Record{ID: id, RecordedAt: now.Format(time.RFC3339Nano), Message: msg}
	c.remember(d, record)
	d.enqueueRoom([]*Record{&record}, "", &snapshot, nil)
	return nil
}
