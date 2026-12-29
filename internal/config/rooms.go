package config

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/robfig/cron/v3"
)

type RoomPrompts struct {
	Reply     string `yaml:"reply,omitempty"`
	Tasks     string `yaml:"tasks,omitempty"`
	Proactive string `yaml:"proactive,omitempty"`
}

type Prompts struct {
	RoomPrompts `yaml:",inline"`
	MCP         string            `yaml:"mcp,omitempty"`
	Tools       map[string]string `yaml:"tools,omitempty"`
}

func (p Prompts) Validate() error {
	for _, text := range []string{p.Reply, p.Tasks, p.Proactive, p.MCP} {
		if !validText(text, 64<<10, false) {
			return errors.New("每项提示词必须是有效文本且不超过 64 KiB")
		}
	}
	for name, text := range p.Tools {
		if !validText(text, 64<<10, false) {
			return fmt.Errorf("prompts.tools.%s 必须是有效文本且不超过 64 KiB", name)
		}
	}
	return nil
}

type RoomSettings struct {
	AccountSession string `json:"-" yaml:"-"`
	Model          string `json:"model"`
	Name           string `yaml:"name,omitempty" json:"name"`
	RoomDefaults   `yaml:",inline"`
}

type RoomDefaults struct {
	Automatic bool              `yaml:"automatic" json:"automatic"`
	Prompt    string            `yaml:"prompt" json:"prompt"`
	Agent     string            `yaml:"agent,omitempty" json:"agent"`
	Context   map[string]string `yaml:"context,omitempty" json:"context"`
	Trigger   RoomTrigger       `yaml:"trigger" json:"trigger"`
}

type RoomOverrides struct {
	Name       *string            `yaml:"-" json:"name,omitempty"`
	Agent      *string            `yaml:"agent,omitempty" json:"agent,omitempty"`
	Model      *string            `yaml:"model,omitempty" json:"model,omitempty"`
	ModelAgent string             `yaml:"modelAgent,omitempty" json:"modelAgent,omitempty"`
	Prompt     *string            `yaml:"prompt,omitempty" json:"prompt,omitempty"`
	Context    *map[string]string `yaml:"context,omitempty" json:"context,omitempty"`
	Automatic  *bool              `yaml:"automatic,omitempty" json:"automatic,omitempty"`
	Trigger    *TriggerOverrides  `yaml:"trigger,omitempty" json:"trigger,omitempty"`
}

type TriggerOverrides struct {
	Chat      *bool             `yaml:"chat,omitempty" json:"chat,omitempty"`
	Proactive *bool             `yaml:"proactive,omitempty" json:"proactive,omitempty"`
	Regex     *PatternOverrides `yaml:"regex,omitempty" json:"regex,omitempty"`
	Self      *PatternOverrides `yaml:"self,omitempty" json:"self,omitempty"`
}

type PatternOverrides struct {
	Enabled *bool   `yaml:"enabled,omitempty" json:"enabled,omitempty"`
	Pattern *string `yaml:"pattern,omitempty" json:"pattern,omitempty"`
}

func (o *RoomOverrides) OverridesModel(agent string) bool {
	return o != nil && o.Model != nil && o.ModelAgent == agent
}

func (o RoomOverrides) Apply(s RoomSettings, extensions map[string]Extension) RoomSettings {
	applyPtr(&s.Name, o.Name)
	applyPtr(&s.Prompt, o.Prompt)
	if o.Context != nil {
		s.Context = cloneContext(*o.Context)
	}
	if o.Agent != nil && *o.Agent != s.Agent {
		s.Agent = *o.Agent
		s.Model = ""
	}
	ext := extensions[s.Agent]
	s.AccountSession = ext.AccountSession
	if o.OverridesModel(s.Agent) {
		s.Model = *o.Model
	} else if s.Model == "" {
		s.Model = ext.DefaultModel
	}
	applyPtr(&s.Automatic, o.Automatic)
	o.Trigger.Apply(&s.Trigger)
	return s
}

func (t *TriggerOverrides) Apply(trigger *RoomTrigger) {
	if t == nil {
		return
	}
	applyPtr(&trigger.Chat.Enabled, t.Chat)
	applyPtr(&trigger.Proactive.Enabled, t.Proactive)
	t.Regex.apply(&trigger.Regex)
	t.Self.apply(&trigger.Self)
}

