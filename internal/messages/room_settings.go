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

// RoomPatch distinguishes omitted fields from an explicit false, empty string or empty map.
type RoomPatch struct {
	Name  *string `json:"name,omitempty"`
	Agent *string `json:"agent,omitempty"`
	config.RoomTemplate
}

// The HTTP PUT endpoint replaces the whole document, including omitted fields.
func ReplaceRoomSettings(ctx context.Context, home, id string, settings config.RoomSettings) error {
	t := settings.Trigger
	return UpdateRoomSettings(ctx, home, id, RoomPatch{
		Name: &settings.Name, Agent: &settings.Agent,
		RoomTemplate: config.RoomTemplate{
			Automatic: &settings.Automatic, Prompt: &settings.Prompt, Model: &settings.Model,
			Context: cloneStringMap(settings.Context),
			Trigger: &config.RoomTriggerTemplate{Chat: &t.Chat, Proactive: &t.Proactive, Regex: &t.Regex, Self: &t.Self},
		},
	})
}

func UpdateRoomSettings(ctx context.Context, home, id string, patch RoomPatch) error {
	return patch.save(ctx, home, id, false)
}

func (p RoomPatch) apply(current config.RoomSettings) config.RoomSettings {
	applyOverride(&current.Name, p.Name)
	if p.Agent != nil && *p.Agent != "" && *p.Agent != current.Agent {
		current.Agent = *p.Agent
		current.Model = ""
	}
	return config.ApplyRoomTemplate(current, &p.RoomTemplate)
}

func (p RoomPatch) save(ctx context.Context, home, id string, pinModel bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	record, err := readRoomRecord(home, id)
	if err != nil {
		return err
	}
	store := newRoomStore(home, record.Channel)
	cfg, err := config.Load(home)
	if err != nil {
		return err
	}
	// Model discovery may start an external Agent. Keep it outside roomCatalogMu.
	var selectedAgent string
	if p.Model != nil && *p.Model != "" {
		current, err := store.settingsFor(record, cfg)
		if err != nil {
			return err
		}
		next := p.apply(current)
		if err := next.Validate(); err != nil {
			return err
		}
		selectedAgent = current.Agent
		if pinModel || next.Agent == config.DefaultMessageAgent && (next.Agent != current.Agent || next.Model != current.Model) {
			models, err := agent.ListModels(ctx, home, cfg.MessageExecution, next.Agent, filepath.Join(home, "rooms", id))
			if err != nil {
				return err
			}
			if !slices.ContainsFunc(models, func(m agent.Model) bool { return m.Model == next.Model }) {
				if pinModel {
					return errors.New("model is unavailable; use an exact model ID from rooms_models_list")
				}
				return errors.New("模型不可用，请选择 aicat 中已启用的供应商模型")
			}
		}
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
		if selectedAgent != "" && current.Agent != selectedAgent {
			return errors.New("Room Agent 已更改，请重新选择模型")
		}
		next := p.apply(current)
		if err := next.Validate(); err != nil {
			return err
		}
		if next.Agent != config.DefaultMessageAgent {
			if _, err = cfg.MessageExecution.ACPCommand(next.Agent); err != nil {
				return err
			}
		}
		record.Settings = p.merge(record.Settings, defaults, next, pinModel)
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

// Keep untouched overrides intact, even if a pinned value currently equals a default.
func (p RoomPatch) merge(old *roomOverrides, defaults, next config.RoomSettings, pinModel bool) *roomOverrides {
	var result roomOverrides
	if old != nil {
		result = *old
	}
	if p.Name != nil {
		result.Name = changed(defaults.Name, next.Name)
	}
	if p.Automatic != nil {
		result.Automatic = changed(defaults.Automatic, next.Automatic)
	}
	if p.Prompt != nil {
		result.Prompt = changed(defaults.Prompt, next.Prompt)
	}
	if pinModel {
		result.Model = p.Model
		if next.Agent != config.DefaultMessageAgent {
			result.Agent = &next.Agent
		}
	} else if p.Agent != nil || p.Model != nil {
		result.Agent = changed(defaults.Agent, next.Agent)
		if result.Agent != nil {
			defaults.Model = ""
		}
		result.Model = changed(defaults.Model, next.Model)
		if result.Model != nil {
			result.Agent = &next.Agent
		}
	}
	if p.Context != nil {
		result.Context = nil
		if !maps.Equal(defaults.Context, next.Context) {
			result.Context = &next.Context
		}
	}
	if t := p.Trigger; t != nil {
		var trigger roomTriggerOverrides
		if result.Trigger != nil {
			trigger = *result.Trigger
		}
		if t.Chat != nil {
			trigger.Chat = changed(defaults.Trigger.Chat.Enabled, t.Chat.Enabled)
		}
		if t.Proactive != nil {
			trigger.Proactive = changed(defaults.Trigger.Proactive.Enabled, t.Proactive.Enabled)
		}
		if t.Regex != nil {
			trigger.Regex = diffPatternTrigger(defaults.Trigger.Regex, *t.Regex)
		}
		if t.Self != nil {
			trigger.Self = diffPatternTrigger(defaults.Trigger.Self, *t.Self)
		}
		result.Trigger = changed(roomTriggerOverrides{}, trigger)
	}
	return changed(roomOverrides{}, result)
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
