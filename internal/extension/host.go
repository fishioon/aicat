package extension

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"

	"github.com/fishioon/aicat/internal/agent"
	"github.com/fishioon/aicat/internal/channelplugin"
	"github.com/fishioon/aicat/internal/config"
	"github.com/fishioon/aicat/internal/messages"
	"github.com/fishioon/aicat/internal/scheduler"
)

type Extension struct {
	StatusMessages map[string]map[string]string `json:"statusMessages,omitempty"`
	CanSend        bool                         `json:"canSend"`
	PackageSource  string                       `json:"packageSource,omitempty"`
	PackageOrigin  string                       `json:"packageOrigin,omitempty"`
	PackageFormat  string                       `json:"packageFormat,omitempty"`
	ConfigFields   []channelplugin.Field        `json:"configFields"`
	ID             string                       `json:"id"`
	Package        string                       `json:"package"`
	Registry       string                       `json:"registry"`
	Version        string                       `json:"version"`
	Publisher      string                       `json:"publisher"`
	Name           string                       `json:"name"`
	Summary        string                       `json:"summary"`
	Lede           string                       `json:"lede"`
	Categories     []string                     `json:"categories"`
	NeedsTrust     bool                         `json:"needsTrust"`
	Restart        string                       `json:"restart,omitempty"`
}

type State struct {
	Extension
	CustomName       string                  `json:"customName,omitempty"`
	Enabling         bool                    `json:"enabling"`
	Enabled          bool                    `json:"enabled"`
	Installed        bool                    `json:"installed"`
	Builtin          bool                    `json:"builtin"`
	CanEnable        bool                    `json:"canEnable"`
	Ready            bool                    `json:"ready"`
	InstalledVersion string                  `json:"installedVersion"`
	UpdateAvailable  bool                    `json:"updateAvailable"`
	PackagePresent   bool                    `json:"packagePresent"`
	Operation        channelplugin.Operation `json:"operation"`
}

type Host struct {
	runner            *agent.Runner
	itemsMu           sync.RWMutex
	packageMu         sync.Mutex
	ctx               context.Context
	home              string
	plugins           *channelplugin.Store
	items             []*Item
	changed, activity func()
	roomsRevision     atomic.Uint64
}

type Item struct {
	Extension
	Run     func(context.Context)
	channel *messages.Channel
	on      atomic.Bool
	opening atomic.Pointer[context.CancelFunc]
	mu      sync.Mutex
	cancel  context.CancelFunc
	done    chan struct{}
}

func (it *Item) Enabled() bool { return it.on.Load() }

func New(ctx context.Context, home string, runner *agent.Runner, builtins []*Item) (*Host, error) {
	h := &Host{runner: runner, ctx: ctx, home: home, plugins: channelplugin.New(home)}
	for _, it := range builtins {
		if h.find(it.ID) != nil {
			return nil, fmt.Errorf("扩展 ID 重复：%s", it.ID)
		}
		h.items = append(h.items, it)
	}
	descriptors, err := h.plugins.Descriptors()
	if err != nil {
		return nil, err
	}
	cfg, err := config.Load(home)
	if err != nil {
		return nil, err
	}

	for _, ch := range cfg.HTTPChannels {
		if h.find(ch.ID) != nil {
			return nil, fmt.Errorf("扩展 ID 重复：%s", ch.ID)
		}
		h.items = append(h.items, h.newHTTPItem(ch))
	}
	for _, d := range descriptors {
		if it := h.find(d.ID); it != nil && it.PackageFormat == "http" {
			continue
		}
		if err := h.plugins.RefreshRuntime(d.ID); err != nil {
			return nil, fmt.Errorf("渠道兼容层更新失败：%w", err)
		}
		if err := h.addChannel(d); err != nil {
			return nil, err
		}
	}
	return h, nil
}

func (h *Host) find(id string) *Item {
	h.itemsMu.RLock()
	defer h.itemsMu.RUnlock()
	for _, it := range h.items {
		if it.ID == id {
			return it
		}
	}
	return nil
}

func (h *Host) registered() []*Item {
	h.itemsMu.RLock()
	defer h.itemsMu.RUnlock()
	return append([]*Item{}, h.items...)
}

func (h *Host) addChannel(d channelplugin.Descriptor) error {
	if h.find(d.ID) != nil {
		return fmt.Errorf("扩展 ID 重复：%s", d.ID)
	}
	ext := Extension{PackageSource: "registry", PackageFormat: d.Format, ID: d.ID, Name: d.Name, Summary: d.Summary, Lede: d.Summary, Categories: []string{"消息渠道"}, Registry: d.Registry, Package: d.Package, Version: d.Version, Publisher: d.Publisher}
	ch := messages.New(h.home, d, platformEndpoint(), h.runner, h.notifyChange, h.notifyRooms)
	ch.SetUniqueChecker(func(channelID, username string) error {
		return h.checkUniqueAccount(d.ID, channelID, username)
	})
	h.itemsMu.Lock()
	h.items = append(h.items, &Item{Extension: ext, channel: ch})
	h.itemsMu.Unlock()
	return nil
}