func (o *PatternOverrides) apply(t *RoomPatternTrigger) {
	if o != nil {
		applyPtr(&t.Enabled, o.Enabled)
		applyPtr(&t.Pattern, o.Pattern)
	}
}

type RoomTemplate struct {
	Automatic *bool                `json:"automatic,omitempty"`
	Prompt    *string              `json:"prompt,omitempty"`
	Context   map[string]string    `json:"context,omitempty"`
	Trigger   *RoomTriggerTemplate `json:"trigger,omitempty"`
}

type RoomTriggerTemplate struct {
	Chat      *RoomChatTrigger      `json:"chat,omitempty"`
	Proactive *RoomProactiveTrigger `json:"proactive,omitempty"`
	Regex     *RoomPatternTrigger   `json:"regex,omitempty"`
	Self      *RoomPatternTrigger   `json:"self,omitempty"`
}

type RoomTrigger struct {
	Chat      RoomChatTrigger      `yaml:"chat" json:"chat"`
	Proactive RoomProactiveTrigger `yaml:"proactive" json:"proactive"`
	Regex     RoomPatternTrigger   `yaml:"regex" json:"regex"`
	Self      RoomPatternTrigger   `yaml:"self" json:"self"`
}

type RoomChatTrigger struct {
	Enabled bool `yaml:"enabled" json:"enabled"`
}

type RoomProactiveTrigger struct {
	Enabled bool `yaml:"enabled" json:"enabled"`
}

type RoomPatternTrigger struct {
	Enabled bool   `yaml:"enabled" json:"enabled"`
	Pattern string `yaml:"pattern,omitempty" json:"pattern"`
}

type ScheduleSpec struct {
	Name     string `yaml:"name" json:"name" jsonschema:"Human-readable schedule name."`
	Prompt   string `yaml:"prompt" json:"prompt" jsonschema:"Task content delivered when the schedule fires."`
	At       string `yaml:"at,omitempty" json:"at,omitempty" jsonschema:"Single future RFC3339 timestamp with UTC offset. Mutually exclusive with cron."`
	Cron     string `yaml:"cron,omitempty" json:"cron,omitempty" jsonschema:"Five-field cron expression. Requires timezone."`
	Timezone string `yaml:"timezone,omitempty" json:"timezone,omitempty" jsonschema:"IANA timezone for cron, for example Asia/Taipei."`
	Enabled  bool   `yaml:"enabled" json:"enabled" jsonschema:"Whether the schedule is active."`
}

type Schedule struct {
	RoomID string       `yaml:"roomId" json:"room_id"`
	Spec   ScheduleSpec `yaml:"schedule" json:"schedule"`
}

