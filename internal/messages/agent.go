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
	layout "github.com/fishioon/aicat/internal/home"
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
}

type Dispatcher struct {
	ctx     context.Context
	channel *Channel
	selfID  string
	queues  map[string]*roomQueue
	wg      sync.WaitGroup
}

func newDispatcher(ctx context.Context, c *Channel, self string) *Dispatcher {
	return &Dispatcher{
		ctx: ctx, channel: c, selfID: self,
		queues: make(map[string]*roomQueue),
	}
}

func (d *Dispatcher) pending(q *roomQueue) bool {
	c := d.channel
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(q.pending) > 0 && c.connectedLocked() && d.ctx.Err() == nil
}

type messageRules struct {
	kind        string
	automatic   bool
	trigger     config.RoomTrigger
	maxAge      time.Duration
	regex, self *regexp.Regexp
}

func (r messageRules) compiled() messageRules {
	r.regex, r.self = r.trigger.Regex.Regexp(), r.trigger.Self.Regexp()
	return r
}

func (s *roomSnapshot) rules() messageRules {
	age, _ := s.cfg.TriggerMaxAge()
	return messageRules{kind: s.meta.Type, automatic: s.settings.Automatic, trigger: s.settings.Trigger, maxAge: age}.compiled()
}

func (r messageRules) decide(msg Message, selfID string) TriggerDecision {
	if !r.automatic {
		return Ignore
	}
	if age := time.Since(time.UnixMilli(msg.MsgTime)); age > r.maxAge || age < -time.Minute {
		return Ignore
	}
	return r.match(msg, selfID)
}

func (d *Dispatcher) enqueueRoom(roomID string, msgs []Message, rules messageRules) {
	if !rules.automatic {
		return
	}
	var batch []pendingMessage
	for i := range msgs {
		if rules.decide(msgs[i], d.selfID) != Ignore {
			batch = append(batch, pendingMessage{message: msgs[i]})
		}
	}
	if len(batch) == 0 {
		return
	}
	d.channel.mu.Lock()
	defer d.channel.mu.Unlock()
	q := d.queues[roomID]
	if q == nil {
		q = &roomQueue{pending: batch}
		d.queues[roomID] = q
	} else {
		q.pending = append(q.pending, batch...)
	}
	d.startLocked(roomID, q)
}

func (q *roomQueue) signal() {
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

// The channel lock also serializes reconnects and worker shutdown.
func (d *Dispatcher) startLocked(id string, q *roomQueue) {
	if len(q.pending) == 0 || !d.channel.connectedLocked() || d.ctx.Err() != nil {
		return
	}
	if q.wake != nil {
		q.signal()
		return
	}
	q.wake = make(chan struct{}, 1)
	d.wg.Go(func() {
		d.process(id, q)
		d.channel.mu.Lock()
		defer d.channel.mu.Unlock()
		q.wake = nil
		if len(q.pending) == 0 {
			delete(d.queues, id)
		} else {
			d.startLocked(id, q)
		}
	})
}

func (d *Dispatcher) popBatch(q *roomQueue, roomType string, matchCaller *roomCaller) []pendingMessage {
	d.channel.mu.Lock()
	defer d.channel.mu.Unlock()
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
	batch := q.pending[:end:end]
	q.pending = q.pending[end:]
	if len(q.pending) == 0 {
		q.pending = nil
	}
	return batch
}

func (d *Dispatcher) eligible(batch []pendingMessage, snapshot *roomSnapshot) []pendingMessage {
	rules := snapshot.rules()
	valid := batch[:0]
	for _, item := range batch {
		decision := rules.decide(item.message, d.selfID)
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
	dir := d.channel.roomDir(roomID)
	for d.pending(q) {
		snapshot, err := loadRoom(d.channel.home, roomID, d.channel.activeManifest())
		roomMeta := snapshot.meta
		batch := d.popBatch(q, roomMeta.Type, nil)
		if len(batch) == 0 {
			return
		}
		if err != nil {
			d.turnFailed(roomID, batch[0].message.MsgID, len(batch), err)
			continue
		}
		batch = d.eligible(batch, &snapshot)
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
				q.signal()
			case <-q.wake:
				steerable, canSteer := session.(agent.Steerable)
				if !ready || !canSteer || !d.pending(q) {
					continue
				}
				current, loadErr := loadRoom(d.channel.home, roomID, d.channel.activeManifest())
				if loadErr != nil || current.meta.Type != roomMeta.Type ||
					current.cfg.Prompts.RoomPrompts != snapshot.cfg.Prompts.RoomPrompts ||
					!reflect.DeepEqual(current.settings, snapshot.settings) {
					continue
				}
				next := d.popBatch(q, roomMeta.Type, &firstCaller)
				next = d.eligible(next, &current)
				if len(next) == 0 {
					continue
				}
				if err = steerable.Steer(ctx, triggerPrompt(next)); err == nil {
					count += len(next)
					q.signal()
					continue
				}
				if errors.Is(err, agent.ErrTurnEnded) {
					d.channel.mu.Lock()
					q.pending = append(next, q.pending...)
					d.channel.mu.Unlock()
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
	if m := d.channel.activeManifest(); m != nil {
		scene = m.Scenes[roomMeta.Type]
	}
	session, next, err := d.channel.runner.Open(d.ctx, agent.RoomSession{
		MessageFormat: layout.MessageFormat(d.channel.home),
		Workspace:     dir, RoomSettings: snapshot.settings, Prompts: cfg.Prompts.RoomPrompts, Scene: scene,
		Headers: roomHeaders(record, trigger, roomMeta, d.selfID),
	}, previous)
	if err != nil {
		return nil, err
	}
	if previous != next {
		if err = saveRoomRuntime(d.channel.home, roomID, next); err != nil {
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

func (r messageRules) match(msg Message, selfID string) TriggerDecision {
	if msg.isInternal() {
		return Normal
	}
	if !msg.canTrigger(r.kind) {
		return Ignore
	}
	if selfID != "" && msg.From == selfID {
		if msg.MsgType == TypeText && r.self != nil && r.self.MatchString(msg.TextContent()) {
			return Normal
		}
		return Ignore
	}
	if (r.trigger.Chat.Enabled && chatAddressed(msg, r.kind, selfID)) ||
		(msg.MsgType == TypeText && r.regex != nil && r.regex.MatchString(msg.TextContent())) {
		return Normal
	}
	if r.trigger.Proactive.Enabled && r.kind == "group" {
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
