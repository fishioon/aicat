package agent

import (
	"context"
	"github.com/fishioon/aicat/internal/config"
	"github.com/fishioon/aicat/internal/provider"
)

type Model struct {
	Model       string `json:"model"`
	DisplayName string `json:"displayName"`
	IsDefault   bool   `json:"isDefault"`
}

func providerModels(store *provider.Store) []Model {
	models := []Model{}
	for _, m := range store.ResponsesModels() {
		name := m.Name
		if name == "" {
			name = m.ID
		}
		models = append(models, Model{Model: m.Provider + "/" + m.ID, DisplayName: m.ProviderName + " / " + name})
	}
	return models
}

func ListModels(ctx context.Context, home string, execution config.MessageExecution, id, workspace string) ([]Model, error) {
	if id == config.DefaultMessageAgent {
		store, err := provider.Open(home)
		if err != nil {
			return nil, err
		}
		return providerModels(store), nil
	}
	cmd, err := execution.ACPCommand(id)
	if err != nil {
		return nil, err
	}
	s, err := openACP(ctx, cmd, Options{}, RoomSession{Workspace: workspace}, "")
	if err != nil {
		return nil, err
	}
	defer s.Close()
	return s.selection.models, nil
}
