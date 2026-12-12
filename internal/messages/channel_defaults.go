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
