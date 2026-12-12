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
	if id == "" {
		cfg, err := config.Load(home)
		if err != nil {
			return nil, err
		}
		return agent.ListModels(ctx, home, cfg.MessageExecution, cfg.RoomDefaults.Settings().Agent, home)
	}
	room, err := loadRoom(home, id)
	if err != nil {
		return nil, err
	}
	return agent.ListModels(ctx, home, room.cfg.MessageExecution, room.settings.Agent, filepath.Join(home, "rooms", id))
}

func (p RoomPatch) checkModel(ctx context.Context, home, id string, pin bool) (string, error) {
	room, err := loadRoom(home, id)
	if err != nil {
		return "", err
	}
	current := room.settings
	next := p.apply(current)
	if err := next.Validate(); err != nil {
		return "", err
	}
	if !pin && (next.Agent != config.DefaultMessageAgent || next.Agent == current.Agent && next.Model == current.Model) {
		return current.Agent, nil
	}
	models, err := agent.ListModels(ctx, home, room.cfg.MessageExecution, next.Agent, filepath.Join(home, "rooms", id))
	if err != nil {
		return "", err
	}
	if slices.ContainsFunc(models, func(m agent.Model) bool { return m.Model == next.Model }) {
		return current.Agent, nil
	}
	if pin {
		return "", errors.New("model is unavailable; use an exact model ID from rooms_models_list")
	}
	return "", errors.New("模型不可用，请选择 aicat 中已启用的供应商模型")
}

func SetRoomModel(ctx context.Context, home, id, model string) error {
	if model == "" {
		return errors.New("model is required; use an exact model ID from rooms_models_list")
	}
	patch := RoomPatch{RoomTemplate: config.RoomTemplate{Model: &model}}
	return patch.save(ctx, home, id, true)
}