func (h *Host) newHTTPItem(c config.HTTPChannel) *Item {
	ext := Extension{
		PackageSource: "http",
		PackageFormat: "http",
		ID:            c.ID,
		Name:          c.Name,
		Summary:       "HTTP 消息源",
		Lede:          "通过 AICat HTTP 消息接口接入远程或本地消息服务。",
		Categories:    []string{"消息渠道"},
	}
	ch := messages.NewHTTP(h.home, c.ID, h.runner, h.notifyChange, h.notifyRooms)
	ch.SetUniqueChecker(func(channelID, username string) error {
		return h.checkUniqueAccount(c.ID, channelID, username)
	})
	return &Item{Extension: ext, channel: ch}
}

func (h *Host) RemoveHTTPChannel(id string) error {
	if !h.packageMu.TryLock() {
		return errors.New("扩展正在执行其他操作")
	}
	defer h.packageMu.Unlock()
	it := h.find(id)
	if it == nil || it.PackageFormat != "http" {
		return fmt.Errorf("没有这个 HTTP 消息渠道：%s", id)
	}
	if !it.mu.TryLock() {
		return errors.New("扩展正在执行其他操作")
	}
	defer it.mu.Unlock()
	if it.on.Load() {
		return errors.New("请先停用渠道再删除")
	}
	if err := config.SetExtensionEnabled(h.home, id, false); err != nil {
		return err
	}
	if err := it.channel.RemoveHTTPConfig(); err != nil {
		return err
	}
	h.itemsMu.Lock()
	kept := make([]*Item, 0, len(h.items))
	for _, existing := range h.items {
		if existing.ID != id {
			kept = append(kept, existing)
		}
	}
	h.items = kept
	h.itemsMu.Unlock()
	if d, ok := h.plugins.Descriptor(id); ok {
		if err := h.addChannel(d); err != nil {
			return err
		}
	}
	h.notifyChange()
	return nil
}

func (h *Host) Snapshot(cfg config.Config) ([]State, map[string]messages.State) {
	items, packages := h.registered(), h.plugins.Statuses()
	channels, out := make(map[string]messages.State), make([]State, 0, len(items))
	for _, it := range items {
		h.itemsMu.RLock()
		ext := it.Extension
		h.itemsMu.RUnlock()
		if it.Package == "" && it.channel == nil {
			out = append(out, State{Extension: ext, Enabled: it.on.Load(), Builtin: true, Installed: true, Ready: true, CanEnable: true})
			continue
		}
		if ext.PackageFormat == "http" {
			ext.CanSend = it.channel.CanSend()
			ch := it.channel.Snapshot(channelplugin.Status{Installed: true}, cfg.Extensions[it.ID])
			channels[it.ID] = ch
			customName := ext.Name
			ext.Name = cmp.Or(customName, ch.ServiceName, ext.ID)
			out = append(out, State{
				Extension: ext, CustomName: customName, Enabled: it.on.Load(), Enabling: it.opening.Load() != nil,
				Installed: true, Ready: ch.Validated, CanEnable: ch.Configured,
			})
			continue
		}
		d, ok := packages[it.ID]
		if ok {
			ext.Version, ext.Name, ext.Summary, ext.Lede, ext.PackageOrigin = d.Version, d.Name, d.Summary, d.Summary, d.Registry
			if d.Source != "" {
				ext.PackageOrigin = channelplugin.DisplaySource(d.Source)
				ext.PackageSource = "custom"
				if d.Version == "" {
					ext.PackageSource = "github"
					ext.Version = d.InstalledVersion
				}
			}
		}
		if ext.PackageFormat == "aicat" {
			ext.CanSend, ext.ConfigFields, ext.StatusMessages = it.channel.CanSend(), d.Manifest.Fields, d.Manifest.StatusMessages
		} else {
			ext.CanSend = true
		}
		ch := it.channel.Snapshot(d, cfg.Extensions[it.ID])
		channels[it.ID] = ch
		out = append(out, State{
			Extension: ext, Enabled: it.on.Load(), Enabling: it.opening.Load() != nil, Installed: d.Installed, Ready: ch.Validated,
			CanEnable: d.Installed && (ch.Validated || (ext.PackageFormat == "aicat" && ch.Configured)),
			Operation: h.plugins.Operation(it.ID), PackagePresent: d.Present, InstalledVersion: d.InstalledVersion,
			UpdateAvailable: d.Installed && (d.InstalledVersion != ext.Version || ext.PackageSource != "registry"),
		})
	}
	return out, channels
}

