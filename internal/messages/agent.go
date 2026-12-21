package messages

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/fishioon/aicat/internal/agent"
	"github.com/fishioon/aicat/internal/config"
)

type Dispatcher struct {
	ctx      context.Context
	rooms    *roomStore
	channel  *Channel
	selfID   string
	mu       sync.Mutex
	active   map[string]chan struct{}
	wg       sync.WaitGroup
	done     chan struct{}
	wake     chan struct{}
	username string
}

func newDispatcher(ctx context.Context, c *Channel, username, self string) *Dispatcher {
	c.rooms.tasks.reset()
	return &Dispatcher{
		ctx: ctx, channel: c, rooms: c.rooms, selfID: self, username: username,
		active: make(map[string]chan struct{}), done: make(chan struct{}), wake: make(chan struct{}, 1),
	}
}

func (d *Dispatcher) Signal() {
	select {
	case d.wake <- struct{}{}:
	default:
	}
}

func (d *Dispatcher) Close() {
	<-d.done
	d.wg.Wait()
}

func (d *Dispatcher) Run() {
	defer close(d.done)
	d.scan()
	for {
		select {
		case <-d.ctx.Done():
			return
		case <-d.wake:
			d.scan()
		}
	}
}

func (d *Dispatcher) connected() bool {
	c := d.channel
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.connectedLocked()
}

func (d *Dispatcher) runningTrigger(conversation, msgID string) (Message, bool) {
	id, err := d.rooms.resolveID(d.username, conversation)
	if err != nil || id == "" {
		return Message{}, false
	}
	for _, item := range d.rooms.tasks.selectTasks(d.username, d.rooms.dirByID(id), "running") {
		if item.task.Trigger.ID == msgID {
			return item.task.Trigger, true
		}
	}
	return Message{}, false
}

func (d *Dispatcher) enqueueRoom(roomID string, records []*Record, batch string, snapshot *roomSnapshot, settingsErr error) {
	room := records[0].Message.RoomID
	dir := d.rooms.dirByID(roomID)
	settings := snapshot.settings
	if settingsErr == nil && !settings.Automatic {
		return
	}
	raw, _ := json.Marshal(settings)
	version := digest(raw)
	maxAge, _ := snapshot.cfg.TriggerMaxAge()
	var tasks []queuedTask
	for _, record := range records {
		message := record.Message
		if message.Schedule == nil && message.Relay == nil && (message.From == "" || message.SenderKind == "room" || message.SenderKind == "system") {
			continue
		}
		var timestamp time.Time
		if message.Time != nil {
			timestamp = time.UnixMilli(*message.Time)
		} else {
			var err error
			if timestamp, err = time.Parse(time.RFC3339Nano, record.RecordedAt); err != nil {
				continue
			}
		}
		if age := time.Since(timestamp); age > maxAge || age < -time.Minute {
			slog.Info("message outside trigger window not dispatched", "channel", d.channel.id, "room_id", roomID, "conversation", room, "message", message.ID, "age", age.Round(time.Second).String(), "maxAge", maxAge.String())
			continue
		}
		if settingsErr == nil && !shouldTrigger(settings.Trigger, message, d.selfID) {
			continue
		}
		task := Task{
			ID: record.ID, Account: d.channel.id, Username: d.username, Room: room,
			Log: filepath.Join(dir, "context", "messages.log"), Status: "pending",
			CreatedAt: record.RecordedAt, Trigger: message, Settings: settings, ConfigurationVersion: version,
		}
		if settingsErr != nil {
			task.Status, task.Error = "failed", settingsErr.Error()
		}
		tasks = append(tasks, queuedTask{task: task, dir: dir, batch: batch})
	}
	if len(tasks) > 0 {
		d.rooms.tasks.save(tasks...)
		d.Signal()
	}
}

func (d *Dispatcher) scan() {
	if !d.connected() {
		return
	}
	for _, item := range d.rooms.tasks.selectTasks(d.username, "", "pending") {
		dir := item.dir
		d.mu.Lock()
		if ch := d.active[dir]; ch != nil {
			select {
			case ch <- struct{}{}:
			default:
			}
		} else if d.ctx.Err() == nil {
			d.active[dir] = make(chan struct{}, 1)
			d.wg.Add(1)
			go func() {
				defer d.wg.Done()
				defer func() { d.mu.Lock(); delete(d.active, dir); d.mu.Unlock(); d.Signal() }()
				d.process(dir)
			}()
		}
		d.mu.Unlock()
	}
}

func (d *Dispatcher) pending(dir string) []queuedTask {
	tasks := d.rooms.tasks.selectTasks(d.username, dir, "pending")
	for i := 1; i < len(tasks); i++ {
		if tasks[i].batch != tasks[0].batch || caller(tasks[i].task.Trigger) != caller(tasks[0].task.Trigger) {
			return tasks[:i]
		}
	}
	return tasks
}

