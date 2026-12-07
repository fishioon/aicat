package messages

import (
	"context"
	"errors"
	"slices"

	"github.com/fishioon/aicat/internal/agent"
	"github.com/fishioon/aicat/internal/config"
)

func ListRoomModels(ctx context.Context, home string) ([]agent.Model, error) {
	cfg, err := config.Load(home)
	if err != nil {
		return nil, err
	}
	runner := agent.New()
	defer runner.Close()
	return runner.Models(ctx, cfg.MessageExecution.CodexBinary, home)
}

func SetRoomModel(ctx context.Context, home, id, model string) error {
	identity, err := readRoomIdentity(home, id)
	if err != nil {
		return err
	}
	if model == "" {
		return errors.New("model is required; use an exact model ID from rooms_models_list")
	}
	models, err := ListRoomModels(ctx, home)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(models, func(item agent.Model) bool { return item.Model == model }) {
		return errors.New("model is unavailable; use an exact model ID from rooms_models_list")
	}
	_, err = newRoomStore(home, identity.Channel).updateRecord(id, func(record *RoomRecord) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if record.Settings == nil {
			record.Settings = &roomOverrides{}
		}
		record.Settings.Model = &model
		return nil
	})
	return err
}
