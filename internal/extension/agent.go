package extension

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"time"

	"github.com/fishioon/aicat/internal/agent"
	"github.com/fishioon/aicat/internal/channelplugin"
	"github.com/fishioon/aicat/internal/config"
	"github.com/fishioon/aicat/internal/extension/agentcatalog"
	"github.com/fishioon/aicat/internal/extension/codex"
)

func NewAgentRunner(options agent.Options) *agent.Runner {
	return agent.New(options, nativeDrivers())
}

func nativeDrivers() map[string]agent.Definition {
	return map[string]agent.Definition{
		codex.ID: codex.Definition(),
	}
}

func (h *Host) saveAgentSetting(ctx context.Context, id string, save func() error) error {
	it := h.find(id)
	if it == nil || it.PackageFormat != channelplugin.AgentFormat {
		return errors.New("请选择已安装的 Agent")
	}
	if !it.mu.TryLock() {
		return errors.New("扩展正在执行其他操作")
	}
	defer it.mu.Unlock()
	if _, err := h.plugins.ResolveAgent(id); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := save(); err != nil {
		return err
	}
	h.chooseInitialAgent()
	h.notifyRooms()
	return nil
}

func (h *Host) SetDefaultAgent(ctx context.Context, id string) error {
	return h.saveAgentSetting(ctx, id, func() error { return config.SetDefaultAgent(h.home, id) })
}

func (h *Host) SetAgentDefaultModel(ctx context.Context, id, model string) error {
	return h.saveAgentSetting(ctx, id, func() error {
		if model != "" {
			if err := h.runner.ValidateModel(ctx, id, h.home, model); err != nil {
				return err
			}
		}
		return config.SetAgentDefaultModel(h.home, id, model)
	})
}

func (h *Host) SetAgentSource(ctx context.Context, id, source string, open func(string) error) error {
	return h.saveAgentSetting(ctx, id, func() error {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		defer cancel()
		stop := context.AfterFunc(h.ctx, cancel)
		defer stop()
		it := h.find(id)
		it.loginCancel.Store(&cancel)
		defer it.loginCancel.Store(nil)
		return h.runner.SetSource(ctx, id, source, open)
	})
}

func (h *Host) CancelAgentLogin(id string) {
	if it := h.find(id); it != nil {
		if cancel := it.loginCancel.Load(); cancel != nil {
			(*cancel)()
		}
	}
}

// Agent status is computed without invoking a CLI in the desktop snapshot.
func (h *Host) agentStatus(id string, d channelplugin.Status, settings config.Extension) (string, string) {
	api := d.ModelAPI
	if settings.AccountSession != "" {
		api = ""
	}
	if !d.Installed {
		return api, ""
	}
	pkg, _ := agentcatalog.Lookup(id)
	if pkg.SupportsAccount && settings.AccountSession == "" && settings.DefaultModel == "" && !settings.AutoProvider {
		return api, "setup"
	}
	models, checked := h.runner.AvailableModels(id, api)
	switch {
	case !checked:
		if settings.AccountSession != "" {
			return api, "checking"
		}
		return api, "unchecked"
	case len(models) == 0:
		if settings.AccountSession != "" {
			return api, "account"
		}
		return api, "models"
	case settings.ActiveModel() != "":
		if !slices.ContainsFunc(models, func(m agent.Model) bool { return m.Model == settings.ActiveModel() }) {
			return api, "missing"
		}
	case api != "" && !settings.AutoProvider:
		return api, "missing"
	}
	return api, "ready"
}

// Persist the first working choice only. Losing access never redirects existing
// conversations to another Agent or billing source.
func (h *Host) chooseInitialAgent() {
	if h.ctx.Err() != nil {
		return
	}
	cfg, err := config.Load(h.home)
	if err != nil || cfg.RoomDefaults.Agent != "" {
		return
	}
	packages := h.plugins.Statuses()
	selected := ""
	for _, it := range h.registered() {
		if it.PackageFormat != channelplugin.AgentFormat {
			continue
		}
		_, status := h.agentStatus(it.ID, packages[it.ID], cfg.Extensions[it.ID])
		if status == "ready" && (selected == "" || it.ID == config.DefaultMessageAgent) {
			selected = it.ID
		}
	}
	if selected != "" {
		if err := config.SetInitialAgent(h.home, selected); err != nil {
			slog.Warn("could not save initial Agent", "err", err)
		}
	}
}

func (h *Host) ModelsChanged() {
	h.chooseInitialAgent()
	h.notifyRooms()
	h.notifyChange()
}

// Probe only trusted, previously connected accounts. Never start an arbitrary
// third-party Agent on installation or during app startup.
func (h *Host) checkAccount(id string, settings config.Extension) {
	if h.runner == nil || settings.AccountSession == "" {
		return
	}
	if pkg, ok := agentcatalog.Lookup(id); !ok || !pkg.SupportsAccount {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(h.ctx, time.Minute)
		defer cancel()
		_, _ = h.runner.ListModels(ctx, id, h.home)
	}()
}
