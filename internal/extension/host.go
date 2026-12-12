package extension

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"

	"github.com/fishioon/aicat/internal/agent"
	"github.com/fishioon/aicat/internal/channelplugin"
	"github.com/fishioon/aicat/internal/config"
	"github.com/fishioon/aicat/internal/messages"
)

// Host holds the registered extensions and turns them on and off.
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

// Item is one registration. Only the host changes its enabled state.
type Item struct {
	Extension
	Run     func(context.Context)
	channel *messages.Channel
	on      atomic.Bool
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
	for _, descriptor := range descriptors {
		if err := h.plugins.RefreshRuntime(descriptor.ID); err != nil {
			return nil, fmt.Errorf("渠道兼容层更新失败：%w", err)
		}
		if err := h.addChannel(descriptor); err != nil {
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

// State is a registered extension and whether it is on.
type State struct {
	Extension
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

// Snapshot builds both desktop views from the same validated packages.
func (h *Host) Snapshot(cfg config.Config) ([]State, map[string]messages.State) {
	items := h.registered()
	packages := h.plugins.Statuses()
	channels := make(map[string]messages.State)
	out := make([]State, 0, len(items))
	for _, it := range items {
		descriptor := it.Extension
		if it.Package == "" {
			out = append(out, State{Extension: descriptor, Enabled: it.on.Load(), Builtin: true, Installed: true, Ready: true, CanEnable: true})
			continue
		}
		d, ok := packages[it.ID]
		if ok {
			descriptor.Version = d.Version
			descriptor.Name, descriptor.Summary, descriptor.Lede = d.Name, d.Summary, d.Summary
			descriptor.PackageOrigin = d.Registry
			if d.Source != "" {
				descriptor.PackageOrigin = channelplugin.DisplaySource(d.Source)
				if source, err := channelplugin.ParseSource(d.Source, d.Reference); err == nil {
					descriptor.PackageSource = source.Kind
				}
			}
		}
		if descriptor.PackageFormat == "aicat" {
			descriptor.CanSend = d.Manifest.Capabilities.Send
			descriptor.AutomaticSetup = d.Manifest.HasOpenConfiguration()
			descriptor.ConfigFields = d.Manifest.Fields
			descriptor.StatusMessages = d.Manifest.StatusMessages
		} else {
			descriptor.CanSend = true
		}
		channel := it.channel.Snapshot(d, cfg.Extensions[it.ID])
		channels[it.ID] = channel
		out = append(out, State{
			Extension: descriptor, Enabled: it.on.Load(), Installed: d.Installed, Ready: channel.Validated,
			CanEnable: d.Installed && (descriptor.PackageFormat == "aicat" || channel.Validated),
			Operation: h.plugins.Operation(it.ID), PackagePresent: d.Present,
			InstalledVersion: d.InstalledVersion,
			UpdateAvailable:  d.Installed && (d.InstalledVersion != descriptor.Version || descriptor.PackageSource != "registry"),
		})
	}
	return out, channels
}

// Set turns an extension on or off. Turning one off stops its background work
// and waits for it.
func (h *Host) Set(id string, on bool) error {
	return h.set(id, on, false, nil)
}

func (h *Host) Enabled(id string) bool {
	it := h.find(id)
	return it != nil && it.on.Load()
}

func (h *Host) SetEnabled(id string, on bool, requireTrust func() error) error {
	return h.set(id, on, true, requireTrust)
}

func (h *Host) set(id string, on, persist bool, requireTrust func() error) error {
	it := h.find(id)
	if it == nil {
		return fmt.Errorf("没有这个扩展：%s", id)
	}
	it.mu.Lock()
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

// Only a user-initiated channel start waits for the first account binding.
func (h *Host) activateChannel(it *Item) error {
	opened := make(chan error, 1)
	it.start(h.ctx, func(ctx context.Context) {
		confirmed := false
		err := it.channel.Run(ctx, func(activate func() error) error {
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
			opened <- err
		}
	})
	err := <-opened
	if err != nil {
		it.stop()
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

// Close turns every extension off.
func (h *Host) Close() {
	for _, it := range h.registered() {
		_ = h.Set(it.ID, false)
	}
}

func (h *Host) RecentMessages(id string) ([]messages.Record, error) {
	it := h.find(id)
	if it == nil || it.channel == nil {
		return nil, errors.New("没有这个消息渠道")
	}
	return it.channel.RecentMessages(), nil
}

func (h *Host) MessageLogDir(id string) (string, error) {
	it := h.find(id)
	if it == nil || it.channel == nil {
		return "", errors.New("没有这个消息渠道")
	}
	return it.channel.RoomDir(), nil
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

func (h *Host) RecordRevisions() map[string]uint64 {
	h.itemsMu.RLock()
	defer h.itemsMu.RUnlock()
	revisions := make(map[string]uint64)
	for _, it := range h.items {
		if it.channel != nil {
			revisions[it.ID] = it.channel.RecordsRevision()
		}
	}
	return revisions
}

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
	it.mu.Lock()
	defer it.mu.Unlock()
	if it.on.Load() {
		return fmt.Errorf("请先停用扩展再修改账号")
	}
	return it.channel.Configure(ctx, account)
}

func (h *Host) SendMessage(ctx context.Context, channel string, event messages.Event) (messages.Receipt, error) {
	it := h.find(channel)
	if it == nil || it.channel == nil || !it.on.Load() {
		return messages.Receipt{}, fmt.Errorf("消息渠道未启用")
	}
	if !it.channel.CanSend() {
		return messages.Receipt{}, fmt.Errorf("这个渠道不支持外部发送")
	}
	source, err := it.channel.BoundSource()
	if err != nil {
		return messages.Receipt{}, err
	}
	receipt, err := it.channel.Deliver(ctx, source, event, func() error {
		if !it.on.Load() {
			return fmt.Errorf("消息渠道已停用")
		}
		return nil
	})
	if err == nil {
		h.notifyActivity()
	}
	return receipt, err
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

func (h *Host) changePackage(ctx context.Context, id string, operation func(context.Context, string) error) error {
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
	operationCtx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(h.ctx, cancel)
	defer func() { stop(); cancel() }()
	err := operation(operationCtx, id)
	if err == nil {
		h.notifyRooms()
	}
	return err
}
