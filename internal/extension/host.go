package extension

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/fishioon/aicat/internal/agent"
	"github.com/fishioon/aicat/internal/channelplugin"
	"github.com/fishioon/aicat/internal/config"
	"github.com/fishioon/aicat/internal/messages"
	"github.com/fishioon/aicat/internal/scheduler"
)

type Extension struct {
	PluginID       string                       `json:"pluginId,omitempty"`
	ChannelID      string                       `json:"channelId,omitempty"`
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
}

type State struct {
	AgentHome     string               `json:"agentHome,omitempty"`
	IconImage     string               `json:"iconImage,omitempty"`
	Summaries     map[string]string    `json:"summaries,omitempty"`
	AgentStatus   string               `json:"agentStatus,omitempty"`
	NativeAccount *agent.NativeAccount `json:"nativeAccount,omitempty"`
	Models        []agent.Model        `json:"models,omitempty"`
	DefaultModel  string               `json:"defaultModel,omitempty"`
	ModelAPI      string               `json:"modelApi,omitempty"`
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
	processes         messages.ProcessPool
	items             []*Item
	changed, activity func()
	roomsRevision     atomic.Uint64
}

type Item struct {
	Extension
	channel     *messages.Channel
	on          atomic.Bool
	opening     atomic.Pointer[context.CancelFunc]
	loginCancel atomic.Pointer[context.CancelFunc]
	mu          sync.Mutex
	cancel      context.CancelFunc
	done        chan struct{}
}