func (h *Host) Set(id string, on bool) error { return h.set(id, on, false, nil) }

func (h *Host) SetEnabled(id string, on bool, requireTrust func() error) error {
	return h.set(id, on, true, requireTrust)
}

func (h *Host) IsChannel(id string) bool {
	it := h.find(id)
	return it != nil && it.channel != nil
}

func (h *Host) CancelEnable(id string) {
	if it := h.find(id); it != nil {
		if cancel := it.opening.Swap(nil); cancel != nil {
			(*cancel)()
		}
	}
}

func (h *Host) ResumeHTTPLogin(id string) {
	if it := h.find(id); it != nil && it.PackageFormat == "http" {
		it.channel.ResumeHTTPLogin()
	}
}

func (h *Host) Enabled(id string) bool {
	it := h.find(id)
	return it != nil && it.on.Load()
}

func (h *Host) set(id string, on, persist bool, requireTrust func() error) error {
	it := h.find(id)
	if it == nil {
		return fmt.Errorf("没有这个扩展：%s", id)
	}
	if persist {
		if !it.mu.TryLock() {
			return errors.New("扩展正在执行其他操作")
		}
	} else {
		it.mu.Lock()
	}
	defer it.mu.Unlock()
	if on && persist && it.NeedsTrust {
		if err := requireTrust(); err != nil {
			return err
		}
	}
	if on && it.channel != nil && (persist || !it.on.Load()) {
		if it.PackageFormat == "aicat" {
			if !it.channel.Installed() {
				return errors.New("请先安装渠道插件")
			}
		} else if !it.channel.Validated() {
			return errors.New("请先完成消息渠道配置和验证")
		}
	}
	if on && persist && it.channel != nil && !it.on.Load() {
		return h.activateChannel(it)
	}
	if persist {
		if err := config.SetExtensionEnabled(h.home, it.ID, on); err != nil {
			return err
		}
	}
	if it.on.Swap(on) == on {
		return nil
	}
	if !on {
		it.stop()
	} else if it.channel != nil {
		it.start(h.ctx, func(ctx context.Context) { it.channel.Run(ctx, nil) })
	} else if it.Run != nil {
		it.start(h.ctx, it.Run)
	}
	return nil
}

