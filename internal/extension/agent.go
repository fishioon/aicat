package extension

import (
	"cmp"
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
	h.chooseInitialAgent()
	h.notifyRooms()
	return nil
}

func (h *Host) SetDefaultAgent(ctx context.Context, id string) error {
	return h.saveAgentSetting(ctx, id, func() error { return config.SetDefaultAgent(h.home, id) })
}

func (h *Host) SetAgentDefaultModel(ctx context.Context, id, model string) error {
	return h.saveAgentSetting(ctx, id, func() error {
		cfg, err := config.Load(h.home)
		if err != nil {
			return err
		}
		s := cfg.Extensions[id]
		automatic := ""
		if model != "" {
			if err := h.runner.ValidateModel(ctx, id, h.home, model); err != nil {
				return err
			}
		} else if pkg, ok := agentcatalog.Lookup(id); ok && pkg.ModelAPI != "" {
			s.AutoProvider = ""
			models := h.runner.Models(id, pkg.ModelAPI, s)
			if len(models) == 0 {
				return errors.New("没有可用模型")
			}
			automatic = agent.ModelProvider(models[0].Model)
		}
		return config.SetAgentSelection(h.home, id, s.Provider, model, automatic, false)
	})
}

func (h *Host) SetAgentProvider(ctx context.Context, id, provider string) error {
	return h.saveAgentSetting(ctx, id, func() error {
		cfg, err := config.Load(h.home)
		if err != nil {
			return err
		}
		s := cfg.Extensions[id]
		api := h.plugins.Statuses()[id].ModelAPI
		if api == "" {
			return errors.New("该 Agent 自行管理模型")
		}
		s.Provider = provider
		models := h.runner.Models(id, api, s)
		if len(models) == 0 && provider != "" {
			return errors.New("供应商没有可用的兼容模型")
		}
		current := cmp.Or(s.AutoProvider, agent.ModelProvider(s.DefaultModel))
		if len(models) > 0 && (current == "" || provider != "" && current != provider) {
			if _, native := agentcatalog.Lookup(id); native {
				s.DefaultModel = ""
				s.AutoProvider = agent.ModelProvider(models[0].Model)
			} else {
				s.DefaultModel = models[0].Model
				s.AutoProvider = ""
			}
		}
		return h.runner.ChangeProvider(id, func() error {
			return config.SetAgentSelection(h.home, id, provider, s.DefaultModel, s.AutoProvider, false)
		})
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
			if s.AccountEnabled == nil || slices.Contains(*s.AccountEnabled, m.Model) {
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
		return config.SetAccountModels(h.home, id, models)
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
	if p := h.accountProvider(id, s); p != nil && cmp.Or(s.AutoProvider, agent.ModelProvider(s.DefaultModel), s.Provider) == p.ID {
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
		if m.Model == s.DefaultModel || (s.DefaultModel == "" && s.AutoProvider != "" && m.IsDefault) {
			return api, "ready", models
		}
	}
	return api, "missing", models
}

// Persist the first working choice only. Losing access never redirects existing
// conversations to another Agent or billing source.
func (h *Host) chooseInitialAgent() {
	if h.ctx.Err() != nil {
		return
	}
	cfg, err := config.Load(h.home)
	if err != nil {
		return
	}
	packages := h.plugins.Statuses()
	selected := ""
	for _, it := range h.registered() {
		if it.PackageFormat != channelplugin.AgentFormat {
			continue
		}
		s := cfg.Extensions[it.ID]
		api, status, models := h.agentStatus(it.ID, packages[it.ID], s)
		if pkg, ok := agentcatalog.Lookup(it.ID); ok && api == pkg.ModelAPI && s.AutoProvider == "" && s.DefaultModel == "" && s.Provider == "" && len(models) > 0 {
			if err := config.SetAgentSelection(h.home, it.ID, "", "", agent.ModelProvider(models[0].Model), true); err != nil {
				slog.Warn("could not save initial provider", "err", err)
				continue
			}
			status = "ready"
		}
		if cfg.RoomDefaults.Agent != "" {
			continue
		}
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
	if pkg, ok := agentcatalog.Lookup(id); !ok || pkg.ProviderID == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(h.ctx, time.Minute)
		defer cancel()
		_ = h.runner.RefreshAccount(ctx, id)
	}()
}
