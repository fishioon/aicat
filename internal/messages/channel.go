package messages

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/fishioon/aicat/internal/agent"
	"github.com/fishioon/aicat/internal/channelhost"
	"github.com/fishioon/aicat/internal/channelplugin"
)

type Channel struct {
	home, id, endpoint       string
	native                   bool
	mu                       sync.Mutex
	sendMu                   sync.Mutex
	imageMu                  sync.Mutex
	state                    State
	records                  []Record
	recordsRevision          atomic.Uint64
	recordSource, recordSelf string
	account                  *channelhost.Account
	changed, roomsChanged    func()
	dispatcher               *Dispatcher
	rooms                    *roomStore
	runner                   *agent.Runner
	failures                 chan channelFailure
	inbox                    *Inbox
	manifest                 *channelplugin.Manifest
}

func New(home string, descriptor channelplugin.Descriptor, endpoint string, runner *agent.Runner, changed, roomsChanged func()) *Channel {
	id := descriptor.ID
	rooms := newRoomStore(home, id)
	c := &Channel{
		native: descriptor.Format == "aicat",
		home:   home, id: id, endpoint: endpoint, runner: runner,
		changed: changed, roomsChanged: roomsChanged,
		rooms: rooms, inbox: &Inbox{rooms: rooms},
		state: State{Phase: "stopped"},
	}
	if c.native {
		if m, err := channelplugin.New(home).Manifest(id); err == nil {
			c.manifest = &m
		}
	}
	return c
}

func (c *Channel) RoomDir() string { return filepath.Join(c.home, "rooms") }

type channelFailure struct {
	retry   bool
	message string
}

func (c *Channel) status(phase, err string) {
	c.mu.Lock()
	manifest := c.manifest
	if phase == "failed" || phase == "blocked" {
		select {
		case c.failures <- channelFailure{retry: phase == "failed", message: err}:
		default:
		}
		phase = "error"
	}
	c.state.Phase = phase
	c.state.Error = err
	dispatcher := c.dispatcher
	c.mu.Unlock()
	if err != "" {
		code := "CHANNEL_ERROR"
		if manifest != nil {
			for _, messages := range manifest.StatusMessages {
				if _, known := messages[err]; known {
					code = err
					break
				}
			}
		}
		slog.Error("message channel status", "channel", c.id, "phase", phase, "code", code)
	} else {
		slog.Info("message channel status", "channel", c.id, "phase", phase)
	}
	if phase == "connected" && dispatcher != nil {
		dispatcher.Signal()
	}
	c.changed()
}

func (c *Channel) Run(ctx context.Context, first func(activate func() error) error) error {
	ctx, stop := context.WithCancel(ctx)
	c.mu.Lock()
	c.failures = make(chan channelFailure, 1)
	c.mu.Unlock()

	var dispatcher *Dispatcher
	startDispatcher := func(source, self string) error {
		if dispatcher != nil {
			if dispatcher.source != source || dispatcher.selfID != self {
				return errors.New("渠道账号已变化，请重新启用")
			}
			return nil
		}
		dispatcher = newDispatcher(ctx, c, source, self)
		c.mu.Lock()
		c.bindIdentity(source, self)
		c.dispatcher = dispatcher
		c.mu.Unlock()
		go dispatcher.Run()
		return nil
	}
	defer func() {
		stop()
		if dispatcher != nil {
			dispatcher.Close()
		}
		c.mu.Lock()
		c.dispatcher = nil
		c.failures = nil
		c.account = nil
		c.state.PID = 0
		c.state.Phase = "stopped"
		c.mu.Unlock()
		c.changed()
	}()
	for attempt := 0; ctx.Err() == nil; attempt++ {
		credentials, err := c.credentials()
		if err != nil || credentials.AccountID == "" || (credentials.Secret == "" && !c.native) {
			if err == nil {
				err = errors.New("请填写 Bot ID 和 Secret")
			}
			c.status("unconfigured", err.Error())
			if first == nil {
				<-ctx.Done()
			}
			return err
		}
		select {
		case <-c.failures:
		default:
		}
		c.status("connecting", "")
		plugin, err := channelplugin.New(c.home).Resolve(c.id)
		if err == nil && c.native != (plugin.Manifest != nil) {
			err = errors.New("渠道插件格式已变化，请重启应用")
		}
		var configuration map[string]any
		if c.native {
			if err == nil {
				configuration, err = c.prepareNative(plugin.Manifest, credentials)
			}
			if err != nil {
				c.status("unconfigured", err.Error())
				return err
			}
		}
		var a *channelhost.Account
		if err == nil {
			a, err = c.open(ctx, credentials, plugin, configuration, first != nil, startDispatcher)
		}
		if err == nil {
			c.mu.Lock()
			c.account = a
			c.state.PID = a.PID()
			c.mu.Unlock()
			activate := func() error {
				activateCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
				defer cancel()
				return a.Activate(activateCtx)
			}
			if first != nil {
				err = first(activate)
			} else {
				err = activate()
			}
			failure := channelFailure{retry: true, message: "渠道宿主异常退出"}
			if err == nil {
				first = nil
				dispatcher.Signal()
				c.changed()
				c.roomsChanged()
				select {
				case <-ctx.Done():
				case <-a.Done():
				case failure = <-c.failures:
				}
				err = errors.New(failure.message)
			}
			a.Close()
			c.mu.Lock()
			c.account = nil
			c.state.PID = 0
			c.mu.Unlock()
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if !failure.retry {
				c.status("error", failure.message)
				<-ctx.Done()
				return err
			}
		}
		c.status("error", err.Error())
		if first != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Duration(1<<min(attempt, 5)) * time.Second):
		}
	}
	return ctx.Err()
}

