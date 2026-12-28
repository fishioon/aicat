package extension

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"time"

	"github.com/fishioon/aicat-plugins/plugins/deepseek"
	"github.com/fishioon/aicat/internal/agent"
	"github.com/fishioon/aicat/internal/channelplugin"
	"github.com/fishioon/aicat/internal/config"
	"github.com/fishioon/aicat/internal/extension/codex"
)

func NewAgentRunner(options agent.Options) *agent.Runner {
	return agent.New(options, nativeDrivers())
}

func nativeDrivers() map[string]agent.Definition {
	return map[string]agent.Definition{
		codex.ID:    codex.Definition(),
		deepseek.ID: {ConfigureGateway: deepseek.Configure},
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
	h.initializeModels()
	h.notifyRooms()
	return nil
}

func (h *Host) SetDefaultAgent(ctx context.Context, id string) error {
	return h.saveAgentSetting(ctx, id, func() error { return config.SetDefaultAgent(h.home, id) })
}

func (h *Host) SetAgentDefaultModel(ctx context.Context, id, model string) error {
	return h.saveAgentSetting(ctx, id, func() error {
		if err := h.runner.ValidateModel(ctx, id, h.home, model); err != nil {
			return err
		}
		return config.SetAgentModel(h.home, id, model, false)
	})
}

func (h *Host) AgentAccount(ctx context.Context, id, action string, open func(string) error) error {
	return h.withAccountOperation(ctx, id, func(ctx context.Context) error {
		if action == "refresh" {
			return h.runner.RefreshAccount(ctx, id)
		}
		return h.runner.AgentAccount(ctx, id, action, open)
	})
}

func (h *Host) CancelAgentLogin(id string) {
	if it := h.find(id); it != nil {
		if cancel := it.loginCancel.Load(); cancel != nil {
			(*cancel)()
		}
	}
}

// The picker and first-time selection use the same model list and readiness checks.
func (h *Host) agentStatus(id string, d channelplugin.Status, s config.Extension, account *agent.NativeAccount) (string, string, []agent.Model) {
	api := d.ACP.ModelAPI(s, d.ModelAPI)
	if !d.Installed {
		return api, "", nil
	}
	var models []agent.Model
	if api == "" {
		var checked bool
		models, checked = h.runner.Discovered(id)
		if !checked {
			return api, "unchecked", nil
		}
	} else {
		models = h.runner.Models(id, api, s)
		if account != nil && agent.ModelProvider(s.DefaultModel) == account.ID {
			if account.Checking {
				return api, "checking", models
			}
			if !account.Available {
				return api, "account", models
			}
		}
	}
	if len(models) == 0 {
		return api, "models", models
	}
	if (api == "" && s.DefaultModel == "") || slices.ContainsFunc(models, func(m agent.Model) bool { return m.Model == s.DefaultModel }) {
		return api, "ready", models
	}
	if api == "" {
		models = nil
	}
	return api, "missing", models
}

// Discovery fills missing defaults. Only an explicit Agent install selects a global Agent.
func (h *Host) initializeModels() {
	if h.ctx.Err() != nil || h.runner == nil {
		return
	}
	cfg, err := config.Load(h.home)
	if err != nil {
		return
	}
	for id, pkg := range h.plugins.Statuses() {
		if !pkg.Installed || pkg.Format != channelplugin.AgentFormat {
			continue
		}
		s := cfg.Extensions[id]
		if s.DefaultModel != "" {
			continue
		}
		account := h.runner.NativeAccount(id, s)
		if account != nil && account.Checking {
			continue
		}
		_, _, models := h.agentStatus(id, pkg, s, account)
		if len(models) == 0 {
			continue
		}
		if err := config.SetAgentModel(h.home, id, models[0].Model, true); err != nil {
			slog.Warn("could not initialize Agent model", "agent", id, "err", err)
		}
	}
}

func (h *Host) ModelsChanged() {
	h.initializeModels()
	h.notifyRooms()
	h.notifyChange()
}

// Refresh only previously linked native accounts.
func (h *Host) checkAccount(id string, settings config.Extension) {
	if a := h.runner.NativeAccount(id, settings); a == nil || !a.Linked {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(h.ctx, time.Minute)
		defer cancel()
		_ = h.runner.RefreshAccount(ctx, id)
	}()
}

func (h *Host) SetACPSource(ctx context.Context, id string, gateway bool) error {
	return h.saveAgentSetting(ctx, id, func() error { return h.runner.SetACPSource(id, gateway) })
}

func (h *Host) ACPAccount(ctx context.Context, id, action, revision string) (out agent.ACPAuth, err error) {
	err = h.withAccountOperation(ctx, id, func(ctx context.Context) error {
		var e error
		out, e = h.runner.ACPAccount(ctx, id, action, revision)
		return e
	})
	return out, err
}

func (h *Host) withAccountOperation(ctx context.Context, id string, fn func(context.Context) error) error {
	return h.saveAgentSetting(ctx, id, func() error {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		defer cancel()
		stop := context.AfterFunc(h.ctx, cancel)
		defer stop()
		it := h.find(id)
		it.loginCancel.Store(&cancel)
		defer it.loginCancel.Store(nil)
		if err := fn(ctx); err != nil {
			return err
		}
		return ctx.Err()
	})
}
