package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
)

type acpModelOption struct {
	Value   string
	Name    string
	Options []acpModelOption
}

type acpSessionResult struct {
	SessionID     string
	ConfigOptions []struct {
		ID, Type, Category string
		CurrentValue       json.RawMessage
		Options            []acpModelOption
	}
	Models struct {
		CurrentModelID  string
		AvailableModels []struct{ ModelID, Name string }
	}
}

type acpModelSelection struct {
	configID string
	current  string
	models   []Model
}

func (res acpSessionResult) modelSelection() acpModelSelection {
	result := acpModelSelection{models: []Model{}}
	for _, opt := range res.ConfigOptions {
		if opt.Type != "select" || (opt.Category != "model" && opt.ID != "model") {
			continue
		}
		result.configID = opt.ID
		_ = json.Unmarshal(opt.CurrentValue, &result.current)
		for _, group := range opt.Options {
			options := group.Options
			if options == nil {
				options = []acpModelOption{group}
			}
			for _, item := range options {
				if item.Value != "" {
					result.models = append(result.models, Model{item.Value, item.Name, item.Value == result.current})
				}
			}
		}
		return result
	}
	result.current = res.Models.CurrentModelID
	for _, m := range res.Models.AvailableModels {
		result.models = append(result.models, Model{m.ModelID, m.Name, m.ModelID == result.current})
	}
	return result
}

func (s *acpSession) setModel(ctx context.Context, model string) error {
	if model == s.selection.current {
		return nil
	}
	if !slices.ContainsFunc(s.selection.models, func(m Model) bool { return m.Model == model }) {
		return fmt.Errorf("Agent 无法选择模型 %q", model)
	}
	method := "session/set_model"
	params := map[string]string{"sessionId": s.id, "modelId": model}
	if s.selection.configID != "" {
		method = "session/set_config_option"
		params = map[string]string{"sessionId": s.id, "configId": s.selection.configID, "value": model}
	}
	_, err := s.client.request(ctx, method, params)
	return err
}
