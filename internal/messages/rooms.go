package messages

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/fishioon/aicat/internal/agent"
	"github.com/fishioon/aicat/internal/channelplugin"
	"github.com/fishioon/aicat/internal/config"
	layout "github.com/fishioon/aicat/internal/home"
)

type roomSnapshot struct {
	record             RoomRecord
	meta               Room
	cfg                config.Config
	defaults, settings config.RoomSettings
}

func loadRoom(home, id string, manifest *channelplugin.Manifest) (roomSnapshot, error) {
	row, err := readRoomRow(home, id)
	if err != nil {
		return roomSnapshot{}, err
	}
	s, err := row.RoomRecord.resolve(home, manifest)
	s.meta = row.Room
	return s, err
}

func (r RoomRecord) resolve(home string, manifest *channelplugin.Manifest) (roomSnapshot, error) {
	cfg, err := config.Load(home)
	if err != nil {
		return roomSnapshot{}, err
	}
	s := roomSnapshot{record: r, cfg: cfg}
	s.defaults = r.channelSettings(home, cfg, manifest)
	s.settings, err = effectiveRoomSettings(s.defaults, r.Settings, cfg.Extensions)
	return s, err
}

func changed[T comparable](before, after T) *T {
	if before == after {
		return nil
	}
	return &after
}

func effectiveRoomSettings(s config.RoomSettings, o *config.RoomOverrides, extensions map[string]config.Extension) (config.RoomSettings, error) {
	if o != nil {
		s = o.Apply(s, extensions)
	}
	if err := s.Validate(); err != nil {
		s.Trigger.DisableInvalidPatterns()
		return s, s.Validate()
	}
	return s, nil
}

func FullRoomPatch(s config.RoomSettings) RoomPatch {
	t := s.Trigger
	if s.Context == nil {
		s.Context = map[string]string{}
	}
	return RoomPatch{
		Name: &s.Name, Agent: &s.Agent, Model: &s.Model,
		RoomTemplate: config.RoomTemplate{
			Automatic: &s.Automatic, Prompt: &s.Prompt,
			Context: s.Context,
			Trigger: &config.RoomTriggerTemplate{Chat: &t.Chat, Proactive: &t.Proactive, Regex: &t.Regex, Self: &t.Self},
		},
	}
}

func (p RoomPatch) targetAgent(room roomSnapshot) string {
	if p.Agent == nil {
		return room.settings.Agent
	}
	if *p.Agent == "" {
		return room.defaults.Agent
	}
	return *p.Agent
}

func UpdateRoomSettings(ctx context.Context, home, id string, patch RoomPatch, runner *agent.Runner) error {
	// A plugin may start a process to list its models. Never hold a Room write lock during discovery.
	checkedAgent := ""
	checkedAccount := ""
	if patch.Model != nil && *patch.Model != "" {
		room, err := loadRoom(home, id, nil)
		if err != nil {
			return err
		}
		checkedAgent = patch.targetAgent(room)
		checkedAccount = room.cfg.Extensions[checkedAgent].AccountSession
		if err := runner.ValidateModel(ctx, checkedAgent, filepath.Join(layout.Rooms(home), id), *patch.Model); err != nil {
			return err
		}
	}
	return editRoomSettings(home, id, func(record *RoomRecord) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		room, err := record.resolve(home, nil)
		if err != nil {
			return err
		}
		if checkedAgent != "" && (checkedAgent != patch.targetAgent(room) || checkedAccount != room.cfg.Extensions[checkedAgent].AccountSession) {
			return errors.New("会话 Agent 已更改，请重新选择模型")
		}
		var old config.RoomOverrides
		if record.Settings != nil {
			old = *record.Settings
		}
		next, err := patch.merge(home, old, room)
		if err != nil {
			return err
		}
		record.Settings = changed(config.RoomOverrides{}, next)
		return nil
	})
}

func ListRoomModels(ctx context.Context, home, id string, runner *agent.Runner) ([]agent.Model, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	room, err := loadRoom(home, id, nil)
	if err != nil {
		return nil, err
	}
	models, err := runner.ListModels(ctx, room.settings.Agent, filepath.Join(layout.Rooms(home), id))
	if err != nil {
		return nil, err
	}
	preferred := room.cfg.Extensions[room.settings.Agent].DefaultModel
	if room.settings.Agent == room.defaults.Agent {
		preferred = room.defaults.Model
	}
	if preferred != "" {
		for i := range models {
			models[i].IsDefault = models[i].Model == preferred
		}
	}
	return models, nil
}

