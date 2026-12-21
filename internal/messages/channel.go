package messages

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/fishioon/aicat/internal/agent"
	"github.com/fishioon/aicat/internal/channelhost"
	"github.com/fishioon/aicat/internal/channelplugin"
)

type Channel struct {
	home, id, endpoint       string
	httpMode                 bool
	mu                       sync.Mutex
	sendMu                   sync.Mutex
	imageMu                  sync.Mutex
	state                    State
	records                  []Record
	recordSource, recordSelf string
	account                  *channelhost.Account
	httpSession              *httpSession
	httpLoginWake            chan struct{}
	changed, roomsChanged    func()
	dispatcher               *Dispatcher
	rooms                    *roomStore
	runner                   *agent.Runner
	failures                 chan channelFailure
	inbox                    *Inbox
	manifest                 *channelplugin.Manifest
}

type channelFailure struct {
	retry   bool
	message string
}

func New(home string, descriptor channelplugin.Descriptor, endpoint string, runner *agent.Runner, changed, roomsChanged func()) *Channel {
	id := descriptor.ID
	rooms := newRoomStore(home, id)
	c := &Channel{
		home: home, id: id, endpoint: endpoint, runner: runner,
		changed: changed, roomsChanged: roomsChanged,
		rooms: rooms, inbox: &Inbox{rooms: rooms},
		state: State{Phase: "stopped"},
	}
	if m, err := channelplugin.New(home).Manifest(id); err == nil {
		c.manifest = &m
	}
	return c
}

func (c *Channel) connectedLocked() bool {
	return (c.account != nil || c.httpSession != nil) && c.state.Phase == "connected"
}

func (c *Channel) status(phase, err string) {
	c.reportStatus(phase, err, nil)
}

func (c *Channel) reportStatus(phase, err string, progress *channelhost.Progress) {
	c.mu.Lock()
	manifest := c.manifest
	if phase == "failed" || phase == "blocked" {
		select {
		case c.failures <- channelFailure{retry: phase == "failed", message: err}:
		default:
		}
		phase = "error"
	}
	c.state.Phase, c.state.Error, c.state.Progress = phase, err, progress
	dispatcher := c.dispatcher
	c.mu.Unlock()
	if err != "" {
		code := "CHANNEL_ERROR"
		if manifest != nil {
			for _, msgs := range manifest.StatusMessages {
				if _, known := msgs[err]; known {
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
	if c.httpMode {
		return c.runHTTP(ctx, first)
	}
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
		c.dispatcher, c.failures, c.account = nil, nil, nil
		c.state.PID, c.state.Phase, c.state.Progress = 0, "stopped", nil
		c.mu.Unlock()
		c.changed()
	}()
	for attempt := 0; ctx.Err() == nil; attempt++ {
		credentials, err := c.credentials()
		if err != nil || credentials.AccountID == "" {
			if err == nil {
				err = errors.New("请先完成渠道配置")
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
		if err == nil && plugin.Manifest == nil {
			err = errors.New("渠道插件缺少 manifest")
		}
		var configuration map[string]any
		if err == nil {
			configuration, err = c.prepareNative(plugin.Manifest, credentials)
		}
		if err != nil {
			c.status("unconfigured", err.Error())
			return err
		}
		var a *channelhost.Account
		if err == nil {
			a, err = c.open(ctx, credentials, plugin, configuration, first != nil, startDispatcher)
		}
		if err == nil {
			c.mu.Lock()
			c.account, c.state.PID = a, a.PID()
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
			c.account, c.state.PID = nil, 0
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
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if first != nil && errors.Is(err, context.DeadlineExceeded) {
			err = errors.New("启用超时，请重试")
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
	directory := c.attachmentDir(source)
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
			if userInitiated {
				timeout = 5 * time.Minute
			}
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
	}, c.reportStatus)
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
		directory = c.attachmentDir(source)
		account.Source, account.AttachmentDirectory, account.OpenValues = source, directory, nil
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
			ID       string    `json:"id"`
			Messages []Message `json:"messages"`
		}
		if json.Unmarshal(raw, &request) != nil || request.ID == "" || len(request.Messages) == 0 || len(request.Messages) > 500 {
			return nil, errors.New("无效入站消息批次")
		}
		if _, err := c.receiveMessages(source, attachmentDirectory, request.Messages, request.ID); err != nil {
			slog.Warn("room publish failed", "channel", c.id, "count", len(request.Messages), "error", err)
			return nil, err
		}
		c.roomsChanged()
		return map[string]string{"source": source, "id": request.ID, "status": "accepted"}, nil
	}
	if len(raw) > MaxEventBytes {
		return nil, errors.New("无效渠道消息")
	}
	var envelope struct {
		ID   string          `json:"id"`
		Kind string          `json:"kind"`
		Data json.RawMessage `json:"data"`
	}
	if json.Unmarshal(raw, &envelope) == nil && envelope.Kind != "" && len(envelope.Data) > 0 {
		var err error
		switch envelope.Kind {
		case "presentation", "presentations":
			err = c.inbox.updatePresentations(source, envelope.Data)
		case "defaults":
			err = c.updateDefaults(source, envelope.Data)
		default:
			return nil, errors.New("无效渠道消息")
		}
		if err != nil {
			return nil, err
		}
		c.roomsChanged()
		return map[string]string{"source": source, "id": envelope.ID, "status": "accepted"}, nil
	}
	var msg Message
	if json.Unmarshal(raw, &msg) != nil {
		return nil, errors.New("无效渠道消息")
	}
	_, err := c.receiveMessages(source, attachmentDirectory, []Message{msg}, "")
	if !errors.Is(err, channelhost.ErrInvalidAttachment) {
		c.reportStorageError(err)
	}
	if err != nil {
		return nil, err
	}
	c.roomsChanged()
	return map[string]string{"source": source, "id": msg.ID, "status": "accepted"}, nil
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

func (c *Channel) Receive(ctx context.Context, msg Message) (Record, error) {
	if err := ctx.Err(); err != nil {
		return Record{}, err
	}
	source, err := c.BoundSource()
	if err != nil {
		return Record{}, err
	}
	records, err := c.receiveMessages(source, "", []Message{msg}, "")
	if err != nil {
		return Record{}, err
	}
	c.roomsChanged()
	return records[0], nil
}

func (c *Channel) receiveMessages(source, attachmentDirectory string, msgs []Message, batch string) ([]Record, error) {
	c.mu.Lock()
	d := c.dispatcher
	c.mu.Unlock()
	if d != nil && d.source != source {
		return nil, errors.New("渠道账号已变化，请重新启用")
	}
	records, err := c.inbox.receiveAndDispatch(source, attachmentDirectory, msgs, d, batch)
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
}

func (c *Channel) RecentMessages() []Record {
	c.mu.Lock()
	records, source := append([]Record{}, c.records...), c.recordSource
	c.mu.Unlock()
	// An inbound record and its task share an ID. Sends are independent requests.
	inbound := make(map[string]*Record)
	for i := range records {
		if !records[i].Outbound {
			inbound[records[i].ID] = &records[i]
		}
	}
	for _, t := range c.rooms.tasks.list(source) {
		if record := inbound[t.ID]; record != nil {
			record.TaskStatus, record.Error = t.Status, t.Error
		}
	}
	return records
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
