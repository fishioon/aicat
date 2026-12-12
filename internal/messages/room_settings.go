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

func (s *roomStore) writeSettings(id string, settings config.RoomSettings) error {
	if err := settings.Validate(); err != nil {
		return err
	}
	record, err := readRoomRecord(s.home, id)
	if err != nil {
		return err
	}
	defaults, err := s.defaultSettings(record.Source)
	if err != nil {
		return err
	}
	if settings.Agent == "" {
		current, err := effectiveRoomSettings(defaults, record.Settings)
		if err != nil {
			return err
		}
		settings.Agent = current.Agent
	}
	cfg, err := config.Load(s.home)
	if err != nil {
		return err
	}
	if settings.Agent != config.DefaultMessageAgent {
		if _, err = cfg.MessageExecution.ACPCommand(settings.Agent); err != nil {
			return err
		}
	}
	current, err := effectiveRoomSettings(defaults, record.Settings)
	if err != nil {
		return err
	}
	if settings.Agent == config.DefaultMessageAgent && settings.Model != "" && (settings.Agent != current.Agent || settings.Model != current.Model) {
		models, err := agent.ListModels(context.Background(), s.home, cfg.MessageExecution, settings.Agent, filepath.Join(s.home, "rooms", id))
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(models, func(m agent.Model) bool { return m.Model == settings.Model }) {
			return errors.New("模型不可用，请选择 aicat 中已启用的供应商模型")
		}
	}
	overrides := diffRoomOverrides(defaults, settings)
	_, err = s.updateRecord(id, func(record *RoomRecord) error {
		record.Settings = overrides
		return nil
	})
	return err
}

func applyRoomOverrides(settings *config.RoomSettings, overrides roomOverrides) {
	if overrides.Name != nil {
		settings.Name = *overrides.Name
	}
	if overrides.Automatic != nil {
		settings.Automatic = *overrides.Automatic
	}
	if overrides.Prompt != nil {
		settings.Prompt = *overrides.Prompt
	}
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
		if overrides.Trigger.Chat != nil {
			settings.Trigger.Chat.Enabled = *overrides.Trigger.Chat
		}
		if overrides.Trigger.Proactive != nil {
			settings.Trigger.Proactive.Enabled = *overrides.Trigger.Proactive
		}
		applyPatternOverrides(&settings.Trigger.Regex, overrides.Trigger.Regex)
		applyPatternOverrides(&settings.Trigger.Self, overrides.Trigger.Self)
	}
}

func diffRoomOverrides(defaults, settings config.RoomSettings) *roomOverrides {
	result := roomOverrides{}
	result.Name = changedString(defaults.Name, settings.Name)
	result.Automatic = changedBool(defaults.Automatic, settings.Automatic)
	result.Prompt = changedString(defaults.Prompt, settings.Prompt)
	result.Agent = changedString(defaults.Agent, settings.Agent)
	if result.Agent != nil {
		defaults.Model = ""
	}
	result.Model = changedString(defaults.Model, settings.Model)
	if result.Model != nil {
		result.Agent = &settings.Agent
	}
	if !maps.Equal(defaults.Context, settings.Context) {
		context := cloneStringMap(settings.Context)
		result.Context = &context
	}
	result.Trigger = diffRoomTrigger(defaults.Trigger, settings.Trigger)
	if result.Agent == nil && result.Name == nil && result.Automatic == nil && result.Prompt == nil && result.Model == nil && result.Context == nil && result.Trigger == nil {
		return nil
	}
	return &result
}

func diffRoomTrigger(defaults, settings config.RoomTrigger) *roomTriggerOverrides {
	result := roomTriggerOverrides{}
	result.Chat = changedBool(defaults.Chat.Enabled, settings.Chat.Enabled)
	result.Proactive = changedBool(defaults.Proactive.Enabled, settings.Proactive.Enabled)
	result.Regex = diffPatternTrigger(defaults.Regex, settings.Regex)
	result.Self = diffPatternTrigger(defaults.Self, settings.Self)
	if result.Chat == nil && result.Proactive == nil && result.Regex == nil && result.Self == nil {
		return nil
	}
	return &result
}

func applyPatternOverrides(trigger *config.RoomPatternTrigger, overrides *roomPatternOverrides) {
	if overrides == nil {
		return
	}
	if overrides.Enabled != nil {
		trigger.Enabled = *overrides.Enabled
	}
	if overrides.Pattern != nil {
		trigger.Pattern = *overrides.Pattern
	}
}

func diffPatternTrigger(defaults, settings config.RoomPatternTrigger) *roomPatternOverrides {
	result := roomPatternOverrides{Enabled: changedBool(defaults.Enabled, settings.Enabled), Pattern: changedString(defaults.Pattern, settings.Pattern)}
	if result.Enabled == nil && result.Pattern == nil {
		return nil
	}
	return &result
}

func changedString(before, after string) *string {
	if before == after {
		return nil
	}
	return &after
}

func changedBool(before, after bool) *bool {
	if before == after {
		return nil
	}
	return &after
}

func cloneStringMap(value map[string]string) map[string]string {
	if value == nil {
		return map[string]string{}
	}
	result := make(map[string]string, len(value))
	for key, item := range value {
		result[key] = item
	}
	return result
}