func (h *Host) activateChannel(it *Item) error {
	opened := make(chan error, 1)
	it.start(h.ctx, func(ctx context.Context) {
		cancel := it.cancel
		it.opening.Store(&cancel)
		confirmed := false
		err := it.channel.Run(ctx, func(activate func() error) error {
			if it.opening.Swap(nil) == nil {
				return context.Canceled
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := config.SetExtensionEnabled(h.home, it.ID, true); err != nil {
				return err
			}
			it.on.Store(true)
			if err := activate(); err != nil {
				it.on.Store(false)
				return errors.Join(err, config.SetExtensionEnabled(h.home, it.ID, false))
			}
			confirmed = true
			opened <- nil
			return nil
		})
		if !confirmed {
			it.opening.Store(nil)
			opened <- err
		}
	})
	err := <-opened
	if err != nil {
		it.stop()
		if errors.Is(err, context.Canceled) {
			return nil
		}
	}
	return err
}

func (it *Item) start(ctx context.Context, run func(context.Context)) {
	ctx, it.cancel = context.WithCancel(ctx)
	it.done = make(chan struct{})
	go func() {
		defer close(it.done)
		run(ctx)
	}()
}

func (it *Item) stop() {
	if it.cancel != nil {
		it.cancel()
		<-it.done
		it.cancel, it.done = nil, nil
	}
}

func (h *Host) Close() {
	for _, it := range h.registered() {
		_ = h.Set(it.ID, false)
	}
}

func (h *Host) ReadConfig(id string) (map[string]any, error) {
	it := h.find(id)
	if it == nil || it.channel == nil {
		return nil, fmt.Errorf("扩展没有配置：%s", id)
	}
	return config.ReadExtension(h.home, id)
}

func (h *Host) RecentMessages(id string) ([]messages.Record, error) {
	if it := h.find(id); it != nil && it.channel != nil {
		return it.channel.RecentMessages(), nil
	}
	return nil, errors.New("没有这个消息渠道")
}

func (h *Host) notifyChange() {
	h.itemsMu.RLock()
	fn := h.changed
	h.itemsMu.RUnlock()
	if fn != nil {
		fn()
	}
}

func (h *Host) notifyRooms() {
	h.roomsRevision.Add(1)
	h.notifyActivity()
}

func (h *Host) notifyActivity() {
	h.itemsMu.RLock()
	fn := h.activity
	h.itemsMu.RUnlock()
	if fn != nil {
		fn()
	}
}

func (h *Host) RoomsRevision() uint64 { return h.roomsRevision.Load() }

func (h *Host) OnChange(fn, activity func()) {
	h.itemsMu.Lock()
	h.changed, h.activity = fn, activity
	h.itemsMu.Unlock()
	h.plugins.OnChange(fn)
}

func (h *Host) ConfigureMessageChannel(ctx context.Context, id string, account messages.AccountConfig) error {
	it := h.find(id)
	if it == nil || it.channel == nil {
		return fmt.Errorf("没有这个消息渠道：%s", id)
	}
	if !it.mu.TryLock() {
		return errors.New("扩展正在执行其他操作")
	}
	defer it.mu.Unlock()
	if it.on.Load() {
		return fmt.Errorf("请先停用扩展再修改账号")
	}
	return it.channel.Configure(ctx, account)
}

func (h *Host) Install(ctx context.Context, id string) error {
	return h.changePackage(ctx, id, h.plugins.Install)
}
func (h *Host) Update(ctx context.Context, id string) error {
	return h.changePackage(ctx, id, h.plugins.Update)
}
func (h *Host) Uninstall(ctx context.Context, id string) error {
	return h.changePackage(ctx, id, h.plugins.Uninstall)
}
func (h *Host) CancelInstallation(id string) error { return h.plugins.Cancel(id) }
func (h *Host) SourceInstallation() channelplugin.Operation {
	return h.plugins.Operation(channelplugin.SourceOperationID)
}
func (h *Host) CancelSourceInstallation() error {
	return h.plugins.Cancel(channelplugin.SourceOperationID)
}

func (h *Host) withHostCancel(ctx context.Context) (context.Context, func()) {
	opCtx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(h.ctx, cancel)
	return opCtx, func() { stop(); cancel() }
}

func (h *Host) changePackage(ctx context.Context, id string, op func(context.Context, string) error) error {
	it := h.find(id)
	if it == nil || it.Package == "" {
		return fmt.Errorf("没有可安装的渠道插件：%s", id)
	}
	if !it.mu.TryLock() {
		return fmt.Errorf("扩展正在执行其他操作")
	}
	defer it.mu.Unlock()
	if it.on.Load() {
		return fmt.Errorf("请先停用渠道插件")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := config.SetExtensionEnabled(h.home, id, false); err != nil {
		return err
	}
	opCtx, done := h.withHostCancel(ctx)
	defer done()
	err := op(opCtx, id)
	if err == nil {
		h.notifyRooms()
	}
	return err
}

func (h *Host) InstallSource(ctx context.Context, request channelplugin.SourceRequest) (string, error) {
	if !h.packageMu.TryLock() {
		return "", errors.New("正在登记其他渠道包")
	}
	defer h.packageMu.Unlock()
	var unlock func()
	defer func() {
		if unlock != nil {
			unlock()
		}
	}()
	opCtx, done := h.withHostCancel(ctx)
	defer done()
	d, err := h.plugins.InstallSource(opCtx, request, func(d channelplugin.Descriptor) error {
		if it := h.find(d.ID); it != nil {
			if it.Package == "" || it.Package != d.Package || it.PackageFormat != d.Format {
				return errors.New("扩展标识已被其他包或内置扩展占用")
			}
			if !it.mu.TryLock() {
				return errors.New("扩展正在执行其他操作")
			}
			unlock = it.mu.Unlock
			if it.on.Load() {
				return errors.New("请先停用渠道插件")
			}
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if h.find(d.ID) == nil {
		if err := h.addChannel(d); err != nil {
			return "", err
		}
	}
	h.notifyRooms()
	return d.ID, nil
}

func (h *Host) ScheduledRoomExists(_ context.Context, id string) error {
	_, err := messages.RoomIdentityByID(h.home, id)
	return err
}

func (h *Host) DeliverScheduled(ctx context.Context, id string, occurrence scheduler.Occurrence) error {
	room, err := messages.RoomIdentityByID(h.home, id)
	if err != nil {
		return err
	}
	it := h.find(room.Channel)
	if it == nil || !it.on.Load() {
		return errors.New("消息渠道未启用，跳过本次定时消息")
	}
	if it.channel == nil {
		return errors.New("消息渠道不支持定时消息")
	}
	return it.channel.ReceiveScheduled(ctx, room, occurrence)
}