func (c *Channel) open(ctx context.Context, credentials AccountConfig, plugin channelplugin.Resolved, configuration map[string]any, userInitiated bool, bind func(string, string) error) (*channelhost.Account, error) {
	manifest := plugin.Manifest
	nativeContext, err := c.nativeContext()
	if err != nil {
		return nil, err
	}
	source, self := c.identity(credentials, manifest, configuration)
	directory := filepath.Join(c.home, "state", c.id, digest([]byte(c.id)), "attachments", digest([]byte(source)))
	binding := channelhost.Binding{
		AccountID: c.id, Session: newID(), BotID: credentials.AccountID, Secret: credentials.Secret,
		NativeContext: nativeContext, Configuration: configuration, UserInitiated: userInitiated,
		Source: source, AttachmentDirectory: directory, Endpoint: c.endpoint,
	}
	timeout := 30 * time.Second
	if manifest != nil {
		binding.MediaPull = manifest.Capabilities.GetMedia
		binding.SendFile = manifest.Capabilities.SendFile
		if manifest.HasOpenConfiguration() {
			timeout = 90 * time.Second
			binding.Source, binding.AttachmentDirectory = "", ""
		}
	}
	if binding.Source != "" {
		if err := bind(source, self); err != nil {
			return nil, err
		}
	}
	openCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	account, err := channelhost.Open(openCtx, c.home, plugin, binding, func(raw json.RawMessage, batch bool) (any, error) {
		return c.receive(source, directory, raw, batch)
	}, c.status)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		account.Close()
		return nil, err
	}
	if account.OpenValues != nil {
		previous := source
		if userInitiated {
			previous = ""
		}
		source, err = c.bindOpenConfiguration(*manifest, configuration, account.OpenValues, previous)
		if err != nil {
			account.Close()
			return nil, err
		}
		directory = filepath.Join(c.home, "state", c.id, digest([]byte(c.id)), "attachments", digest([]byte(source)))
		account.Source, account.AttachmentDirectory = source, directory
		account.OpenValues = nil
		self, _ = configuration[manifest.SelfField].(string)
		if err := bind(source, self); err != nil {
			account.Close()
			return nil, err
		}
	}
	return account, nil
}

func (c *Channel) receive(source, attachmentDirectory string, raw json.RawMessage, batch bool) (any, error) {
	if batch {
		var request struct {
			ID     string
			Source string
			Events []Event
		}
		if json.Unmarshal(raw, &request) != nil || request.ID == "" || request.Source != source || len(request.Events) == 0 || len(request.Events) > 500 {
			return nil, errors.New("无效入站消息批次")
		}
		if _, err := c.receiveEvents(source, attachmentDirectory, request.Events, request.ID); err != nil {
			slog.Warn("room publish failed", "channel", c.id, "count", len(request.Events), "error", err)
			return nil, err
		}
		c.roomsChanged()
		return map[string]string{"source": source, "id": request.ID, "status": "accepted"}, nil
	}
	var event Event
	if len(raw) > MaxEventBytes || json.Unmarshal(raw, &event) != nil || event.Source != source {
		return nil, errors.New("无效渠道消息")
	}
	var err error
	switch event.Type {
	case PresentationUpdated, presentationsUpdated:
		err = c.inbox.updatePresentations(source, raw)
	case DefaultsUpdated:
		err = c.updateDefaults(source, raw)
	default:
		_, err = c.receiveEvents(source, attachmentDirectory, []Event{event}, "")
		if !errors.Is(err, channelhost.ErrInvalidAttachment) {
			c.reportStorageError(err)
		}
	}
	if err != nil {
		return nil, err
	}
	c.roomsChanged()
	return map[string]string{"source": source, "id": event.ID, "status": "accepted"}, nil
}

func (c *Channel) reportStorageError(err error) {
	const message = "Room 消息保存失败，等待重试"
	c.mu.Lock()
	previous := c.state.Error
	if err != nil {
		c.state.Error = message
	} else if previous == message {
		c.state.Error = ""
	}
	changed := previous != c.state.Error
	c.mu.Unlock()
	if changed {
		c.changed()
	}
}

func (c *Channel) Receive(ctx context.Context, event Event) (Record, error) {
	if err := ctx.Err(); err != nil {
		return Record{}, err
	}
	source, err := c.BoundSource()
	if err != nil {
		return Record{}, err
	}
	records, err := c.receiveEvents(source, "", []Event{event}, "")
	if err != nil {
		return Record{}, err
	}
	c.roomsChanged()
	return records[0], nil
}

func (c *Channel) receiveEvents(source, attachmentDirectory string, events []Event, batch string) ([]Record, error) {
	c.mu.Lock()
	d := c.dispatcher
	c.mu.Unlock()
	if d != nil && d.source != source {
		return nil, errors.New("渠道账号已变化，请重新启用")
	}
	records, err := c.inbox.receiveAndDispatch(source, attachmentDirectory, events, d, batch)
	if err != nil {
		return nil, err
	}
	c.remember(d, records...)
	return records, nil
}

func (c *Channel) remember(d *Dispatcher, records ...Record) {
	const limit = 50
	c.mu.Lock()
	defer c.mu.Unlock()
	if d == nil || d != c.dispatcher {
		return
	}
	c.records = append(c.records, records[max(0, len(records)-limit):]...)
	c.records = c.records[max(0, len(c.records)-limit):]
	c.recordsRevision.Add(1)
}

func (c *Channel) RecordsRevision() uint64 { return c.recordsRevision.Load() }

func (c *Channel) RecentMessages() []Record {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]Record{}, c.records...)
}

func (c *Channel) ReadRoom(ctx context.Context, room string) (map[string]any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	source, err := c.BoundSource()
	if err != nil {
		return nil, err
	}
	return c.inbox.Room(source, room)
}
