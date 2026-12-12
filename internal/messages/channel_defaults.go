package messages

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"

	"github.com/fishioon/aicat/internal/channelplugin"
	"github.com/fishioon/aicat/internal/config"
)

const DefaultsUpdated = "org.aicat.channel.defaults.updated.v1"

func (s *roomStore) defaultsPath(source string) string {
	return filepath.Join(s.home, "state", "channel-defaults", digest([]byte(s.channel+"\x00"+source))+".json")
}

func (s *roomStore) defaultSettings(source string) (config.RoomSettings, error) {
	cfg, err := config.Load(s.home)
	if err != nil {
		return config.RoomSettings{}, err
	}
	return s.channelSettings(source, cfg.RoomDefaults.Settings())
}

func (s *roomStore) channelSettings(source string, settings config.RoomSettings) (config.RoomSettings, error) {
	if manifest, err := channelplugin.New(s.home).Manifest(s.channel); err == nil {
		settings = config.ApplyRoomTemplate(settings, manifest.Room)
	}
	raw, err := os.ReadFile(s.defaultsPath(source))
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
	return writeJSON(c.rooms.defaultsPath(source), template)
}