func (p RoomPatch) merge(home string, res config.RoomOverrides, room roomSnapshot) (config.RoomOverrides, error) {
	defaults := room.defaults
	agentID := p.targetAgent(room)
	if p.Name != nil {
		res.Name = changed(defaults.Name, *p.Name)
	}
	if p.Prompt != nil {
		res.Prompt = changed(defaults.Prompt, *p.Prompt)
	}
	if p.Agent != nil && *p.Agent != "" && (p.Model == nil || *p.Model == "") {
		if _, err := channelplugin.New(home).ResolveAgent(agentID); err != nil {
			return res, err
		}
	}
	if p.Agent != nil {
		res.Agent = changed("", *p.Agent)
	}
	if p.Model != nil {
		res.Model = changed("", *p.Model)
		res.ModelAgent = agentID
	} else if room.settings.Agent != agentID || res.ModelAgent != agentID {
		res.Model = nil
	}
	if res.Model == nil {
		res.ModelAgent = ""
	}
	if p.Context != nil {
		res.Context = nil
		if !maps.Equal(defaults.Context, p.Context) {
			res.Context = &p.Context
		}
	}
	if p.Automatic != nil {
		res.Automatic = changed(defaults.Automatic, *p.Automatic)
	}
	if t := p.Trigger; t != nil {
		var tr config.TriggerOverrides
		if res.Trigger != nil {
			tr = *res.Trigger
		}
		if t.Chat != nil {
			tr.Chat = changed(defaults.Trigger.Chat.Enabled, t.Chat.Enabled)
		}
		if t.Proactive != nil {
			tr.Proactive = changed(defaults.Trigger.Proactive.Enabled, t.Proactive.Enabled)
		}
		if t.Regex != nil {
			tr.Regex = patternOverrides(defaults.Trigger.Regex, *t.Regex)
		}
		if t.Self != nil {
			tr.Self = patternOverrides(defaults.Trigger.Self, *t.Self)
		}
		res.Trigger = changed(config.TriggerOverrides{}, tr)
	}
	return res, res.Apply(defaults, room.cfg.Extensions).Validate()
}

func patternOverrides(base, value config.RoomPatternTrigger) *config.PatternOverrides {
	return changed(config.PatternOverrides{}, config.PatternOverrides{
		Enabled: changed(base.Enabled, value.Enabled),
		Pattern: changed(base.Pattern, value.Pattern),
	})
}

func ListRooms(ctx context.Context, home string) ([]RoomSummary, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	db, err := openRoomDB(home)
	if err != nil {
		return nil, err
	}
	rows, err := db.listRegistered(ctx)
	if err != nil {
		return nil, err
	}
	cfg, err := config.Load(home)
	if err != nil {
		return nil, err
	}
	result := make([]RoomSummary, 0, len(rows))
	defaults := map[[3]string]config.RoomSettings{}
	for _, row := range rows {
		if err = ctx.Err(); err != nil {
			return nil, err
		}
		binding := [3]string{row.Channel, row.AccountID, row.kind}
		base, ok := defaults[binding]
		if !ok {
			base = row.channelSettings(home, cfg, nil)
			defaults[binding] = base
		}
		settings, err := effectiveRoomSettings(base, row.Settings, cfg.Extensions)
		if err != nil {
			return nil, fmt.Errorf("Room %s: %w", row.ID, err)
		}
		result = append(result, summaryFromRow(row, settings))
	}
	return result, nil
}

func ReadRoom(ctx context.Context, home, id string) (RoomSummary, error) {
	if err := ctx.Err(); err != nil {
		return RoomSummary{}, err
	}
	row, err := readRoomRow(home, id)
	if err != nil {
		return RoomSummary{}, err
	}
	room, err := row.RoomRecord.resolve(home, nil)
	if err != nil {
		return RoomSummary{}, err
	}
	return summaryFromRow(row, room.settings), nil
}

func ReadRoomMessages(ctx context.Context, home, id string, limit int) ([]Message, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	db, err := openRoomDB(home)
	if err != nil {
		return nil, err
	}
	if _, err = db.identity(id); err != nil {
		return nil, err
	}
	db.logMu.Lock()
	defer db.logMu.Unlock()
	if limit < 1 || limit > 200 {
		limit = 50
	}
	return readMessageLog(filepath.Join(layout.Rooms(home), id, "context", "messages.log"), limit)
}

func (r RoomRecord) channelSettings(home string, cfg config.Config, m *channelplugin.Manifest) config.RoomSettings {
	if r.pluginID != "" && (m == nil || m.ID != r.pluginID) {
		if manifest, err := channelplugin.New(home).Manifest(r.pluginID); err == nil {
			m = &manifest
		}
	}
	return accountDefaults(cfg, config.Channel{ID: r.Channel, AccountID: r.AccountID, PluginID: r.pluginID}, r.kind, m).RoomSettings
}

func accountDefaults(cfg config.Config, ch config.Channel, kind string, m *channelplugin.Manifest) AccountRoomSettings {
	var template *config.RoomTemplate
	if m != nil && m.ID == ch.PluginID && m.ChannelID == ch.ID {
		template = m.Room
	}
	base := cfg.RoomDefaults.ForConversation(kind, template)
	overrides := cfg.Extensions[ch.ExtensionID()].TriggerDefaults[kind]
	settings := overrides.Apply(base, cfg.Extensions)
	return AccountRoomSettings{
		RoomSettings: settings, AgentOverride: overrides.Agent != nil,
		ModelOverride: overrides.OverridesModel(settings.Agent),
	}
}

func validDisplayText(value string, limit int) bool {
	return len(value) <= limit && utf8.ValidString(value) && !strings.ContainsAny(value, "\x00\r\n")
}

func validAvatar(value string) bool {
	if value == "" {
		return true
	}
	parsed, err := url.Parse(value)
	return err == nil && len(value) <= 4096 && parsed.Scheme == "https" && parsed.Hostname() != "" && parsed.User == nil
}

func (r Room) validate() error {
	if r.ID == "" || !validDisplayText(r.ID, 256) || !validDisplayText(r.Name, 1024) || !validAvatar(r.Avatar) || !slices.Contains([]string{"direct", "group", "system"}, r.Type) {
		return errors.New("无效会话展示信息")
	}
	for _, member := range r.Members {
		if member.ID == "" || !validDisplayText(member.ID, 256) || !validDisplayText(member.Name, 1024) || !validDisplayText(member.Remark, 1024) || !validAvatar(member.Avatar) {
			return errors.New("无效会话成员信息")
		}
	}
	return nil
}
