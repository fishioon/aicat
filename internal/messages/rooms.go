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
)

type roomOverrides struct {
	ModelAgent   string                `json:"modelAgent,omitempty"`
	Name         *string               `json:"name,omitempty"`
	Automatic    *bool                 `json:"automatic,omitempty"`
	Prompt       *string               `json:"prompt,omitempty"`
	Agent        *string               `json:"agent,omitempty"`
	Model        *string               `json:"model,omitempty"`
	AccountModel *string               `json:"accountModel,omitempty"`
	Context      *map[string]string    `json:"context,omitempty"`
	Trigger      *roomTriggerOverrides `json:"trigger,omitempty"`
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

type roomSnapshot struct {
	record             RoomRecord
	meta               Room
	cfg                config.Config
	defaults, settings config.RoomSettings
}

func loadRoom(home, id string, runner *agent.Runner) (roomSnapshot, error) {
	db, err := openRoomDB(home)
	if err != nil {
		return roomSnapshot{}, err
	}
	row, err := db.getRegistered(id)
	if err != nil {
		return roomSnapshot{}, err
	}
	s, err := row.RoomRecord.resolve(home, runner)
	s.meta = row.Room
	return s, err
}

func (r RoomRecord) resolve(home string, runner *agent.Runner) (roomSnapshot, error) {
	cfg, err := config.Load(home)
	if err != nil {
		return roomSnapshot{}, err
	}
	runner.ResolveModelDefaults(&cfg)
	s := roomSnapshot{record: r, cfg: cfg}
	s.defaults = r.channelSettings(home, cfg.RoomDefaults.Settings())
	s.settings, err = effectiveRoomSettings(s.defaults, r.Settings, cfg.Extensions)
	return s, err
}

func applyPtr[T any](dst, src *T) {
	if src != nil {
		*dst = *src
	}
}

func changed[T comparable](before, after T) *T {
	if before == after {
		return nil
	}
	return &after
}

func cloneStringMap(v map[string]string) map[string]string {
	if v == nil {
		return map[string]string{}
	}
	return maps.Clone(v)
}

func (o *roomOverrides) model(account bool) *string {
	if account {
		return o.AccountModel
	}
	return o.Model
}

func effectiveRoomSettings(s config.RoomSettings, o *roomOverrides, extensions map[string]config.Extension) (config.RoomSettings, error) {
	if o != nil {
		applyPtr(&s.Agent, o.Agent)
	}
	s.AccountSession = extensions[s.Agent].AccountSession
	s.Model = extensions[s.Agent].ActiveModel()
	if o != nil {
		applyPtr(&s.Name, o.Name)
		applyPtr(&s.Automatic, o.Automatic)
		applyPtr(&s.Prompt, o.Prompt)
		if o.ModelAgent == s.Agent {
			applyPtr(&s.Model, o.model(s.AccountSession != ""))
		}
		if o.Context != nil {
			s.Context = cloneStringMap(*o.Context)
		}
		if t := o.Trigger; t != nil {
			applyPtr(&s.Trigger.Chat.Enabled, t.Chat)
			applyPtr(&s.Trigger.Proactive.Enabled, t.Proactive)
			for _, pair := range []struct {
				dst *config.RoomPatternTrigger
				src *roomPatternOverrides
			}{{&s.Trigger.Regex, t.Regex}, {&s.Trigger.Self, t.Self}} {
				if pair.src != nil {
					applyPtr(&pair.dst.Enabled, pair.src.Enabled)
					applyPtr(&pair.dst.Pattern, pair.src.Pattern)
				}
			}
		}
	}
	if err := s.Validate(); err != nil {
		return config.RoomSettings{}, err
	}
	return s, nil
}

func FullRoomPatch(s config.RoomSettings) RoomPatch {
	t := s.Trigger
	return RoomPatch{
		Name: &s.Name, Agent: &s.Agent, Model: &s.Model,
		RoomTemplate: config.RoomTemplate{
			Automatic: &s.Automatic, Prompt: &s.Prompt,
			Context: cloneStringMap(s.Context),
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
		room, err := loadRoom(home, id, runner)
		if err != nil {
			return err
		}
		checkedAgent = patch.targetAgent(room)
		checkedAccount = room.cfg.Extensions[checkedAgent].AccountSession
		if err := runner.ValidateModel(ctx, checkedAgent, filepath.Join(home, "rooms", id), *patch.Model); err != nil {
			return err
		}
	}
	return updateRoomRecord(home, id, func(record *RoomRecord) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		room, err := record.resolve(home, runner)
		if err != nil {
			return err
		}
		next := config.ApplyRoomTemplate(room.settings, &patch.RoomTemplate)
		applyPtr(&next.Name, patch.Name)
		next.Agent = patch.targetAgent(room)
		next.AccountSession = room.cfg.Extensions[next.Agent].AccountSession
		if checkedAgent != "" && (checkedAgent != next.Agent || checkedAccount != next.AccountSession) {
			return errors.New("会话 Agent 已更改，请重新选择模型")
		}
		if patch.Agent != nil && *patch.Agent != "" && checkedAgent == "" {
			if _, err := channelplugin.New(home).ResolveAgent(next.Agent); err != nil {
				return err
			}
		}
		if next.Agent != room.settings.Agent {
			next.Model = room.cfg.Extensions[next.Agent].ActiveModel()
		}
		if patch.Model != nil {
			next.Model = *patch.Model
			if next.Model == "" {
				next.Model = room.cfg.Extensions[next.Agent].ActiveModel()
			}
		}
		if err := next.Validate(); err != nil {
			return err
		}
		record.Settings = patch.merge(record.Settings, room.defaults, room.settings.Agent, next)
		return nil
	})
}

func ListRoomModels(ctx context.Context, home, id string, runner *agent.Runner) ([]agent.Model, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	room, err := loadRoom(home, id, runner)
	if err != nil {
		return nil, err
	}
	models, err := runner.ListModels(ctx, room.settings.Agent, filepath.Join(home, "rooms", id))
	if err != nil {
		return nil, err
	}
	if preferred := room.cfg.Extensions[room.settings.Agent].ActiveModel(); preferred != "" {
		for i := range models {
			models[i].IsDefault = models[i].Model == preferred
		}
	}
	return models, nil
}

func (p RoomPatch) merge(old *roomOverrides, defaults config.RoomSettings, previousAgent string, next config.RoomSettings) *roomOverrides {
	var res roomOverrides
	if old != nil {
		res = *old
	}
	if p.Name != nil {
		res.Name = changed(defaults.Name, next.Name)
	}
	if p.Automatic != nil {
		res.Automatic = changed(defaults.Automatic, next.Automatic)
	}
	if p.Prompt != nil {
		res.Prompt = changed(defaults.Prompt, next.Prompt)
	}
	if p.Agent != nil {
		res.Agent = changed("", *p.Agent)
	}
	if previousAgent != next.Agent || res.ModelAgent != next.Agent {
		res.Model, res.AccountModel, res.ModelAgent = nil, nil, ""
	}
	if p.Model != nil {
		if next.AccountSession != "" {
			res.AccountModel = changed("", *p.Model)
		} else {
			res.Model = changed("", *p.Model)
		}
		res.ModelAgent = ""
		if res.Model != nil || res.AccountModel != nil {
			res.ModelAgent = next.Agent
		}
	}
	if p.Context != nil {
		res.Context = nil
		if !maps.Equal(defaults.Context, next.Context) {
			res.Context = &next.Context
		}
	}
	if t := p.Trigger; t != nil {
		var tr roomTriggerOverrides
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
			tr.Regex = changed(roomPatternOverrides{}, roomPatternOverrides{Enabled: changed(defaults.Trigger.Regex.Enabled, t.Regex.Enabled), Pattern: changed(defaults.Trigger.Regex.Pattern, t.Regex.Pattern)})
		}
		if t.Self != nil {
			tr.Self = changed(roomPatternOverrides{}, roomPatternOverrides{Enabled: changed(defaults.Trigger.Self.Enabled, t.Self.Enabled), Pattern: changed(defaults.Trigger.Self.Pattern, t.Self.Pattern)})
		}
		res.Trigger = changed(roomTriggerOverrides{}, tr)
	}
	return changed(roomOverrides{}, res)
}

