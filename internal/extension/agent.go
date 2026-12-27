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
	"github.com/fishioon/aicat/internal/extension/agy"
	"github.com/fishioon/aicat/internal/extension/claude"
	"github.com/fishioon/aicat/internal/extension/codex"
	"github.com/fishioon/aicat/internal/extension/workbuddy"
)

func NewAgentRunner(options agent.Options) *agent.Runner {
	return agent.New(options, nativeDrivers())
}

func nativeDrivers() map[string]agent.Definition {
	return map[string]agent.Definition{
		codex.ID:     codex.Definition(),
		workbuddy.ID: workbuddy.Definition(),
		claude.ID:    claude.Definition(),
		agy.ID:       agy.Definition(),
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

type AccountProvider struct {
	ID       string        `json:"id"`
	Name     string        `json:"name"`
	APIs     []string      `json:"apis"`
	Listed   bool          `json:"listed"`
	Linked   bool          `json:"linked"`
	Checking bool          `json:"checking"`
	Models   []agent.Model `json:"models"`
	Enabled  []string      `json:"enabled"`
}

func (h *Host) accountProvider(id string, s config.Extension) *AccountProvider {
	pkg, ok := agentcatalog.Lookup(id)
	if !ok || pkg.ProviderID == "" {
		return nil
	}
	p := &AccountProvider{
		ID: pkg.ProviderID, Name: pkg.ProviderName, APIs: pkg.ProviderAPIs,
		Linked: s.AccountSession != "", Listed: s.AccountSession != "" && s.AccountShared,
		Models: []agent.Model{}, Enabled: []string{},
	}
	if p.Linked {
		models, checked := h.runner.Discovered(id)
		p.Checking = !checked
		for _, m := range models {
			p.Models = append(p.Models, m)
			if !s.AccountShared || !slices.Contains(s.AccountDisabled, m.Model) {
				p.Enabled = append(p.Enabled, m.Model)
			}
		}
	}
	return p
}

func (h *Host) SetAccountModels(ctx context.Context, id string, models []string) error {
	return h.saveAgentSetting(ctx, id, func() error {
		cfg, err := config.Load(h.home)
		if err != nil {
			return err
		}
		p := h.accountProvider(id, cfg.Extensions[id])
		if p != nil && p.Linked && !p.Listed {
			return errors.New("请先加入供应商")
		}
		if p == nil || len(p.Models) == 0 {
			return agent.ErrSignInRequired
		}
		for _, model := range models {
			if !slices.ContainsFunc(p.Models, func(m agent.Model) bool { return m.Model == model }) {
				return errors.New("未知账号模型")
			}
		}
		var disabled []string
		for _, missing := range cfg.Extensions[id].AccountDisabled {
			if !slices.ContainsFunc(p.Models, func(m agent.Model) bool { return m.Model == missing }) {
				disabled = append(disabled, missing)
			}
		}
		for _, m := range p.Models {
			if !slices.Contains(models, m.Model) {
				disabled = append(disabled, m.Model)
			}
		}
		return config.SetAccountDisabled(h.home, id, disabled)
	})
}

func (h *Host) ProviderAccount(ctx context.Context, id, action string, open func(string) error) error {
	if pkg, ok := agentcatalog.Lookup(id); !ok || pkg.ProviderID == "" {
		return errors.New("该扩展不提供账号登录")
	}
	return h.saveAgentSetting(ctx, id, func() error {
		if action == "add" || action == "remove" {
			if action == "add" {
				if err := h.runner.RefreshAccount(ctx, id); err != nil {
					return err
				}
			}
			return config.SetAccountShared(h.home, id, action == "add")
		}
		ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		defer cancel()
		stop := context.AfterFunc(h.ctx, cancel)
		defer stop()
		it := h.find(id)
		it.loginCancel.Store(&cancel)
		defer it.loginCancel.Store(nil)
		if action == "refresh" {
			return h.runner.RefreshAccount(ctx, id)
		}
		return h.runner.ProviderAccount(ctx, id, action, open)
	})
}

func (h *Host) CancelProviderLogin(id string) {
	if it := h.find(id); it != nil {
		if cancel := it.loginCancel.Load(); cancel != nil {
			(*cancel)()
		}
	}
}

func (h *Host) agentStatus(id string, d channelplugin.Status, s config.Extension) (string, string, []agent.Model) {
	api := d.ModelAPI
	if !d.Installed {
		return api, "", nil
	}
	if api == "" {
		models, checked := h.runner.Discovered(id)
		if !checked {
			return api, "unchecked", nil
		}
		if len(models) == 0 {
			return api, "models", nil
		}
		if s.DefaultModel != "" && !slices.ContainsFunc(models, func(m agent.Model) bool { return m.Model == s.DefaultModel }) {
			return api, "missing", nil
		}
		return api, "ready", nil
	}
	models := h.runner.Models(id, api, s)
	if p := h.accountProvider(id, s); p != nil && agent.ModelProvider(s.DefaultModel) == p.ID {
		if p.Checking {
			return api, "checking", models
		}
		if len(p.Models) == 0 {
			return api, "account", models
		}
	}
	if len(models) == 0 {
		return api, "models", models
	}
	for _, m := range models {
		if m.Model == s.DefaultModel {
			return api, "ready", models
		}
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
		models, checked := h.runner.Discovered(id)
		if pkg.ModelAPI != "" {
			if s.AccountSession != "" && !checked {
				continue
			}
			models = h.runner.Models(id, pkg.ModelAPI, s)
		}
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

// Probe only trusted, previously connected accounts. Never start an arbitrary
// third-party Agent on installation or during app startup.
func (h *Host) checkAccount(id string, settings config.Extension) {
	if h.runner == nil || settings.AccountSession == "" {
		return
	}
	if pkg, ok := agentcatalog.Lookup(id); !ok || pkg.ProviderID == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(h.ctx, time.Minute)
		defer cancel()
		_ = h.runner.RefreshAccount(ctx, id)
	}()
}