func (d *Dispatcher) saveTasks(tasks []queuedTask, status string, cause error) {
	for _, item := range tasks {
		item.task.Status, item.task.Error = status, ""
		t := &item.task
		attrs := []any{"channel", t.Account, "room_id", filepath.Base(item.dir), "conversation", t.Room,
			"task", t.ID, "message", t.Trigger.ID, "localID", t.Trigger.LocalID, "status", status}
		if cause != nil {
			item.task.Error = cause.Error()
			slog.Error("message task failed", append(attrs, "error", cause)...)
		} else {
			slog.Info("message task updated", attrs...)
		}
		d.rooms.tasks.save(item)
	}
}

func (d *Dispatcher) process(dir string) {
	d.mu.Lock()
	wake := d.active[dir]
	d.mu.Unlock()
	for d.ctx.Err() == nil && d.connected() {
		tasks := d.pending(dir)
		if len(tasks) == 0 {
			return
		}
		snapshot, settingsErr := loadRoom(d.rooms.home, filepath.Base(dir))
		settings := snapshot.settings
		raw, _ := json.Marshal(settings)
		version := digest(raw)
		valid := tasks[:0]
		for _, item := range tasks {
			switch {
			case settingsErr != nil:
				d.saveTasks([]queuedTask{item}, "failed", settingsErr)
			case !settings.Automatic || !shouldTrigger(settings.Trigger, item.task.Trigger, d.selfID):
				d.saveTasks([]queuedTask{item}, "skipped", nil)
			case item.task.Trigger.ID == "" || item.task.Trigger.RoomID != item.task.Room:
				d.saveTasks([]queuedTask{item}, "failed", errors.New("旧格式任务缺少完整触发消息，请重新发送"))
			default:
				item.task.Settings, item.task.ConfigurationVersion = settings, version
				valid = append(valid, item)
			}
		}
		tasks = valid
		if len(tasks) == 0 {
			return
		}
		d.saveTasks(tasks, "running", nil)
		session, err := d.session(dir, tasks[0].task, &snapshot)
		if err != nil {
			d.saveTasks(tasks, "failed", err)
			continue
		}
		ctx, cancel := context.WithTimeout(d.ctx, 30*time.Minute)
		done, started := make(chan error, 1), make(chan struct{})
		first := tasks[0].task
		go func() { done <- session.Turn(ctx, first.Trigger.ID, triggerPrompt(tasks, d.selfID), started) }()
		for ready, finished := false, false; !finished; {
			select {
			case <-started:
				ready, started = true, nil
				select {
				case wake <- struct{}{}:
				default:
				}
			case <-wake:
				steerable, canSteer := session.(agent.Steerable)
				if !ready || !canSteer {
					continue
				}
				next := d.pending(dir)
				if len(next) == 0 || caller(next[0].task.Trigger) != caller(first.Trigger) {
					continue
				}
				end := 0
				for end < len(next) && next[end].task.ConfigurationVersion == first.ConfigurationVersion {
					end++
				}
				if next = next[:end]; len(next) == 0 {
					continue
				}
				d.saveTasks(next, "running", nil)
				if err = steerable.Steer(ctx, triggerPrompt(next, d.selfID)); err == nil {
					tasks = append(tasks, next...)
					d.Signal()
				} else if errors.Is(err, agent.ErrTurnEnded) {
					d.saveTasks(next, "pending", nil)
				} else {
					d.saveTasks(next, "unknown", err)
				}
			case err = <-done:
				status := "completed"
				if err != nil {
					status = "failed"
				}
				if d.ctx.Err() != nil || errors.Is(err, agent.ErrUnknown) {
					status = "unknown"
				}
				d.saveTasks(tasks, status, err)
				finished = true
			}
		}
		cancel()
		session.Close()
	}
}

func (d *Dispatcher) session(dir string, task Task, snapshot *roomSnapshot) (agent.Session, error) {
	stableRoomID := filepath.Base(dir)
	cfg, record := &snapshot.cfg, snapshot.record
	var previous agent.SessionState
	if record.Runtime != nil {
		previous = *record.Runtime
	}
	presentation, err := readPresentation(d.rooms.home, stableRoomID)
	if err != nil {
		return nil, err
	}
	session, next, err := d.channel.runner.Open(d.ctx, cfg.MessageExecution, agent.RoomSession{
		Workspace: dir, RoomSettings: task.Settings,
		Headers: roomHeaders(record, task.Trigger, presentation),
	}, previous)
	if err != nil {
		return nil, err
	}
	if previous != next {
		if err = updateRoomRecord(d.rooms.home, stableRoomID, func(record *RoomRecord) error { record.Runtime = &next; return nil }); err != nil {
			session.Close()
			return nil, err
		}
	}
	return session, nil
}

type roomCaller struct{ kind, peer, identity string }

