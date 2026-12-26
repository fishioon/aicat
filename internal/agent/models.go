package agent

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/fishioon/aicat/internal/config"
	"github.com/fishioon/aicat/internal/extension/agentcatalog"
	"github.com/fishioon/aicat/internal/provider"
)

type Model struct {
	Model       string `json:"model"`
	DisplayName string `json:"displayName"`
	IsDefault   bool   `json:"isDefault"`
}

// ProviderModels keeps native catalogs, Room tools and selectors in sync.
func ProviderModels(chat []provider.ChatModel) []Model {
	models := make([]Model, len(chat))
	for i, m := range chat {
		name := cmp.Or(m.Name, m.ID)
		models[i] = Model{Model: m.Provider + "/" + m.ID, DisplayName: name + " · " + cmp.Or(m.ProviderName, m.Provider)}
	}
	return labelModels(models)
}

func labelModels(models []Model) []Model {
	counts := make(map[string]int, len(models))
	for i, m := range models {
		models[i].DisplayName = cmp.Or(m.DisplayName, m.Model)
		counts[models[i].DisplayName]++
	}
	for i, m := range models {
		if counts[m.DisplayName] > 1 {
			models[i].DisplayName += " (" + m.Model + ")"
		}
	}
	return models
}

// ModelLister discovers models for Agents that manage their own model source.
// The workspace may be the application home or a specific Room.
type ModelLister interface {
	ListModels(context.Context, Command, string) ([]Model, error)
}

func (r *Runner) ListModels(ctx context.Context, id, workspace string) ([]Model, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if r == nil {
		return nil, errors.New("Agent 未启动")
	}
	release := r.acquire(id)
	if release == nil {
		return nil, errChanging
	}
	defer release()
	cmd, err := resolveCommand(r.options.Home, id)
	if err != nil {
		return nil, err
	}
	models, err := r.listModels(ctx, id, cmd, workspace)
	// A third-party ACP catalog can be specific to one Room. Only the
	// extension-level discovery should affect its global readiness.
	if cmd.ModelAPI == "" && workspace == r.options.Home && !errors.Is(ctx.Err(), context.Canceled) {
		r.rememberModels(id, models)
	}
	return models, err
}

func (r *Runner) listModels(ctx context.Context, id string, cmd Command, workspace string) ([]Model, error) {
	if cmd.ModelAPI != "" {
		return r.Models(id, cmd.ModelAPI, cmd.Settings), nil
	}
	driver, _, err := r.driver(id, cmd)
	if err != nil {
		return nil, err
	}
	lister, ok := driver.(ModelLister)
	if !ok {
		return nil, errors.New("该 Agent 不支持查询模型列表")
	}
	models, err := lister.ListModels(ctx, cmd, workspace)
	if err != nil {
		return nil, err
	}
	// A Room may override IsDefault. Keep a driver's cached models intact.
	return labelModels(slices.Clone(models)), nil
}

func (r *Runner) ValidateModel(ctx context.Context, id, workspace, model string) error {
	models, err := r.ListModels(ctx, id, workspace)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(models, func(m Model) bool { return m.Model == model }) {
		return errors.New("模型不可用，请选择已启用且兼容的对话模型")
	}
	return nil
}

// Models builds the same scoped catalog for the desktop, Room tools and
// execution. The owning Agent always uses its own native account driver.
func (r *Runner) Models(id, api string, s config.Extension) []Model {
	if r == nil {
		return nil
	}
	pkg, native := agentcatalog.Lookup(id)
	var models []Model
	if s.AccountSession != "" && pkg.ProviderID != "" && (s.Provider == "" || s.Provider == pkg.ProviderID) {
		account, _ := r.Discovered(id)
		for _, m := range account {
			if s.AccountEnabled != nil && !slices.Contains(*s.AccountEnabled, m.Model) {
				continue
			}
			m.DisplayName = cmp.Or(m.DisplayName, m.Model) + " · " + pkg.ProviderName
			m.Model = pkg.ProviderID + "/" + m.Model
			models = append(models, m)
		}
	}
	if r.options.Providers != nil {
		for _, m := range ProviderModels(r.options.Providers.ChatModels(api)) {
			if s.Provider == "" || ModelProvider(m.Model) == s.Provider {
				models = append(models, m)
			}
		}
	}
	if api != "" {
		for _, m := range r.SharedModels(api) {
			if m.Provider != pkg.ProviderID && (s.Provider == "" || s.Provider == m.Provider) {
				models = append(models, Model{Model: m.Provider + "/" + m.ID, DisplayName: m.Name + " · " + m.ProviderName})
			}
		}
	}
	if native && api == pkg.ModelAPI && len(models) > 0 {
		source := cmp.Or(s.AutoProvider, s.Provider, ModelProvider(models[0].Model))
		best := -1
		for i, m := range models {
			if ModelProvider(m.Model) == source && (best < 0 || m.IsDefault) {
				best = i
			}
			models[i].IsDefault = false
		}
		if best >= 0 {
			models[best].IsDefault = true
		}
	}
	return labelModels(models)
}

func ModelProvider(model string) string {
	id, _, _ := strings.Cut(model, "/")
	return id
}

func (r *Runner) Discovered(id string) ([]Model, bool) {
	if r == nil {
		return nil, false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	models, checked := r.discovered[id]
	return slices.Clone(models), checked
}

func (r *Runner) ResolveModelDefaults(cfg *config.Config) {
	if r == nil {
		return
	}
	for _, pkg := range agentcatalog.Packages() {
		s := cfg.Extensions[pkg.ID]
		if s.AutoProvider == "" || s.DefaultModel != "" {
			continue
		}
		for _, m := range r.Models(pkg.ID, pkg.ModelAPI, s) {
			if m.IsDefault {
				s.DefaultModel = m.Model
				cfg.Extensions[pkg.ID] = s
				break
			}
		}
	}
}

func (r *Runner) OnModelsChanged(fn func()) { r.modelsChanged.Subscribe(fn) }

func (r *Runner) rememberModels(id string, models []Model) {
	r.mu.Lock()
	old, checked := r.discovered[id]
	changed := !checked || !slices.Equal(old, models)
	if changed {
		r.discovered[id] = slices.Clone(models)
	}
	r.mu.Unlock()
	if changed {
		r.modelsChanged.Notify()
	}
}