func ListRooms(ctx context.Context, home string, runner *agent.Runner) ([]RoomSummary, error) {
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
	runner.ResolveModelDefaults(&cfg)
	result := make([]RoomSummary, 0, len(rows))
	defaults := map[[2]string]config.RoomSettings{}
	for _, row := range rows {
		if err = ctx.Err(); err != nil {
			return nil, err
		}
		binding := [2]string{row.Channel, row.AccountID}
		base, ok := defaults[binding]
		if !ok {
			base = row.channelSettings(home, cfg.RoomDefaults.Settings())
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

func ReadRoom(ctx context.Context, home, id string, runner *agent.Runner) (RoomSummary, error) {
	if err := ctx.Err(); err != nil {
		return RoomSummary{}, err
	}
	db, err := openRoomDB(home)
	if err != nil {
		return RoomSummary{}, err
	}
	row, err := db.getRegistered(id)
	if err != nil {
		return RoomSummary{}, err
	}
	room, err := row.RoomRecord.resolve(home, runner)
	if err != nil {
		return RoomSummary{}, err
	}
	return summaryFromRow(row, room.settings), nil
}

func ReadRoomMessages(ctx context.Context, home, id string, limit int) ([]Message, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	identity, err := RoomIdentityByID(home, id)
	if err != nil {
		return nil, err
	}
	return newRoomStore(home, identity.Channel).readMessages(identity.AccountID, identity.Conversation, limit)
}

func (r RoomRecord) channelSettings(home string, settings config.RoomSettings) config.RoomSettings {
	if r.pluginID != "" {
		if m, err := channelplugin.New(home).Manifest(r.pluginID); err == nil && m.ChannelID == r.Channel {
			return config.ApplyRoomTemplate(settings, m.Room)
		}
	}
	return settings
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

func (s *Channel) saveRooms(accountID string, rooms []Room) error {
	seen := make(map[string]bool, len(rooms))
	for _, room := range rooms {
		if err := room.validate(); err != nil {
			return err
		}
		if seen[room.ID] {
			return errors.New("批次中会话资料重复")
		}
		seen[room.ID] = true
	}
	db, err := openRoomDB(s.home)
	if err != nil {
		return err
	}
	return db.upsertRooms(s.id, accountID, rooms)
}

func readRoomMeta(home, id string) (Room, error) {
	db, err := openRoomDB(home)
	if err != nil {
		return Room{}, err
	}
	return db.getRoom(id)
}
