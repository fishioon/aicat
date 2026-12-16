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

func (s *Inbox) receiveAndDispatch(source, attachmentDirectory string, events []Event, d *Dispatcher, batch string) ([]Record, error) {
	s.ingressMu.Lock()
	defer s.ingressMu.Unlock()
	records := make([]Record, len(events))
	var rooms []string
	groups := make(map[string][]*Record)
	for i, event := range events {
		record, err := s.prepareRecord(source, attachmentDirectory, event, batch != "")
		if err != nil {
			return nil, err
		}
		records[i] = record
		if record.Status == "duplicate" {
			continue
		}
		room := event.Data.RoomID
		if groups[room] == nil {
			rooms = append(rooms, room)
		}
		groups[room] = append(groups[room], &records[i])
	}
	for _, room := range rooms {
		if err := s.rooms.appendRoom(source, room, groups[room]); err != nil {
			if batch == "" {
				return nil, fmt.Errorf("Room %s, message %s: %w", room, groups[room][0].Event.Data.ID, err)
			}
			slog.Warn("room message write failed", "channel", s.rooms.channel, "room_id", roomID(s.rooms.channel, source, room), "conversation", room, "count", len(groups[room]), "error", err)
			delete(groups, room)
			continue
		}
		if d != nil && slices.ContainsFunc(groups[room], func(record *Record) bool { return !record.Event.Data.Historical }) {
			snapshot, err := loadRoom(s.rooms.home, roomID(s.rooms.channel, source, room))
			d.enqueueRoom(groups[room], batch, &snapshot, err)
		}
	}
	if len(groups) != len(rooms) {
		records = slices.DeleteFunc(records, func(record Record) bool { return groups[record.Event.Data.RoomID] == nil })
	}
	return records, nil
}

func (s *Inbox) prepareRecord(source, attachmentDirectory string, incoming Event, direct bool) (Record, error) {
	if incoming.Source != source || incoming.Type != Received || incoming.Data.RoomID == "" || incoming.Data.Schedule != nil || incoming.Data.Relay != nil ||
		len(incoming.Data.ReplyTo) > 256 || (incoming.Data.ReplyTo != "" && incoming.Data.ReplyTo == incoming.Data.ID) {
		return Record{}, errors.New("无效入站消息")
	}
	if !direct {
		raw, err := json.Marshal(incoming)
		if err != nil || len(raw) > MaxEventBytes || incoming.SpecVersion != "1.0" || incoming.ContentType != "application/json" || incoming.ID == "" || incoming.Data.ID == "" || len(incoming.Data.Summary) > 8<<10 {
			return Record{}, errors.New("无效入站消息")
		}
		if incoming.Data.Time != nil && (*incoming.Data.Time < 0 || *incoming.Data.Time > 253402300799999) {
			return Record{}, errors.New("无效消息时间")
		}
	}
	stamp := time.Now().UTC()
	if incoming.Time != "" && (!direct || incoming.Data.Time == nil) {
		var err error
		if stamp, err = time.Parse(time.RFC3339Nano, incoming.Time); err != nil {
			return Record{}, errors.New("无效消息时间")
		}
	}
	attachment, err := normalizeImageAttachment(&incoming.Data, attachmentDirectory)
	if err != nil {
		return Record{}, err
	}
	if !direct {
		if duplicate, err := s.findDuplicate(source, incoming); err != nil || duplicate != nil {
			if err != nil {
				return Record{}, err
			}
			return *duplicate, nil
		}
	}
	if incoming.Data.Time == nil {
		val := stamp.UnixMilli()
		incoming.Data.Time = &val
		incoming.Time = stamp.Format(time.RFC3339Nano)
	}
	if attachment != nil {
		if err = attachment.store(attachmentDirectory, s.rooms.directory(source, incoming.Data.RoomID)); err != nil {
			return Record{}, err
		}
	}
	return Record{ID: newID(), RecordedAt: time.Now().UTC().Format(time.RFC3339Nano), Event: incoming}, nil
}

func (s *Inbox) findDuplicate(source string, incoming Event) (*Record, error) {
	rows, err := s.rooms.readMessages(source, incoming.Data.RoomID, 200)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		if row.ID == incoming.Data.ID {
			if incoming.Data.Time == nil {
				incoming.Data.Time = row.Time
			}
			incoming.Data.SenderRemark = row.SenderRemark
			candidateData := incoming.Data
			candidateData.Historical = row.Historical
			if row.Time == nil {
				candidateData.Time = nil
			}
			previous, _ := json.Marshal(row)
			candidate, _ := json.Marshal(candidateData)
			if string(previous) != string(candidate) {
				return nil, errors.New("入站消息 ID 内容冲突")
			}
			return &Record{ID: incoming.ID, Event: incoming, Status: "duplicate"}, nil
		}
	}
	return nil, nil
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

