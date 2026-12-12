package messages

import (
	"context"
	"errors"
	"path/filepath"
	"slices"

	"github.com/fishioon/aicat/internal/agent"
	"github.com/fishioon/aicat/internal/config"
)

func ListRoomModels(ctx context.Context, home, id string) ([]agent.Model, error) {
	cfg, err := config.Load(home)
	if err != nil {
		return nil, err
	}
	if id == "" {
		return agent.ListModels(ctx, home, cfg.MessageExecution, cfg.RoomDefaults.Settings().Agent, home)
	}
	record, err := readRoomRecord(home, id)
	if err != nil {
		return nil, err
	}
	store := newRoomStore(home, record.Channel)
	models, _, err := store.listModels(ctx, record, cfg)
	return models, err
}

func (s *roomStore) listModels(ctx context.Context, record RoomRecord, cfg config.Config) ([]agent.Model, string, error) {
	base, err := s.channelSettings(record.Source, cfg.RoomDefaults.Settings())
	if err != nil {
		return nil, "", err
	}
	settings, err := effectiveRoomSettings(base, record.Settings)
	if err != nil {
		return nil, "", err
	}
	models, err := agent.ListModels(ctx, s.home, cfg.MessageExecution, settings.Agent, filepath.Join(s.home, "rooms", record.ID))
	return models, settings.Agent, err
}

func SetRoomModel(ctx context.Context, home, id, model string) error {
	record, err := readRoomRecord(home, id)
	if err != nil {
		return err
	}
	if model == "" {
		return errors.New("model is required; use an exact model ID from rooms_models_list")
	}
	cfg, err := config.Load(home)
	if err != nil {
		return err
	}
	store := newRoomStore(home, record.Channel)
	models, selectedAgent, err := store.listModels(ctx, record, cfg)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(models, func(item agent.Model) bool { return item.Model == model }) {
		return errors.New("model is unavailable; use an exact model ID from rooms_models_list")
	}
	return store.updateRecord(id, func(record *RoomRecord) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		defaults, err := store.defaultSettings(record.Source)
		if err != nil {
			return err
		}
		current, err := effectiveRoomSettings(defaults, record.Settings)
		if err != nil {
			return err
		}
		if current.Agent != selectedAgent {
			return errors.New("Room Agent 已更改，请重新选择模型")
		}
		if record.Settings == nil {
			record.Settings = &roomOverrides{}
		}
		record.Settings.Model = &model
		if current.Agent != config.DefaultMessageAgent {
			record.Settings.Agent = &current.Agent
		}
		return nil
	})
}
