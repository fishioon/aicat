package messages

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"net/url"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/fishioon/aicat/internal/agent"
	"github.com/fishioon/aicat/internal/config"
)

type TriggerDecision int

const (
	Ignore TriggerDecision = iota
	Normal
	Proactive
)

type pendingMessage struct {
	message   Message
	proactive bool
}

type roomQueue struct {
	pending []pendingMessage
	wake    chan struct{}
	active  bool
}

type Dispatcher struct {
	ctx     context.Context
	rooms   *roomStore
	channel *Channel
	selfID  string
	mu      sync.Mutex
	queues  map[string]*roomQueue
	wg      sync.WaitGroup
	done    chan struct{}
	wake    chan struct{}
}

func newDispatcher(ctx context.Context, c *Channel, self string) *Dispatcher {
	return &Dispatcher{
		ctx: ctx, channel: c, rooms: c.rooms, selfID: self,
		queues: make(map[string]*roomQueue), done: make(chan struct{}), wake: make(chan struct{}, 1),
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
	d.schedule()
	for {
		select {
		case <-d.ctx.Done():
			return
		case <-d.wake:
			d.schedule()
		}
	}
}

func (d *Dispatcher) connected() bool {
	c := d.channel
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.connectedLocked()
}

func decide(s *roomSnapshot, msg Message, kind, selfID string) TriggerDecision {
	if !s.settings.Automatic {
		return Ignore
	}
	maxAge, _ := s.cfg.TriggerMaxAge()
	if age := time.Since(time.UnixMilli(msg.MsgTime)); age > maxAge || age < -time.Minute {
		return Ignore
	}
	return DecideTrigger(s.settings.Trigger, msg, kind, selfID)
}

func (d *Dispatcher) enqueueRoom(roomID string, msgs []Message, snapshot *roomSnapshot) {
	if !snapshot.settings.Automatic {
		return
	}
	var batch []pendingMessage
	for _, msg := range msgs {
		if decide(snapshot, msg, snapshot.meta.Type, d.selfID) != Ignore {
			batch = append(batch, pendingMessage{message: msg})
		}
	}
	if len(batch) == 0 {
		return
	}
	d.mu.Lock()
	q := d.queues[roomID]
	if q == nil {
		q = &roomQueue{wake: make(chan struct{}, 1)}
		d.queues[roomID] = q
	}
	q.pending = append(q.pending, batch...)
	d.mu.Unlock()
	d.Signal()
}

func (d *Dispatcher) schedule() {
	if !d.connected() || d.ctx.Err() != nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	for roomID, q := range d.queues {
		if len(q.pending) == 0 {
			continue
		}
		if q.active {
			select {
			case q.wake <- struct{}{}:
			default:
			}
			continue
		}
		q.active = true
		d.wg.Add(1)
		go func(id string, queue *roomQueue) {
			defer d.wg.Done()
			defer func() {
				d.mu.Lock()
				queue.active = false
				if len(queue.pending) == 0 {
					delete(d.queues, id)
				}
				d.mu.Unlock()
				d.Signal()
			}()
			d.process(id, queue)
		}(roomID, q)
	}
}

func (d *Dispatcher) popBatchLocked(q *roomQueue, roomType string, matchCaller *roomCaller) []pendingMessage {
	if len(q.pending) == 0 {
		return nil
	}
	firstCaller := caller(q.pending[0].message, roomType, d.selfID)
	if matchCaller != nil && firstCaller != *matchCaller {
		return nil
	}
	end := 0
	for end < len(q.pending) {
		item := q.pending[end]
		if caller(item.message, roomType, d.selfID) != firstCaller {
			break
		}
		end++
	}
	batch := append([]pendingMessage(nil), q.pending[:end]...)
	q.pending = q.pending[end:]
	return batch
}

func (d *Dispatcher) eligible(batch []pendingMessage, snapshot *roomSnapshot, kind string) []pendingMessage {
	valid := batch[:0]
	for _, item := range batch {
		decision := decide(snapshot, item.message, kind, d.selfID)
		if decision == Ignore {
			continue
		}
		item.proactive = decision == Proactive
		valid = append(valid, item)
	}
	return valid
}

func (d *Dispatcher) turnFailed(roomID, msgID string, count int, err error) {
	status := "failed"
	if d.ctx.Err() != nil || errors.Is(err, agent.ErrUnknown) {
		status = "unknown"
	}
	slog.Error("room agent turn failed", "channel", d.channel.id, "room_id", roomID, "message", msgID, "count", count, "status", status, "error", err)
}

func (d *Dispatcher) process(roomID string, q *roomQueue) {
	dir := d.rooms.dirByID(roomID)
	for d.ctx.Err() == nil && d.connected() {
		d.mu.Lock()
		waiting := len(q.pending) != 0
		d.mu.Unlock()
		if !waiting {
			return
		}
		snapshot, err := loadRoom(d.rooms.home, roomID, d.channel.runner)
		roomMeta := snapshot.meta
		d.mu.Lock()
		batch := d.popBatchLocked(q, roomMeta.Type, nil)
		d.mu.Unlock()
		if len(batch) == 0 {
			return
		}
		if err != nil {
			d.turnFailed(roomID, batch[0].message.MsgID, len(batch), err)
			continue
		}
		batch = d.eligible(batch, &snapshot, roomMeta.Type)
		if len(batch) == 0 {
			continue
		}
		first := batch[0]
		count := len(batch)
		firstCaller := caller(first.message, roomMeta.Type, d.selfID)
		session, err := d.session(dir, roomID, first.message, roomMeta, &snapshot)
		if err != nil {
			d.turnFailed(roomID, batch[0].message.MsgID, len(batch), err)
			continue
		}

		ctx, cancel := context.WithTimeout(d.ctx, 30*time.Minute)
		done, started := make(chan error, 1), make(chan struct{})
		go func() { done <- session.Turn(ctx, first.message.MsgID, triggerPrompt(batch), started) }()

		for ready, finished := false, false; !finished; {
			select {
			case <-started:
				ready, started = true, nil
				select {
				case q.wake <- struct{}{}:
				default:
				}
			case <-q.wake:
				steerable, canSteer := session.(agent.Steerable)
				if !ready || !canSteer {
					continue
				}
				d.mu.Lock()
				waiting := len(q.pending) > 0
				d.mu.Unlock()
				if !waiting || !d.connected() {
					continue
				}
				current, loadErr := loadRoom(d.rooms.home, roomID, d.channel.runner)
				if loadErr != nil || current.meta.Type != roomMeta.Type ||
					current.cfg.Prompts.RoomPrompts != snapshot.cfg.Prompts.RoomPrompts ||
					!reflect.DeepEqual(current.settings, snapshot.settings) {
					continue
				}
				d.mu.Lock()
				next := d.popBatchLocked(q, roomMeta.Type, &firstCaller)
				d.mu.Unlock()
				next = d.eligible(next, &current, roomMeta.Type)
				if len(next) == 0 {
					continue
				}
				if err = steerable.Steer(ctx, triggerPrompt(next)); err == nil {
					count += len(next)
					d.Signal()
					continue
				}
				if errors.Is(err, agent.ErrTurnEnded) {
					d.mu.Lock()
					q.pending = append(next, q.pending...)
					d.mu.Unlock()
				} else {
					d.turnFailed(roomID, next[0].message.MsgID, len(next), errors.Join(agent.ErrUnknown, err))
				}
			case err = <-done:
				if err != nil {
					d.turnFailed(roomID, first.message.MsgID, count, err)
				}
				finished = true
			}
		}
		cancel()
		session.Close()
	}
}

func (d *Dispatcher) session(dir, roomID string, trigger Message, roomMeta Room, snapshot *roomSnapshot) (agent.Session, error) {
	output, err := roomOutput(dir)
	if err != nil {
		return nil, err
	}
	output.Close()
	cfg, record := &snapshot.cfg, snapshot.record
	var previous agent.SessionState
	if record.Runtime != nil {
		previous = *record.Runtime
	}
	var scene string
	d.channel.mu.Lock()
	if m := d.channel.manifest; m != nil {
		scene = m.Scenes[roomMeta.Type]
	}
	d.channel.mu.Unlock()
	session, next, err := d.channel.runner.Open(d.ctx, agent.RoomSession{
		Workspace: dir, RoomSettings: snapshot.settings, Prompts: cfg.Prompts.RoomPrompts, Scene: scene,
		Headers: roomHeaders(record, trigger, roomMeta, d.selfID),
	}, previous)
	if err != nil {
		return nil, err
	}
	if previous != next {
		if err = updateRoomRecord(d.rooms.home, roomID, func(record *RoomRecord) error { record.Runtime = &next; return nil }); err != nil {
			session.Close()
			return nil, err
		}
	}
	return session, nil
}

type roomCaller struct{ kind, peer, identity string }

func caller(trigger Message, roomType, selfID string) roomCaller {
	if trigger.Relay != nil && roomType == "direct" && trigger.Relay.Message.From != "" {
		c := roomCaller{kind: "direct", peer: trigger.Relay.Message.From}
		if id := trigger.Relay.Message.SenderIdentity; id != nil {
			c.identity = id.Authority + "/" + id.Subject
		}
		return c
	}
	c := roomCaller{kind: roomType}
	if roomType == "direct" && trigger.From != "" && trigger.From != selfID && !trigger.isInternal() {
		c.peer = trigger.From
		if id := trigger.SenderIdentity; id != nil {
			c.identity = id.Authority + "/" + id.Subject
		}
	}
	return c
}

func roomHeaders(record RoomRecord, trigger Message, roomMeta Room, selfID string) map[string]string {
	c := caller(trigger, roomMeta.Type, selfID)
	headers := map[string]string{
		"X-Aicat-Room":          record.ID,
		"X-Aicat-Room-Kind":     c.kind,
		"X-Aicat-Channel":       record.Channel,
		"X-Aicat-Username":      url.PathEscape(record.Username),
		"X-Aicat-Account-Id":    url.PathEscape(selfID),
		"X-Aicat-Peer":          c.peer,
		"X-Aicat-Peer-Identity": c.identity,
		"X-Aicat-Peer-Profile":  "",
	}
	if person, ok := roomMeta.Member(c.peer); c.peer != "" && ok {
		raw, _ := json.Marshal(struct {
			Name   string `json:"name"`
			Avatar string `json:"avatar"`
		}{person.Name, person.Avatar})
		headers["X-Aicat-Peer-Profile"] = base64.RawURLEncoding.EncodeToString(raw)
	}
	return headers
}

type agentMessage struct {
	MessageHeader
	Content
	Proactive bool `json:"proactive,omitempty"`
}

func triggerPrompt(batch []pendingMessage) string {
	msgs := make([]agentMessage, 0, len(batch))
	for _, item := range batch {
		m := item.message
		msgs = append(msgs, agentMessage{MessageHeader: m.MessageHeader, Content: m.Content, Proactive: item.proactive})
	}
	raw, _ := json.Marshal(struct {
		Messages []agentMessage `json:"trigger_messages"`
	}{Messages: msgs})
	return string(raw)
}

func (msg Message) canTrigger(roomType string) bool {
	if msg.From == "" || roomType == "system" || msg.isInternal() {
		return false
	}
	switch msg.MsgType {
	case TypeSystem, TypeEvent, TypeRevoke, TypeUnknown:
		return false
	}
	return true
}

func DecideTrigger(trigger config.RoomTrigger, msg Message, roomType, selfID string) TriggerDecision {
	if msg.isInternal() {
		return Normal
	}
	if !msg.canTrigger(roomType) {
		return Ignore
	}
	if selfID != "" && msg.From == selfID {
		if matchesPattern(trigger.Self, msg) {
			return Normal
		}
		return Ignore
	}
	if (trigger.Chat.Enabled && chatAddressed(msg, roomType, selfID)) || matchesPattern(trigger.Regex, msg) {
		return Normal
	}
	if trigger.Proactive.Enabled && roomType == "group" {
		return Proactive
	}
	return Ignore
}

func chatAddressed(msg Message, roomType, selfID string) bool {
	switch roomType {
	case "direct":
		switch msg.MsgType {
		case TypeText:
			return strings.TrimSpace(msg.TextContent()) != ""
		case TypeImage:
			return false
		default:
			return true
		}
	case "group":
		return selfID != "" && slices.Contains(msg.MentionIDs, selfID)
	default:
		return false
	}
}

func matchesPattern(trigger config.RoomPatternTrigger, msg Message) bool {
	return trigger.Enabled && msg.MsgType == TypeText && regexp.MustCompile(trigger.Pattern).MatchString(msg.TextContent())
}