func ValidRoomID(id string) bool {
	return len(id) > 0 && len(id) <= 255 && strings.Trim(id, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_") == ""
}

func ValidScheduleID(id string) bool {
	return len(id) > 0 && len(id) <= 64 && strings.Trim(id, "abcdefghijklmnopqrstuvwxyz0123456789-_") == ""
}

func defaultRoomDefaults() RoomDefaults {
	return RoomDefaults{Automatic: true, Context: map[string]string{}, Trigger: RoomTrigger{Chat: RoomChatTrigger{Enabled: true}}}
}

func (d RoomDefaults) Validate() error { return d.Settings().Validate() }

func (d RoomDefaults) Settings() RoomSettings {
	d.Context = cloneContext(d.Context)
	return RoomSettings{RoomDefaults: d}
}

func (d RoomDefaults) ForConversation(kind string, template *RoomTemplate) RoomSettings {
	if kind == "group" {
		d.Automatic = false
	}
	return ApplyRoomTemplate(d.Settings(), template)
}

func applyPtr[T any](dst, src *T) {
	if src != nil {
		*dst = *src
	}
}

func ApplyRoomTemplate(settings RoomSettings, template *RoomTemplate) RoomSettings {
	if template == nil {
		return settings
	}
	applyPtr(&settings.Automatic, template.Automatic)
	applyPtr(&settings.Prompt, template.Prompt)
	if template.Context != nil {
		settings.Context = cloneContext(template.Context)
	}
	if t := template.Trigger; t != nil {
		applyPtr(&settings.Trigger.Chat, t.Chat)
		applyPtr(&settings.Trigger.Proactive, t.Proactive)
		applyPtr(&settings.Trigger.Regex, t.Regex)
		applyPtr(&settings.Trigger.Self, t.Self)
	}
	return settings
}

func (t RoomTemplate) Validate() error {
	if t.Automatic != nil && *t.Automatic {
		return errors.New("渠道模板不能自行开启自动处理")
	}
	return ApplyRoomTemplate(defaultRoomDefaults().Settings(), &t).Validate()
}

func validText(s string, maxLen int, singleLine bool) bool {
	if len(s) > maxLen || !utf8.ValidString(s) || strings.ContainsRune(s, 0) {
		return false
	}
	return !singleLine || !strings.ContainsAny(s, "\r\n")
}

func (s RoomSettings) Validate() error {
	if !validText(s.Name, 256, true) {
		return errors.New("Room 名称无效")
	}
	if !validText(s.Prompt, 64<<10, false) {
		return errors.New("Room prompt 必须是有效文本且不超过 64 KiB")
	}
	if !validText(s.Model, 256, true) || strings.TrimSpace(s.Model) != s.Model {
		return errors.New("Room model 无效")
	}
	if len(s.Context) > 32 {
		return errors.New("Room 上下文最多 32 项")
	}
	for k, v := range s.Context {
		if strings.TrimSpace(k) == "" || !validText(k, 128, true) || !validText(v, 4096, false) {
			return errors.New("Room 上下文无效")
		}
	}
	if err := s.Trigger.Regex.validate("规则匹配"); err != nil {
		return err
	}
	return s.Trigger.Self.validate("自己发送的消息")
}

// A Room may override only the switch while its account clears the inherited pattern.
func (t *RoomTrigger) DisableInvalidPatterns() {
	for _, rule := range []*RoomPatternTrigger{&t.Regex, &t.Self} {
		if rule.validate("") != nil {
			rule.Enabled = false
		}
	}
}

func (t RoomPatternTrigger) validate(label string) error {
	if !t.Enabled {
		return nil
	}
	if t.Pattern == "" {
		return errors.New("启用" + label + "时必须填写正则表达式")
	}
	if t.Regexp() == nil {
		return errors.New(label + "的正则表达式无效")
	}
	return nil
}

func (t RoomPatternTrigger) Regexp() *regexp.Regexp {
	if !t.Enabled || t.Pattern == "" || !validText(t.Pattern, 4096, false) {
		return nil
	}
	pattern, _ := regexp.Compile(t.Pattern)
	return pattern
}

func (s ScheduleSpec) Next(after time.Time) (time.Time, error) {
	if strings.TrimSpace(s.Name) == "" || !validText(s.Name, 256, true) || strings.TrimSpace(s.Prompt) == "" || !validText(s.Prompt, 64<<10, false) {
		return time.Time{}, errors.New("定时任务需要有效名称与任务内容，内容不超过 64 KiB")
	}
	if (s.At == "") == (s.Cron == "") {
		return time.Time{}, errors.New("at 与 cron 必须且只能提供一个")
	}
	if s.At != "" {
		if s.Timezone != "" {
			return time.Time{}, errors.New("单次任务使用 at 中的时区偏移，不另设 timezone")
		}
		t, err := time.Parse(time.RFC3339Nano, s.At)
		if err != nil {
			return time.Time{}, errors.New("at 必须是带时区偏移的 RFC3339 时间")
		}
		return t.UTC(), nil
	}
	if s.Timezone == "" || s.Timezone == "Local" || strings.ContainsAny(s.Timezone, " \t\r\n=") || len(s.Cron) > 256 || len(strings.Fields(s.Cron)) != 5 {
		return time.Time{}, errors.New("周期任务需要五段 cron 和显式 IANA timezone，例如 Asia/Taipei")
	}
	if _, err := time.LoadLocation(s.Timezone); err != nil {
		return time.Time{}, errors.New("无效定时任务时区")
	}
	parsed, err := cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow).Parse("CRON_TZ=" + s.Timezone + " " + s.Cron)
	if err != nil {
		return time.Time{}, errors.New("无效的五段 cron 表达式")
	}
	next := parsed.Next(after)
	if next.IsZero() {
		return time.Time{}, errors.New("cron 没有可执行的日期")
	}
	return next.UTC(), nil
}

func cloneContext(value map[string]string) map[string]string {
	result := make(map[string]string, len(value))
	maps.Copy(result, value)
	return result
}