func New(ctx context.Context, home string, runner *agent.Runner, builtins []*Item) (*Host, error) {
	h := &Host{runner: runner, ctx: ctx, home: home, plugins: channelplugin.New(home)}
	if runner != nil {
		h.plugins = runner.Plugins()
	}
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

	for _, section := range cfg.Extensions {
		if section.Channel != nil {
			h.items = append(h.items, h.accountItem(*section.Channel))
		}
	}
	for _, d := range descriptors {
		if err := h.plugins.RefreshRuntime(d.ID); err != nil {
			h.Close()
			return nil, fmt.Errorf("渠道兼容层更新失败：%w", err)
		}
		if err := h.addPackage(d); err != nil {
			h.Close()
			return nil, err
		}
	}
	if runner != nil {
		runner.OnModelsChanged(h.ModelsChanged)
		h.initializeModels()
		for id, s := range cfg.Extensions {
			if s.AccountSession != "" && h.plugins.Statuses()[id].Installed {
				h.checkAccount(id, s)
			}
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

func (h *Host) findAccount(channel, accountID string) *Item {
	h.itemsMu.RLock()
	defer h.itemsMu.RUnlock()
	for _, it := range h.items {
		if it.on.Load() && it.channel != nil && it.channel.Account.ID == channel && accountID != "" && it.channel.AccountID() == accountID {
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

func (h *Host) addPackage(d channelplugin.Descriptor) error {
	ext := Extension{PackageSource: "registry", PackageFormat: d.Format, ID: d.ID, Name: d.Name, Summary: d.Summary, Lede: d.Summary, Categories: []string{"消息渠道"}, Registry: d.Registry, Package: d.Package, Version: d.Version, Publisher: d.Publisher}
	ext.PluginID = d.ID
	item := &Item{Extension: ext}
	if h.find(d.ID) != nil {
		return fmt.Errorf("扩展 ID 重复：%s", d.ID)
	}
	if d.Format == channelplugin.AgentFormat {
		item.Categories = []string{"Agent"}
	} else {
		item.channel = messages.New(h.home, config.Channel{PluginID: d.ID}, h.runner, h.notifyChange, h.notifyRooms)
	}
	h.itemsMu.Lock()
	h.items = append(h.items, item)
	h.itemsMu.Unlock()
	return nil
}

func (h *Host) removeItem(id string) {
	h.itemsMu.Lock()
	h.items = slices.DeleteFunc(h.items, func(it *Item) bool { return it.ID == id })
	h.itemsMu.Unlock()
}

func (h *Host) Snapshot(cfg config.Config) ([]State, map[string]messages.State) {
	items, packages := h.registered(), h.plugins.Statuses()
	channels, out := make(map[string]messages.State), make([]State, 0, len(items))
	for _, it := range items {
		h.itemsMu.RLock()
		ext := it.Extension
		h.itemsMu.RUnlock()
		if ext.Package == "" && it.channel == nil {
			out = append(out, State{Extension: ext, Enabled: it.on.Load(), Builtin: true, Installed: true, Ready: true, CanEnable: true})
			continue
		}
		if ext.PackageFormat == "http" {
			ext.CanSend = it.channel.CanSend()
			ch := it.channel.Snapshot(channelplugin.Status{Installed: true}, cfg)
			channels[it.ID] = ch
			customName := ext.Name
			ext.Name = cmp.Or(customName, ch.ServiceName, ext.ID)
			out = append(out, State{
				Extension: ext, CustomName: customName, Enabled: it.on.Load(), Enabling: it.opening.Load() != nil,
				Installed: true, Ready: ch.Validated, CanEnable: ch.Configured,
			})
			continue
		}
		d, ok := packages[ext.PluginID]
		if ext.PackageSource == "managed" {
			ch := it.channel.Snapshot(d, cfg)
			channels[it.ID] = ch
			ext.Name = cmp.Or(d.Name, ext.PluginID)
			if ch.AccountID != "" {
				ext.Name += " · " + ch.AccountID
			}
			ext.Package = d.Package
			ext.ConfigFields = d.Manifest.Fields
			ext.StatusMessages = d.Manifest.StatusMessages
			ext.CanSend = it.channel.CanSend()
			out = append(out, State{Extension: ext, Enabled: it.on.Load(), Enabling: it.opening.Load() != nil, Installed: d.Installed, Ready: ch.Validated, CanEnable: ch.Configured})
			continue
		}
		if ok {
			ext.Registry = d.DownloadRegistry(cfg.NPMRegistry)
			ext.Version, ext.Name, ext.Summary, ext.Lede, ext.PackageOrigin = d.Version, d.Name, d.Summary, d.Summary, ext.Registry
			if d.Source != "" {
				ext.PackageOrigin = channelplugin.DisplaySource(d.Source)
				ext.PackageSource = "custom"
				if d.Version == "" {
					ext.PackageSource = "github"
					ext.Version = d.InstalledVersion
				}
			}
		}
		if ext.PackageFormat == channelplugin.AgentFormat {
			settings := cfg.Extensions[it.ID]
			account := h.runner.NativeAccount(it.ID, settings)
			api, status, models := h.agentStatus(it.ID, d, settings, account)
			var home string
			if d.ACP != nil && d.Installed {
				home = d.ACP.Home(h.home, it.ID, api)
			}
			out = append(out, State{AgentHome: home, Extension: ext, IconImage: d.Manifest.Icon, Summaries: d.Manifest.Summaries, DefaultModel: settings.DefaultModel, ModelAPI: api, Models: models, NativeAccount: account,
				Installed: d.Installed, Ready: status == "ready", AgentStatus: status, InstalledVersion: d.InstalledVersion, PackagePresent: d.Present,
				Operation:       h.plugins.Operation(it.ID),
				UpdateAvailable: d.Installed && (ext.PackageSource != "registry" || (ext.Version != "" && ext.Version != d.InstalledVersion))})
			continue
		}
		if ext.PackageFormat == "aicat" {
			ext.ChannelID = d.Manifest.ChannelID
			ext.CanSend, ext.ConfigFields, ext.StatusMessages = it.channel.CanSend(), d.Manifest.Fields, d.Manifest.StatusMessages
		} else {
			ext.CanSend = true
		}
		ch := messages.State{Phase: "stopped"}
		channels[it.ID] = ch
		out = append(out, State{
			Extension: ext, Enabled: it.on.Load(), Enabling: it.opening.Load() != nil, Installed: d.Installed, Ready: ch.Validated,
			CanEnable: false,
			Operation: h.plugins.Operation(it.ID), PackagePresent: d.Present, InstalledVersion: d.InstalledVersion,
			UpdateAvailable: d.Installed && (d.InstalledVersion != ext.Version || ext.PackageSource != "registry"),
		})
	}
	return out, channels
}

func (h *Host) Set(id string, on bool) error { return h.set(id, on, false) }

func (h *Host) SetEnabled(id string, on bool) error {
	return h.set(id, on, true)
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

func (h *Host) ChannelWebURL(ctx context.Context, id string) (string, error) {
	it := h.find(id)
	if it == nil || it.channel == nil || !it.on.Load() {
		return "", errors.New("当前渠道无法打开网页")
	}
	return it.channel.WebURL(ctx)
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

func (h *Host) set(id string, on, persist bool) error {
	it := h.find(id)
	if it == nil {
		return fmt.Errorf("没有这个扩展：%s", id)
	}
	if it.PackageFormat == channelplugin.AgentFormat {
		if persist {
			return errors.New("请在会话中选择 Agent")
		}
		return nil
	}
	if persist {
		if !it.mu.TryLock() {
			return errors.New("扩展正在执行其他操作")
		}
	} else {
		it.mu.Lock()
	}
	defer it.mu.Unlock()
	if on && it.channel != nil && (persist || !it.on.Load()) {
		if it.channel.Account.ID == "" {
			return errors.New("请先添加渠道账号")
		}
		if it.PackageFormat == "aicat" {
			if !it.channel.Installed() {
				return errors.New("请先安装渠道插件")
			}
		}
	}
	if on && it.channel != nil && h.find(id) != it {
		return errors.New("渠道已变化")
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
	if err := messages.CloseRoomDB(h.home); err != nil {
		slog.Error("close Room database", "error", err)
	}
}

func (h *Host) ReadConfig(id string) (map[string]any, error) {
	it := h.find(id)
	if it == nil || it.channel == nil {
		return nil, fmt.Errorf("扩展没有配置：%s", id)
	}
	return config.ReadExtension(h.home, id)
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

func (h *Host) packageActive(id string) bool {
	for _, it := range h.registered() {
		if it.PluginID == id && it.PackageFormat == "aicat" && (it.on.Load() || it.opening.Load() != nil) {
			return true
		}
	}
	return false
}

func (h *Host) Install(ctx context.Context, id string) error {
	return h.changePackage(ctx, id, "install", h.plugins.Install)
}

func (h *Host) agentInstalled(id string, reload, selectFirst bool) error {
	if h.runner != nil {
		if reload {
			h.runner.Reload(id)
		}
		h.initializeModels()
		if cfg, err := config.Load(h.home); err == nil {
			h.checkAccount(id, cfg.Extensions[id])
		}
	}
	if selectFirst {
		return config.SetInitialAgent(h.home, id)
	}
	return nil
}

func (h *Host) LatestAgentVersion(ctx context.Context, id string) (string, error) {
	cfg, err := config.Load(h.home)
	if err != nil {
		return "", err
	}
	s := h.plugins.Statuses()[id]
	s.Registry = s.DownloadRegistry(cfg.NPMRegistry)
	return s.LatestAgentVersion(ctx)
}

func (h *Host) Update(ctx context.Context, id string) error {
	return h.changePackage(ctx, id, "update", h.plugins.Update)
}
func (h *Host) Uninstall(ctx context.Context, id string) error {
	return h.changePackage(ctx, id, "uninstall", func(ctx context.Context, id string) error {
		if err := h.plugins.Uninstall(ctx, id); err != nil {
			return err
		}
		if _, ok := h.plugins.Descriptor(id); !ok {
			h.removeItem(id)
		}
		return nil
	})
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

func (h *Host) changePackage(ctx context.Context, id, action string, op func(context.Context, string) error) error {
	it := h.find(id)
	if it == nil || it.Package == "" {
		return fmt.Errorf("没有可安装的插件：%s", id)
	}
	if !it.mu.TryLock() {
		return fmt.Errorf("扩展正在执行其他操作")
	}
	defer it.mu.Unlock()
	if h.packageActive(id) {
		return fmt.Errorf("请先停用渠道插件")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if it.PackageFormat != channelplugin.AgentFormat {
		if err := config.SetExtensionEnabled(h.home, id, false); err != nil {
			return err
		}
	}
	opCtx, done := h.withHostCancel(ctx)
	defer done()
	var err error
	if it.PackageFormat == channelplugin.AgentFormat && h.runner != nil && action == "uninstall" {
		cfg, loadErr := config.Load(h.home)
		if loadErr != nil {
			return loadErr
		}
		if a := h.runner.NativeAccount(id, cfg.Extensions[id]); a != nil && a.Linked {
			if err := h.runner.AgentAccount(opCtx, id, "logout", nil); err != nil {
				return err
			}
		}
		err = h.runner.UninstallAgent(id, func() error { return op(opCtx, id) })
	} else {
		err = op(opCtx, id)
	}
	if err == nil && it.PackageFormat == channelplugin.AgentFormat && action != "uninstall" {
		changed := action == "update" && !h.plugins.Operation(id).Unchanged
		err = h.agentInstalled(id, changed, action == "install")
	}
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
			if h.packageActive(d.ID) {
				return errors.New("请先停用渠道插件")
			}
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if h.find(d.ID) == nil {
		if err := h.addPackage(d); err != nil {
			return "", err
		}
	}
	if d.Format == channelplugin.AgentFormat {
		if err := h.agentInstalled(d.ID, true, true); err != nil {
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
	it := h.findAccount(room.Channel, room.AccountID)
	if it == nil || !it.on.Load() {
		return errors.New("消息渠道未启用，跳过本次定时消息")
	}
	if it.channel == nil {
		return errors.New("消息渠道不支持定时消息")
	}
	return it.channel.ReceiveScheduled(ctx, room, occurrence)
}
