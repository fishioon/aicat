package messages

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/fishioon/aicat/internal/agent"
	"github.com/fishioon/aicat/internal/channelplugin"
	"github.com/fishioon/aicat/internal/config"
	"github.com/fishioon/aicat/internal/fileio"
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

type roomSnapshot struct {
	record             RoomRecord
	cfg                config.Config
	defaults, settings config.RoomSettings
}

func loadRoom(home, id string) (roomSnapshot, error) {
	record, err := readRoomRecord(home, id)
	if err != nil {
		return roomSnapshot{}, err
	}
	return record.resolve(home)
}

func (r RoomRecord) resolve(home string) (roomSnapshot, error) {
	cfg, err := config.Load(home)
	if err != nil {
		return roomSnapshot{}, err
	}
	s := roomSnapshot{record: r, cfg: cfg}
	if s.defaults, err = r.channelSettings(home, cfg.RoomDefaults.Settings()); err == nil {
		s.settings, err = effectiveRoomSettings(s.defaults, r.Settings)
	}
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

func effectiveRoomSettings(s config.RoomSettings, o *roomOverrides) (config.RoomSettings, error) {
	if o != nil {
		applyPtr(&s.Name, o.Name)
		applyPtr(&s.Automatic, o.Automatic)
		applyPtr(&s.Prompt, o.Prompt)
		if o.Agent != nil && s.Agent != *o.Agent {
			s.Agent, s.Model = *o.Agent, ""
		}
		if o.Model != nil && (o.Agent != nil || s.Agent == config.DefaultMessageAgent) {
			s.Model = *o.Model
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
		Name: &s.Name, Agent: &s.Agent,
		RoomTemplate: config.RoomTemplate{
			Automatic: &s.Automatic, Prompt: &s.Prompt, Model: &s.Model,
			Context: cloneStringMap(s.Context),
			Trigger: &config.RoomTriggerTemplate{Chat: &t.Chat, Proactive: &t.Proactive, Regex: &t.Regex, Self: &t.Self},
		},
	}
}

func UpdateRoomSettings(ctx context.Context, home, id string, patch RoomPatch) error {
	return patch.save(ctx, home, id, false)
}

func SetRoomModel(ctx context.Context, home, id, model string) error {
	if model == "" {
		return errors.New("model is required; use an exact model ID from rooms_models_list")
	}
	return (RoomPatch{RoomTemplate: config.RoomTemplate{Model: &model}}).save(ctx, home, id, true)
}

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

func (p RoomPatch) apply(current config.RoomSettings) config.RoomSettings {
	applyPtr(&current.Name, p.Name)
	if p.Agent != nil && *p.Agent != "" && *p.Agent != current.Agent {
		current.Agent, current.Model = *p.Agent, ""
	}
	return config.ApplyRoomTemplate(current, &p.RoomTemplate)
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

func (p RoomPatch) save(ctx context.Context, home, id string, pinModel bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	var selectedAgent string
	if p.Model != nil && *p.Model != "" {
		var err error
		if selectedAgent, err = p.checkModel(ctx, home, id, pinModel); err != nil {
			return err
		}
	}
	return updateRoomRecord(home, id, func(record *RoomRecord) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		room, err := record.resolve(home)
		if err != nil {
			return err
		}
		if selectedAgent != "" && room.settings.Agent != selectedAgent {
			return errors.New("Room Agent 已更改，请重新选择模型")
		}
		next := p.apply(room.settings)
		if err := next.Validate(); err != nil {
			return err
		}
		if next.Agent != config.DefaultMessageAgent {
			if _, err = room.cfg.MessageExecution.ACPCommand(next.Agent); err != nil {
				return err
			}
		}
		record.Settings = p.merge(record.Settings, room.defaults, next, pinModel)
		return nil
	})
}

func (p RoomPatch) merge(old *roomOverrides, defaults, next config.RoomSettings, pinModel bool) *roomOverrides {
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
	if pinModel {
		res.Model = p.Model
		if next.Agent != config.DefaultMessageAgent {
			res.Agent = &next.Agent
		}
	} else if p.Agent != nil || p.Model != nil {
		res.Agent = changed(defaults.Agent, next.Agent)
		if res.Agent != nil {
			defaults.Model = ""
		}
		res.Model = changed(defaults.Model, next.Model)
		if res.Model != nil {
			res.Agent = &next.Agent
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

func ListRooms(ctx context.Context, home string) ([]RoomSummary, error) {
	entries, err := os.ReadDir(filepath.Join(home, "rooms"))
	if os.IsNotExist(err) {
		return []RoomSummary{}, nil
	}
	if err != nil {
		return nil, err
	}
	cfg, err := config.Load(home)
	if err != nil {
		return nil, err
	}
	result := make([]RoomSummary, 0, len(entries))
	stores := map[string]*roomStore{}
	defaults := map[[2]string]config.RoomSettings{}
	for _, entry := range entries {
		if err = ctx.Err(); err != nil {
			return nil, err
		}
		if !entry.IsDir() || !config.ValidRoomID(entry.Name()) {
			continue
		}
		record, err := readRoomRecord(home, entry.Name())
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("Room %s: %w", entry.Name(), err)
		}
		store := stores[record.Channel]
		if store == nil {
			store = newRoomStore(home, record.Channel)
			stores[record.Channel] = store
		}
		binding := [2]string{record.Channel, record.Source}
		base, ok := defaults[binding]
		if !ok {
			if base, err = record.channelSettings(home, cfg.RoomDefaults.Settings()); err != nil {
				return nil, err
			}
			defaults[binding] = base
		}
		settings, err := effectiveRoomSettings(base, record.Settings)
		if err != nil {
			return nil, fmt.Errorf("Room %s: %w", record.ID, err)
		}
		summary, err := store.summary(record.RoomIdentity, settings)
		if err != nil {
			return nil, fmt.Errorf("Room %s: %w", record.ID, err)
		}
		result = append(result, summary)
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].UpdatedAt.Equal(result[j].UpdatedAt) {
			return result[i].ID < result[j].ID
		}
		return result[i].UpdatedAt.After(result[j].UpdatedAt)
	})
	return result, nil
}

func ReadRoom(ctx context.Context, home, id string) (RoomSummary, error) {
	if err := ctx.Err(); err != nil {
		return RoomSummary{}, err
	}
	room, err := loadRoom(home, id)
	if err != nil {
		return RoomSummary{}, err
	}
	return newRoomStore(home, room.record.Channel).summary(room.record.RoomIdentity, room.settings)
}

func ReadRoomMessages(ctx context.Context, home, id string, limit int) ([]Message, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	identity, err := RoomIdentityByID(home, id)
	if err != nil {
		return nil, err
	}
	return newRoomStore(home, identity.Channel).readMessages(identity.Source, identity.Conversation, limit)
}

func defaultsPath(home, channel, source string) string {
	return filepath.Join(home, "state", "channel-defaults", digest([]byte(channel+"\x00"+source))+".json")
}

func (r RoomIdentity) channelSettings(home string, settings config.RoomSettings) (config.RoomSettings, error) {
	if manifest, err := channelplugin.New(home).Manifest(r.Channel); err == nil {
		settings = config.ApplyRoomTemplate(settings, manifest.Room)
	}
	raw, err := os.ReadFile(defaultsPath(home, r.Channel, r.Source))
	if os.IsNotExist(err) {
		return settings, nil
	}
	if err != nil {
		return settings, err
	}
	template, err := decodeChannelDefaults(raw)
	if err != nil {
		return settings, err
	}
	return config.ApplyRoomTemplate(settings, &template), nil
}

func decodeChannelDefaults(raw []byte) (config.RoomTemplate, error) {
	var template config.RoomTemplate
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	var extra any
	if len(raw) > MaxEventBytes || len(raw) == 0 || raw[0] != '{' || decoder.Decode(&template) != nil || decoder.Decode(&extra) != io.EOF {
		return template, errors.New("无效渠道默认配置")
	}
	return template, template.Validate()
}

func (c *Channel) updateDefaults(source string, raw json.RawMessage) error {
	var event struct {
		Event
		Data json.RawMessage `json:"data"`
	}
	if json.Unmarshal(raw, &event) != nil || event.SpecVersion != "1.0" || event.Type != DefaultsUpdated || event.Source != source || event.ContentType != "application/json" || event.ID == "" {
		return errors.New("无效渠道默认配置事件")
	}
	template, err := decodeChannelDefaults(event.Data)
	if err != nil {
		return err
	}
	return writeJSON(defaultsPath(c.home, c.id, source), template)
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

func (v RoomPresentation) validate() error {
	if v.RoomID == "" || !validDisplayText(v.RoomID, 256) || !validDisplayText(v.Name, 1024) || !validAvatar(v.Avatar) || !slices.Contains([]string{"", "direct", "group", "system"}, v.Kind) {
		return errors.New("无效会话展示信息")
	}
	for id, person := range v.Members {
		if id == "" || !validDisplayText(id, 256) || !validDisplayText(person.Name, 1024) || !validDisplayText(person.Username, 256) || !validAvatar(person.Avatar) {
			return errors.New("无效会话成员信息")
		}
	}
	return nil
}

func (s *Inbox) updatePresentations(source string, raw json.RawMessage) error {
	var event struct {
		Event
		Data json.RawMessage `json:"data"`
	}
	if json.Unmarshal(raw, &event) != nil || event.SpecVersion != "1.0" || event.Source != source || event.ContentType != "application/json" || event.ID == "" {
		return errors.New("无效会话展示信息")
	}
	var rooms []RoomPresentation
	switch event.Type {
	case PresentationUpdated:
		rooms = make([]RoomPresentation, 1)
		if json.Unmarshal(event.Data, &rooms[0]) != nil {
			return errors.New("无效会话展示信息")
		}
	case presentationsUpdated:
		var batch struct {
			Rooms []RoomPresentation `json:"rooms"`
		}
		if json.Unmarshal(event.Data, &batch) != nil || len(batch.Rooms) == 0 || len(batch.Rooms) > 64 {
			return errors.New("无效会话资料批次")
		}
		rooms = batch.Rooms
	default:
		return errors.New("无效会话展示信息")
	}
	seen := make(map[string]bool, len(rooms))
	for _, room := range rooms {
		if err := room.validate(); err != nil {
			return err
		}
		if seen[room.RoomID] {
			return errors.New("批次中会话资料重复")
		}
		seen[room.RoomID] = true
	}
	s.rooms.logMu.Lock()
	defer s.rooms.logMu.Unlock()
	write := func(room RoomPresentation) error {
		return writeJSON(filepath.Join(s.rooms.directory(source, room.RoomID), "presentation.json"), room)
	}
	if len(rooms) == 1 {
		return write(rooms[0])
	}
	parent := filepath.Join(s.rooms.home, "rooms")
	if err := prepareDir(parent); err != nil {
		return err
	}
	var mkdirErr error
	for _, room := range rooms {
		if err := os.Mkdir(s.rooms.directory(source, room.RoomID), 0700); err != nil && !os.IsExist(err) {
			mkdirErr = err
			break
		}
	}
	if err := errors.Join(mkdirErr, fileio.SyncDir(parent)); err != nil {
		return err
	}
	for chunk := range slices.Chunk(rooms, 8) {
		var group sync.WaitGroup
		errs := make([]error, len(chunk))
		for i, room := range chunk {
			group.Go(func() { errs[i] = write(room) })
		}
		group.Wait()
		if err := errors.Join(errs...); err != nil {
			return err
		}
	}
	return nil
}

func readPresentation(home, id string) (RoomPresentation, error) {
	var value RoomPresentation
	err := readRegularJSON(filepath.Join(home, "rooms", id, "presentation.json"), &value, "会话展示信息无效")
	if os.IsNotExist(err) {
		return value, nil
	}
	return value, err
}
