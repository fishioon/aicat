package messages

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/fishioon/aicat/internal/agent"
	"github.com/fishioon/aicat/internal/channelhost"
	"github.com/fishioon/aicat/internal/channelplugin"
	"github.com/fishioon/aicat/internal/config"
)

type Channel struct {
	home, id, endpoint string
	host               *channelhost.Manager
	mu                 sync.Mutex
	sendMu             sync.Mutex
	imageMu            sync.Mutex
	state              State
	account            *channelhost.Account
	onChange           func()
	dispatcher         *Dispatcher
	rooms              *roomStore
	runner             *agent.Runner
	failures           chan channelFailure
	inbox              *Inbox
	manifest           *channelplugin.Manifest
}

func New(home, id, endpoint string, runner *agent.Runner) *Channel {
	rooms := newRoomStore(home, id)
	return &Channel{
		home: home, id: id, endpoint: endpoint, host: channelhost.New(home), runner: runner,
		rooms: rooms, inbox: &Inbox{rooms: rooms},
		state: State{Phase: "stopped", Records: []Record{}},
	}
}

func (c *Channel) OnChange(fn func()) { c.mu.Lock(); c.onChange = fn; c.mu.Unlock() }
func (c *Channel) changed() {
	c.mu.Lock()
	fn := c.onChange
	c.mu.Unlock()
	if fn != nil {
		fn()
	}
}
func (c *Channel) credentialPath() string { return filepath.Join(c.home, "credentials", c.id+".json") }
func (c *Channel) credentials() (AccountConfig, error) {
	account, err := c.readAccount()
	if os.IsNotExist(err) && c.nativePackage() {
		return AccountConfig{AccountID: "local"}, nil
	}
	return account, err
}

func (c *Channel) readAccount() (AccountConfig, error) {
	var config AccountConfig
	b, err := os.ReadFile(c.credentialPath())
	if err == nil {
		err = json.Unmarshal(b, &config)
	}
	return config, err
}

func (c *Channel) RoomDir() string { return filepath.Join(c.home, "rooms") }

func (c *Channel) Snapshot(pkg channelplugin.Status, cfg config.Extension) State {
	c.mu.Lock()
	s := c.state
	active := c.manifest
	s.Records = append([]Record{}, s.Records...)
	c.mu.Unlock()
	s.RoomDir = c.RoomDir()
	account, err := c.readAccount()
	if os.IsNotExist(err) && pkg.Format == "aicat" {
		account, err = AccountConfig{AccountID: "local"}, nil
	}
	if err == nil {
		s.AccountID = account.AccountID
		s.Configured = account.AccountID != "" && account.Secret != ""
	}
	if pkg.Format == "aicat" {
		s.Validated = pkg.Installed && err == nil && validateNativeSettings(pkg.Manifest, mergedSettings(cfg.Values, account), false) == nil
		s.Configured = s.Validated
		settings, _ := cfg.Values["settings"].(map[string]any)
		source, self := c.nativeIdentity(active, settings)
		if self != "" {
			s.AccountID = self
		}
		s.Tasks = c.rooms.tasks.list(source)
	} else {
		s.Validated = pkg.Installed && c.validationMatches()
		s.Tasks = c.rooms.tasks.list(c.accountSource(s.AccountID))
	}
	return s
}