func (c *Channel) Deliver(ctx context.Context, source string, event Event, beforeSend func() error) (Receipt, error) {
	if event.Subject != roomID(c.id, source, event.Data.RoomID) {
		return Receipt{}, errors.New("发送绑定的 Room 或账号已发生变化")
	}
	m := event.Data
	if event.SpecVersion != "1.0" || event.Type != SendRequested || event.ContentType != "application/json" ||
		event.Source != "aicat-agent://mcp" ||
		event.ID == "" || len(event.ID) > 256 || m.Action != "send" || m.ID != "" || m.From != "" ||
		m.Time != nil || m.Schedule != nil || m.Relay != nil || m.ContextKey != "" || m.Self || m.RoomID == "" || len(m.RoomID) > 256 {
		return Receipt{}, errors.New("无效外发请求")
	}
	switch m.Type {
	case "text":
		text := m.TextContent()
		if strings.TrimSpace(text) == "" || len(text) > 256<<10 || !utf8.ValidString(text) {
			return Receipt{}, errors.New("无效外发请求")
		}
	case "file":
		if m.TextContent() != "" {
			return Receipt{}, errors.New("无效的文件发送请求")
		}
	default:
		return Receipt{}, errors.New("不支持的外发消息类型")
	}
	room := roomID(c.id, source, m.RoomID)
	if _, err := loadRoom(c.home, room); err != nil {
		return Receipt{}, err
	}
	c.mu.Lock()
	d := c.dispatcher
	c.mu.Unlock()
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
	record := Record{ID: event.ID, Event: event, Status: receipt.Status, Error: receipt.Error, RecordedAt: time.Now().UTC().Format(time.RFC3339Nano)}
	if receipt.Result != nil {
		record.Confirmation = receipt.Result.Confirmation
	}
	if d != nil && d.source == source {
		c.remember(d, record)
	}
	attrs := []any{"channel", c.id, "room_id", room, "conversation", m.RoomID, "request", event.ID, "source", event.Source, "status", receipt.Status}
	if receipt.Status == "sent" {
		slog.Info("room message sent", append(attrs, "confirmation", record.Confirmation)...)
	} else {
		slog.Warn("room message not confirmed", append(attrs, "error", receipt.Error)...)
	}
	return receipt, nil
}

func (c *Channel) send(ctx context.Context, source string, event Event) (Receipt, error) {
	if strings.ContainsAny(event.Data.RoomID, "\r\n") {
		return Receipt{}, errors.New("无效的发送 CloudEvent")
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
	outbound := event
	if event.Data.Type == "file" {
		rejected := Receipt{Delivery: Delivery{Status: "failed"}}
		if !a.SendFile {
			return rejected, errors.New("这个渠道不支持发送文件")
		}
		file, err := roomFilePath(c.rooms.directory(a.Source, event.Data.RoomID), event.Data.File)
		if err != nil {
			return rejected, err
		}
		outbound.Data.File, _ = json.Marshal(outboundFile{Path: file})
	}
	receipt := Receipt{Delivery: Delivery{Source: event.Source, ID: event.ID}}
	sendCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	raw, sendErr := a.Send(sendCtx, outbound)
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
		slog.Error("message send failed", "channel", c.id, "request", event.ID, "error", sendErr)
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
	ready := d != nil && d.source == source && c.account != nil && c.state.Phase == "connected"
	c.mu.Unlock()
	if !ready {
		return errors.New("消息渠道未连接，跳过本次定时消息")
	}
	now := time.Now().UTC()
	stamp := now.UnixMilli()
	id := "schedule-" + newID()
	event := Event{
		Subject: room.ID, SpecVersion: "1.0", ID: id, Source: "aicat://scheduler", Type: Received,
		Time: now.Format(time.RFC3339Nano), ContentType: "application/json",
		Data: Message{
			ID: id, Action: "send", From: "aicat://scheduler", RoomID: room.Conversation,
			Time: &stamp, Type: "text", SenderKind: "system", Schedule: &occurrence,
			ArchiveBody: ArchiveBody{Text: &Text{Content: "定时任务：" + occurrence.Name + "\n" + occurrence.Prompt}},
		},
	}
	slog.Info("room schedule triggered", "channel", c.id, "room_id", room.ID, "conversation", room.Conversation, "schedule", occurrence.ScheduleID, "trigger", id, "scheduledFor", occurrence.ScheduledFor)
	record := Record{ID: id, RecordedAt: event.Time, Event: event}
	c.remember(d, record)
	d.enqueueRoom([]*Record{&record}, "", &snapshot, nil)
	return nil
}
