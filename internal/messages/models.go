package messages

import (
	"context"
	"errors"
	"path/filepath"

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
	settings, err := store.settingsFor(record, cfg)
	if err != nil {
		return nil, err
	}
	return agent.ListModels(ctx, home, cfg.MessageExecution, settings.Agent, filepath.Join(home, "rooms", id))
}

func (s *roomStore) settingsFor(record RoomRecord, cfg config.Config) (config.RoomSettings, error) {
	base, err := s.channelSettings(record.Source, cfg.RoomDefaults.Settings())
	if err != nil {
		return config.RoomSettings{}, err
	}
	return effectiveRoomSettings(base, record.Settings)
}

func SetRoomModel(ctx context.Context, home, id, model string) error {
	if model == "" {
		return errors.New("model is required; use an exact model ID from rooms_models_list")
	}
	patch := RoomPatch{RoomTemplate: config.RoomTemplate{Model: &model}}
	return patch.save(ctx, home, id, true)
}
