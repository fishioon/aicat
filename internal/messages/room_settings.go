package messages

import (
	"context"
	"errors"
	"maps"
	"path/filepath"
	"slices"

	"github.com/fishioon/aicat/internal/agent"
	"github.com/fishioon/aicat/internal/config"
)

type roomOverrides struct {
	Name      *string               `json:"name,omitempty"`
	Automatic *bool                 `json:"automatic,omitempty"`
	Prompt    *string               `json:"prompt,omitempty"`
	Agent     *string               `json:"agent,omitempty"`
	Model     *string               `json:"model,omitempty"`
	Context   *map[string]string    `json:"context,omitempty"`
	Trigger   *roomTriggerOverrides `json:"trigger,omitempty"`
}

type roomTriggerOverrides struct {
	Chat      *bool                 `json:"chat,omitempty"`
	Proactive *bool                 `json:"proactive,omitempty"`
	Regex     *roomPatternOverrides `json:"regex,omitempty"`
	Self      *roomPatternOverrides `json:"self,omitempty"`
}

type roomPatternOverrides struct {
	Enabled *bool   `json:"enabled,omitempty"`
	Pattern *string `json:"pattern,omitempty"`
}

func (s *roomStore) readSettings(id string) (config.RoomSettings, error) {
	record, err := readRoomRecord(s.home, id)
	if err != nil {
		return config.RoomSettings{}, err
	}
	settings, err := s.defaultSettings(record.Source)
	if err != nil {
		return config.RoomSettings{}, err
	}
	return effectiveRoomSettings(settings, record.Settings)
}

func effectiveRoomSettings(settings config.RoomSettings, overrides *roomOverrides) (config.RoomSettings, error) {
	if overrides != nil {
		applyRoomOverrides(&settings, *overrides)
	}
	if err := settings.Validate(); err != nil {
		return config.RoomSettings{}, err
	}
	return settings, nil
}

func UpdateRoomSettings(ctx context.Context, home, id string, settings config.RoomSettings) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	record, err := readRoomRecord(home, id)
	if err != nil {
		return err
	}
	if err := settings.Validate(); err != nil {
		return err
	}
	cfg, err := config.Load(home)
	if err != nil {
		return err
	}
	store := newRoomStore(home, record.Channel)
	defaults, err := store.channelSettings(record.Source, cfg.RoomDefaults.Settings())
	if err != nil {
		return err
	}
	current, err := effectiveRoomSettings(defaults, record.Settings)
	if err != nil {
		return err
	}
	if settings.Agent == "" {
		settings.Agent = current.Agent
	}
	if settings.Agent != config.DefaultMessageAgent {
		if _, err = cfg.MessageExecution.ACPCommand(settings.Agent); err != nil {
			return err
		}
	}
	if settings.Agent == config.DefaultMessageAgent && settings.Model != "" && (settings.Agent != current.Agent || settings.Model != current.Model) {
		models, err := agent.ListModels(ctx, home, cfg.MessageExecution, settings.Agent, filepath.Join(home, "rooms", id))
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(models, func(m agent.Model) bool { return m.Model == settings.Model }) {
			return errors.New("模型不可用，请选择 aicat 中已启用的供应商模型")
		}
	}
	overrides := diffRoomOverrides(defaults, settings)
	return store.updateRecord(id, func(record *RoomRecord) error {
		record.Settings = overrides
		return nil
	})
}

func applyOverride[T any](target *T, value *T) {
	if value != nil {
		*target = *value
	}
}

func applyRoomOverrides(settings *config.RoomSettings, overrides roomOverrides) {
	applyOverride(&settings.Name, overrides.Name)
	applyOverride(&settings.Automatic, overrides.Automatic)
	applyOverride(&settings.Prompt, overrides.Prompt)
	if overrides.Agent != nil && settings.Agent != *overrides.Agent {
		settings.Agent = *overrides.Agent
		settings.Model = ""
	}
	if overrides.Model != nil && (overrides.Agent != nil || settings.Agent == config.DefaultMessageAgent) {
		settings.Model = *overrides.Model
	}
	if overrides.Context != nil {
		settings.Context = cloneStringMap(*overrides.Context)
	}
	if overrides.Trigger != nil {
		applyOverride(&settings.Trigger.Chat.Enabled, overrides.Trigger.Chat)
		applyOverride(&settings.Trigger.Proactive.Enabled, overrides.Trigger.Proactive)
		applyPatternOverrides(&settings.Trigger.Regex, overrides.Trigger.Regex)
		applyPatternOverrides(&settings.Trigger.Self, overrides.Trigger.Self)
	}
}

func diffRoomOverrides(defaults, settings config.RoomSettings) *roomOverrides {
	result := roomOverrides{}
	result.Name = changed(defaults.Name, settings.Name)
	result.Automatic = changed(defaults.Automatic, settings.Automatic)
	result.Prompt = changed(defaults.Prompt, settings.Prompt)
	result.Agent = changed(defaults.Agent, settings.Agent)
	if result.Agent != nil {
		defaults.Model = ""
	}
	result.Model = changed(defaults.Model, settings.Model)
	if result.Model != nil {
		result.Agent = &settings.Agent
	}
	if !maps.Equal(defaults.Context, settings.Context) {
		context := cloneStringMap(settings.Context)
		result.Context = &context
	}
	result.Trigger = diffRoomTrigger(defaults.Trigger, settings.Trigger)
	return changed(roomOverrides{}, result)
}

func diffRoomTrigger(defaults, settings config.RoomTrigger) *roomTriggerOverrides {
	result := roomTriggerOverrides{}
	result.Chat = changed(defaults.Chat.Enabled, settings.Chat.Enabled)
	result.Proactive = changed(defaults.Proactive.Enabled, settings.Proactive.Enabled)
	result.Regex = diffPatternTrigger(defaults.Regex, settings.Regex)
	result.Self = diffPatternTrigger(defaults.Self, settings.Self)
	return changed(roomTriggerOverrides{}, result)
}

func applyPatternOverrides(trigger *config.RoomPatternTrigger, overrides *roomPatternOverrides) {
	if overrides == nil {
		return
	}
	applyOverride(&trigger.Enabled, overrides.Enabled)
	applyOverride(&trigger.Pattern, overrides.Pattern)
}

func diffPatternTrigger(defaults, settings config.RoomPatternTrigger) *roomPatternOverrides {
	result := roomPatternOverrides{Enabled: changed(defaults.Enabled, settings.Enabled), Pattern: changed(defaults.Pattern, settings.Pattern)}
	return changed(roomPatternOverrides{}, result)
}

func changed[T comparable](before, after T) *T {
	if before == after {
		return nil
	}
	return &after
}

func cloneStringMap(value map[string]string) map[string]string {
	if value == nil {
		return map[string]string{}
	}
	return maps.Clone(value)
}