func caller(trigger Message) roomCaller {
	if trigger.Relay != nil && trigger.RoomType == "direct" && trigger.Relay.RequesterID != "" {
		c := roomCaller{kind: "direct", peer: trigger.Relay.RequesterID}
		if id := trigger.SenderIdentity; id != nil {
			c.identity = id.Authority + "/" + id.Subject
		}
		return c
	}
	c := roomCaller{kind: trigger.RoomType}
	if trigger.RoomType == "direct" && !trigger.Self && trigger.From != "" {
		c.peer = trigger.From
		if id := trigger.SenderIdentity; id != nil {
			c.identity = id.Authority + "/" + id.Subject
		}
	}
	return c
}

func roomHeaders(record RoomRecord, trigger Message, presentation RoomPresentation) map[string]string {
	c := caller(trigger)
	headers := map[string]string{
		"X-Aicat-Room":          record.ID,
		"X-Aicat-Room-Kind":     c.kind,
		"X-Aicat-Channel":       record.Channel,
		"X-Aicat-Scope":         config.ChannelKey(record.Channel, record.Username),
		"X-Aicat-Peer":          c.peer,
		"X-Aicat-Peer-Identity": c.identity,
		"X-Aicat-Peer-Profile":  "",
	}
	if person, ok := presentation.Members[c.peer]; c.peer != "" && ok {
		raw, _ := json.Marshal(person)
		headers["X-Aicat-Peer-Profile"] = base64.RawURLEncoding.EncodeToString(raw)
	}
	return headers
}

type agentSchedule struct {
	ID           string `json:"schedule_id"`
	Name         string `json:"name"`
	ScheduledFor string `json:"scheduled_for"`
}

type agentMessage struct {
	SenderIdentity *SenderIdentity `json:"sender_identity,omitempty"`
	ID             string          `json:"msgid"`
	Action         string          `json:"action,omitempty"`
	ReplyTo        string          `json:"reply_to,omitempty"`
	From           string          `json:"from,omitempty"`
	Time           *int64          `json:"msgtime,omitempty"`
	Type           string          `json:"msgtype"`
	Summary        string          `json:"summary,omitempty"`
	ContextKey     string          `json:"context_key,omitempty"`
	Self           bool            `json:"self,omitempty"`
	Proactive      bool            `json:"proactive,omitempty"`
	SenderKind     string          `json:"sender_kind,omitempty"`
	SenderRemark   string          `json:"sender_remark,omitempty"`
	MentionIDs     []string        `json:"mention_ids,omitempty"`
	MediaStatus    string          `json:"media_status,omitempty"`
	Schedule       *agentSchedule  `json:"schedule,omitempty"`
	Relay          *RelayContext   `json:"relay,omitempty"`
	ArchiveBody
}

func triggerPrompt(tasks []queuedTask, self string) string {
	msgs := make([]agentMessage, 0, len(tasks))
	for _, item := range tasks {
		m := item.task.Trigger
		body := m.ArchiveBody
		body.Image = roomImageForAgent(m)
		input := agentMessage{
			SenderIdentity: m.SenderIdentity, ID: m.ID, Action: m.Action, ReplyTo: m.ReplyTo, From: m.From, Time: m.Time,
			Type: m.Type, Summary: m.Summary, ContextKey: m.ContextKey, Self: m.Self,
			Proactive:  !matchesNormalTrigger(item.task.Settings.Trigger, m, self),
			SenderKind: m.SenderKind, SenderRemark: m.SenderRemark, MentionIDs: m.MentionIDs, MediaStatus: m.MediaStatus,
			ArchiveBody: body,
		}
		if s := m.Schedule; s != nil {
			input.Schedule = &agentSchedule{ID: s.ScheduleID, Name: s.Name, ScheduledFor: s.ScheduledFor}
		}
		if r := m.Relay; r != nil {
			relay := *r
			relay.SourceRoomID, relay.SourceConversation, relay.SourceRoomName = "", "", ""
			relay.Messages = make([]Message, len(r.Messages))
			for i, rm := range r.Messages {
				rm.ArchiveBody.Image = roomImageForAgent(rm)
				relay.Messages[i] = rm
			}
			input.Summary = ""
			input.ArchiveBody.Text = nil
			input.Relay = &relay
		}
		msgs = append(msgs, input)
	}
	raw, _ := json.Marshal(struct {
		Messages []agentMessage `json:"trigger_messages"`
	}{Messages: msgs})
	return string(raw)
}

func shouldTrigger(trigger config.RoomTrigger, message Message, self string) bool {
	return matchesNormalTrigger(trigger, message, self) || (trigger.Proactive.Enabled && !message.Self && message.RoomType == "group")
}

func matchesNormalTrigger(trigger config.RoomTrigger, message Message, self string) bool {
	if message.Schedule != nil || message.Relay != nil {
		return true
	}
	if message.Self {
		return matchesPattern(trigger.Self, message)
	}
	return (trigger.Chat.Enabled && chatAddressed(message, self)) || matchesPattern(trigger.Regex, message)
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