func (c *Channel) Configure(account AccountConfig) error {
	if c.nativePackage() {
		return c.configureNative(account.Values)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.account != nil || c.state.Phase == "connecting" {
		return errors.New("请先停用扩展再修改账号")
	}
	account.AccountID = strings.TrimSpace(account.AccountID)
	account.Secret = strings.TrimSpace(account.Secret)
	if account.AccountID == "" || len(account.AccountID) > 256 || strings.ContainsAny(account.AccountID, "\r\n") || len(account.Secret) > 4096 {
		return errors.New("请填写有效的 Bot ID 和 Secret")
	}
	if account.Secret == "" {
		old, err := c.credentials()
		if err != nil || old.AccountID != account.AccountID {
			return errors.New("首次配置或更换 Bot ID 时需要填写 Secret")
		}
		account.Secret = old.Secret
	}
	if account.Secret == "" {
		return errors.New("请填写 Secret")
	}
	if err := writeJSON(c.credentialPath(), account); err != nil {
		return err
	}
	c.state.Phase = "stopped"
	c.state.Error = ""
	c.state.Records = []Record{}
	return nil
}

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
	manifest := c.manifest
	c.mu.Unlock()

	var dispatcher *Dispatcher
	startDispatcher := func() {
		dispatcher = newDispatcher(ctx, c)
		c.mu.Lock()
		c.dispatcher = dispatcher
		c.mu.Unlock()
		go dispatcher.Run()
	}
	dynamic := manifest != nil && manifest.HasOpenConfiguration()
	if !dynamic {
		startDispatcher()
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
		if err != nil || credentials.AccountID == "" || (credentials.Secret == "" && !c.nativePackage()) {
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
		configuration := map[string]any{}
		if c.nativePackage() {
			var current channelplugin.Manifest
			current, configuration, err = c.nativeValues()
			if err == nil && !dynamic {
				err = validateNativeSettings(current, configuration, false)
			}
			if err != nil {
				c.status("unconfigured", err.Error())
				return err
			}
		}
		a, err := c.open(ctx, credentials, manifest, configuration, first != nil)
		if err == nil {
			if dispatcher == nil {
				startDispatcher()
			}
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
				select {
				case <-ctx.Done():
				case <-a.Done():
				case failure = <-c.failures:
				}
				err = errors.New(failure.message)
			}
			c.host.Close(a)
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

func (c *Channel) open(ctx context.Context, credentials AccountConfig, manifest *channelplugin.Manifest, configuration map[string]any, userInitiated bool) (*channelhost.Account, error) {
	nativeContext, err := c.nativeContext()
	if err != nil {
		return nil, err
	}
	source := c.source(credentials.AccountID)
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
	openCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	account, err := c.host.Open(openCtx, binding, func(raw json.RawMessage, batch bool) (any, error) {
		return c.receive(source, directory, raw, batch)
	}, c.status)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		c.host.Close(account)
		return nil, err
	}
	if account.OpenValues != nil {
		previous := source
		if userInitiated {
			previous = ""
		}
		source, err = c.bindOpenConfiguration(*manifest, configuration, account.OpenValues, previous)
		if err != nil {
			c.host.Close(account)
			return nil, err
		}
		directory = filepath.Join(c.home, "state", c.id, digest([]byte(c.id)), "attachments", digest([]byte(source)))
		account.Source, account.AttachmentDirectory = source, directory
		account.OpenValues = nil
	}
	return account, nil
}

func (c *Channel) source(identity string) string {
	if c.nativePackage() {
		source, _ := c.configuredIdentity()
		return source
	}
	return c.accountSource(identity)
}

func (c *Channel) accountSource(identity string) string {
	return "aicat-channel://" + c.id + "/" + digest([]byte(identity))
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
		return map[string]string{"source": source, "id": request.ID, "status": "accepted"}, nil
	}
	var event Event
	if len(raw) > MaxEventBytes || json.Unmarshal(raw, &event) != nil || event.Source != source {
		return nil, errors.New("无效渠道消息")
	}
	if event.Type == PresentationUpdated || event.Type == presentationsUpdated {
		if err := c.inbox.updatePresentations(source, raw); err != nil {
			return nil, err
		}
		c.changed()
		return map[string]string{"source": source, "id": event.ID, "status": "accepted"}, nil
	}
	if event.Type == DefaultsUpdated {
		if err := c.updateDefaults(source, raw); err != nil {
			return nil, err
		}
		c.changed()
		return map[string]string{"source": source, "id": event.ID, "status": "accepted"}, nil
	}
	records, err := c.receiveEvents(source, attachmentDirectory, []Event{event}, "")
	if err != nil {
		if errors.Is(err, channelhost.ErrInvalidAttachment) {
			return nil, err
		}
		c.mu.Lock()
		c.state.Error = "Room 消息保存失败，等待重试"
		c.mu.Unlock()
		c.changed()
		return nil, err
	}
	c.mu.Lock()
	recovered := c.state.Error == "Room 消息保存失败，等待重试"
	if recovered {
		c.state.Error = ""
	}
	c.mu.Unlock()
	if recovered {
		c.changed()
	}
	return map[string]string{"source": records[0].Event.Source, "id": records[0].Event.ID, "status": "accepted"}, nil
}
func (c *Channel) Receive(ctx context.Context, event Event) (Record, error) {
	if err := ctx.Err(); err != nil {
		return Record{}, err
	}
	credentials, err := c.credentials()
	if err != nil {
		return Record{}, err
	}
	records, err := c.receiveEvents(c.source(credentials.AccountID), "", []Event{event}, "")
	if err != nil {
		return Record{}, err
	}
	return records[0], nil
}

func (c *Channel) receiveEvents(source, attachmentDirectory string, events []Event, batch string) ([]Record, error) {
	c.mu.Lock()
	d := c.dispatcher
	c.mu.Unlock()
	records, err := c.inbox.receiveAndDispatch(source, attachmentDirectory, events, d, batch)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	recent := records
	if len(recent) > 50 {
		recent = recent[len(recent)-50:]
	}
	c.state.Records = append(c.state.Records, recent...)
	if len(c.state.Records) > 50 {
		c.state.Records = c.state.Records[len(c.state.Records)-50:]
	}
	c.mu.Unlock()
	c.changed()
	return records, nil
}
func (c *Channel) ReadRoom(ctx context.Context, room string) (map[string]any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	credentials, err := c.credentials()
	if err != nil {
		return nil, err
	}
	source := c.source(credentials.AccountID)
	return c.inbox.Room(source, room)
}

func (c *Channel) Installed() bool {
	_, err := channelplugin.New(c.home).Entry(c.id)
	return err == nil
}
func (c *Channel) validationKey() string {
	raw, err := os.ReadFile(c.credentialPath())
	if err != nil {
		return ""
	}
	installed, err := channelplugin.New(c.home).Current(c.id)
	if err != nil {
		return ""
	}
	return digest(append(raw, []byte("\x00"+installed.Version+"\x00"+c.endpoint)...))
}
func (c *Channel) Validated() bool {
	if c.nativePackage() {
		return c.validateNative(false) == nil
	}
	return c.Installed() && c.validationMatches()
}

func (c *Channel) validationMatches() bool {
	raw, err := os.ReadFile(c.credentialPath() + ".validated")
	return err == nil && string(raw) == c.validationKey()
}
func (c *Channel) Validate(ctx context.Context) error {
	if c.nativePackage() {
		return c.validateNative(true)
	}
	account, err := c.credentials()
	if err != nil {
		return err
	}
	key := c.validationKey()
	if err = c.host.Validate(ctx, c.id, account.AccountID, account.Secret, c.endpoint); err != nil {
		_ = os.Remove(c.credentialPath() + ".validated")
		c.mu.Lock()
		c.state.Error = err.Error()
		c.mu.Unlock()
		return err
	}
	if err = os.WriteFile(c.credentialPath()+".validated", []byte(key), 0600); err != nil {
		return err
	}
	c.mu.Lock()
	c.state.Error = ""
	c.mu.Unlock()
	return nil
}
