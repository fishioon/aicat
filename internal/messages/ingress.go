package messages

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/fishioon/aicat/internal/config"
	layout "github.com/fishioon/aicat/internal/home"
	"github.com/fishioon/aicat/internal/scheduler"
)

func (c *Channel) receiveMessages(ctx context.Context, s *httpSession, msgs []Message) error {
	c.mu.Lock()
	d := c.dispatcher
	c.mu.Unlock()
	if d != nil && d.selfID != s.selfID {
		return errors.New("渠道账号已变化，请重新启用")
	}
	var rooms []string
	groups := make(map[string][]Message)
	for len(msgs) > 0 {
		key := msgs[0].RoomID
		n := 1
		for n < len(msgs) && msgs[n].RoomID == key {
			n++
		}
		if groups[key] == nil {
			rooms = append(rooms, key)
			groups[key] = msgs[:n:n]
		} else {
			groups[key] = append(groups[key], msgs[:n]...)
		}
		msgs = msgs[n:]
	}
	if s.rooms == nil {
		s.rooms = make(map[string]sessionRoom)
	}
	for len(rooms) > 0 {
		if err := c.refreshHTTPRooms(ctx, s, groups); err != nil {
			return err
		}
		if err := c.loadRules(s); err != nil {
			slog.Error("channel settings load failed", "channel", c.id, "error", err)
			s.rules = nil
		}
		failed := rooms[:0]
		var lastErr error
		for _, key := range rooms {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := c.receiveRoom(s, key, groups[key], d); err != nil {
				if errors.Is(err, sql.ErrNoRows) {
					delete(s.rooms, key)
				}
				lastErr = err
				failed = append(failed, key)
			} else {
				delete(groups, key)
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

func (c *Channel) loadRules(s *httpSession) error {
	info, err := os.Stat(layout.Config(c.home))
	prev := s.rulesFile
	if err == nil && prev != nil && s.rules != nil && os.SameFile(info, prev) &&
		info.ModTime().Equal(prev.ModTime()) && info.Size() == prev.Size() {
		return nil
	}
	cfg, err := config.Load(c.home)
	if err != nil {
		return err
	}
	age, _ := cfg.TriggerMaxAge()
	m := c.activeManifest()
	s.rules = make(map[string]messageRules, 3)
	for _, kind := range []string{"direct", "group", ""} {
		settings := accountDefaults(cfg, c.Account, kind, m)
		s.rules[kind] = messageRules{kind: kind, automatic: settings.Automatic, trigger: settings.Trigger, maxAge: age}.compiled()
	}
	s.rulesFile = info
	return nil
}

func (c *Channel) receiveRoom(s *httpSession, key string, msgs []Message, d *Dispatcher) error {
	c.ingressMu.Lock()
	defer c.ingressMu.Unlock()
	cached := s.rooms[key]
	room, err := c.appendRoom(s.selfID, key, cached.id, msgs)
	if err != nil {
		return err
	}
	if cached.id == "" {
		cached.id = room.id
		s.rooms[key] = cached
	}
	rules, ok := s.rules[room.kind]
	if !ok || d == nil {
		return nil
	}
	if room.settings != "" {
		var patch struct {
			Automatic *bool
			Trigger   *config.TriggerOverrides
		}
		if err := json.Unmarshal([]byte(room.settings), &patch); err != nil {
			slog.Error("invalid room settings", "room_id", room.id)
			return nil
		}
		if patch.Automatic != nil {
			rules.automatic = *patch.Automatic
		}
		if patch.Trigger != nil {
			patch.Trigger.Apply(&rules.trigger)
			rules = rules.compiled()
		}
	}
	d.enqueueRoom(room.id, msgs, rules)
	return nil
}

func (c *Channel) Deliver(ctx context.Context, room RoomIdentity, text, filePath string, enabled func() bool) (Receipt, error) {
	if room.Channel != c.id || room.AccountID != c.AccountID() || !config.ValidRoomID(room.ID) || !validDisplayText(room.Conversation, 256) || room.Conversation == "" {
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
	if !connected || session.selfID != room.AccountID || !enabled() {
		return Receipt{}, errors.New("消息渠道未连接或账号已变化")
	}
	if !session.has("send") {
		return Receipt{}, errors.New("这个渠道不支持外部发送")
	}
	req := SendRequest{RequestID: "agent-" + newID(), RoomID: room.Conversation}
	if filePath != "" {
		mediaID, err := session.client.prepareMedia(ctx, c.roomDir(room.ID), filePath, c.managed && session.has("local_file"))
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
		_, err := c.appendRoom(room.AccountID, room.Conversation, room.ID, []Message{msg})
		if err != nil {
			return err
		}
	}
	d.enqueueRoom(room.ID, []Message{msg}, snapshot.rules())
	return nil
}

func (c *Channel) ReceiveScheduled(ctx context.Context, room RoomIdentity, occurrence scheduler.Occurrence) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	accountID := c.AccountID()
	if room.Channel != c.id || room.AccountID != accountID {
		return errors.New("定时任务绑定的 Room 不属于当前渠道账号")
	}
	snapshot, err := loadRoom(c.home, room.ID, c.activeManifest())
	if err != nil {
		return err
	}
	if !snapshot.settings.Automatic {
		return errors.New("Room 已关闭自动处理，跳过本次定时消息")
	}
	c.mu.Lock()
	d := c.dispatcher
	ready := d != nil && d.selfID == accountID && c.connectedLocked()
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
