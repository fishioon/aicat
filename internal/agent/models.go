package agent

import (
	"cmp"
	"context"
	"errors"
	"slices"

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
	return r.listModels(ctx, id, cmd, workspace)
}

func (r *Runner) listModels(ctx context.Context, id string, cmd Command, workspace string) ([]Model, error) {
	if cmd.ModelAPI != "" {
		if r.options.Providers == nil {
			return nil, errors.New("未配置模型供应商")
		}
		return ProviderModels(r.options.Providers.ChatModels(cmd.ModelAPI)), nil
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
