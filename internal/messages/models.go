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
	identity, err := readRoomIdentity(home, id)
	if err != nil {
		return nil, err
	}
	settings, err := newRoomStore(home, identity.Channel).readSettings(id)
	if err != nil {
		return nil, err
	}
	return agent.ListModels(ctx, home, cfg.MessageExecution, settings.Agent, filepath.Join(home, "rooms", id))
}

func SetRoomModel(ctx context.Context, home, id, model string) error {
	identity, err := readRoomIdentity(home, id)
	if err != nil {
		return err
	}
	if model == "" {
		return errors.New("model is required; use an exact model ID from rooms_models_list")
	}
	store := newRoomStore(home, identity.Channel)
	settings, err := store.readSettings(id)
	if err != nil {
		return err
	}
	cfg, err := config.Load(home)
	if err != nil {
		return err
	}
	models, err := agent.ListModels(ctx, home, cfg.MessageExecution, settings.Agent, filepath.Join(home, "rooms", id))
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(models, func(item agent.Model) bool { return item.Model == model }) {
		return errors.New("model is unavailable; use an exact model ID from rooms_models_list")
	}
	_, err = store.updateRecord(id, func(record *RoomRecord) error {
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
		if current.Agent != settings.Agent {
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
	return err
}
