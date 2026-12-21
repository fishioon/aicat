package messages

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strings"

	"github.com/fishioon/aicat/internal/channelplugin"
	"github.com/fishioon/aicat/internal/config"
	"github.com/fishioon/aicat/internal/fileio"
)

func (c *Channel) credentialPath() string { return filepath.Join(c.home, "credentials", c.id+".json") }

func AccountSource(channelID, username string) string {
	return "aicat-channel://" + channelID + "/" + digest([]byte(username))
}

func (c *Channel) credentials() (AccountConfig, error) {
	var account AccountConfig
	b, err := os.ReadFile(c.credentialPath())
	if os.IsNotExist(err) {
		return AccountConfig{AccountID: "local"}, nil
	}
	if err == nil {
		err = json.Unmarshal(b, &account)
	}
	return account, err
}

func (c *Channel) bindIdentity(source, self string) {
	if c.recordSource == source && c.recordSelf == self {
		return
	}
	c.recordSource, c.recordSelf = source, self
	c.records = nil
}

func (c *Channel) Snapshot(pkg channelplugin.Status, cfg config.Extension) State {
	c.mu.Lock()
	s := c.state
	c.mu.Unlock()
	if !c.managed {
		binding, err := c.HTTPBinding()
		s.Username, s.AccountID, s.Endpoint = binding.Username, binding.AccountID, binding.Endpoint
		s.Configured = err == nil && binding.Endpoint != "" && binding.Username != ""
		s.Validated = s.Configured
		if s.ServiceName == "" && s.Configured {
			if client, err := newHTTPSourceClient(s.Endpoint, ""); err == nil {
				s.ServiceName = client.baseURL.Host + client.baseURL.EscapedPath()
			}
		}
		return s
	}
	binding, _ := c.HTTPBinding()
	s.Username, s.AccountID = binding.Username, binding.AccountID
	account, err := c.credentials()
	settings := mergedSettings(cfg.Values, account)
	s.Configured = pkg.Installed && err == nil && validatePluginSettings(pkg.Manifest, settings) == nil
	s.Validated = s.Configured
	for _, field := range pkg.Manifest.Fields {
		if value, _ := account.Values[field.Key].(string); field.Type == "secret" && value != "" {
			s.SavedSecrets = append(s.SavedSecrets, field.Key)
		}
	}
	return s
}

func (c *Channel) Configure(ctx context.Context, account AccountConfig) error {
	if !c.managed {
		return errors.New("请通过 HTTP 渠道设置连接")
	}
	plugin, err := channelplugin.New(c.home).Resolve(c.id)
	if err != nil || plugin.Manifest == nil {
		return errors.New("请先安装渠道插件")
	}
	c.mu.Lock()
	if c.proc != nil || c.httpSession != nil || c.state.Phase == "connecting" {
		c.mu.Unlock()
		return errors.New("请先停用扩展再修改账号")
	}
	err = c.configureManaged(*plugin.Manifest, account.Values)
	if err == nil {
		c.state.Error = ""
	}
	c.mu.Unlock()
	return err
}

func (c *Channel) Installed() bool {
	if !c.managed {
		return true
	}
	_, err := channelplugin.New(c.home).Resolve(c.id)
	return err == nil
}

func (c *Channel) Validated() bool {
	if !c.managed {
		binding, err := c.HTTPBinding()
		return err == nil && binding.Endpoint != ""
	}
	return c.Installed()
}

func (c *Channel) BoundSource() (string, error) {
	c.mu.Lock()
	if c.httpSession != nil && c.httpSession.source != "" {
		source := c.httpSession.source
		c.mu.Unlock()
		return source, nil
	}
	c.mu.Unlock()
	binding, err := c.HTTPBinding()
	if err == nil && binding.Source == "" {
		err = errors.New("消息渠道尚未绑定账号")
	}
	return binding.Source, err
}

func (c *Channel) CanSend() bool {
	c.mu.Lock()
	session := c.httpSession
	c.mu.Unlock()
	return session.has("send")
}

func mergedSettings(values map[string]any, account AccountConfig) map[string]any {
	settings, _ := values["settings"].(map[string]any)
	merged := map[string]any{}
	maps.Copy(merged, settings)
	maps.Copy(merged, account.Values)
	return merged
}

func (c *Channel) loadManagedConfig(m *channelplugin.Manifest) (map[string]any, error) {
	values, err := config.ReadExtension(c.home, c.id)
	if err != nil {
		return nil, err
	}
	account, err := c.credentials()
	if err != nil {
		return nil, err
	}
	settings := mergedSettings(values, account)
	if err := validatePluginSettings(*m, settings); err != nil {
		return nil, err
	}
	c.mu.Lock()
	c.manifest = m
	c.mu.Unlock()
	return settings, nil
}

func validatePluginSettings(m channelplugin.Manifest, settings map[string]any) error {
	known := make(map[string]bool, len(m.Fields))
	for _, field := range m.Fields {
		known[field.Key] = true
		val, exists := settings[field.Key]
		if !exists {
			if field.Required {
				return errors.New("请填写渠道配置：" + field.Label)
			}
			continue
		}
		switch field.Type {
		case "boolean":
			if _, ok := val.(bool); !ok {
				return errors.New("渠道配置应为布尔值：" + field.Label)
			}
		case "string", "secret", "directory":
			text, ok := val.(string)
			if !ok || len(text) > 4096 || strings.ContainsRune(text, 0) || (field.Required && strings.TrimSpace(text) == "") {
				return errors.New("渠道配置文本无效：" + field.Label)
			}
			if field.Type == "directory" && text != "" && !filepath.IsAbs(text) {
				return errors.New("渠道目录必须是绝对路径")
			}
		}
	}
	for key := range settings {
		if !known[key] {
			return errors.New("未知渠道配置：" + key)
		}
	}
	return nil
}

func (c *Channel) configureManaged(m channelplugin.Manifest, patch map[string]any) error {
	values, err := config.ReadExtension(c.home, c.id)
	if err != nil {
		return err
	}
	account, err := c.credentials()
	if err != nil {
		return err
	}
	settings := mergedSettings(values, account)
	patch = maps.Clone(patch)
	for _, field := range m.Fields {
		if val, ok := patch[field.Key].(string); field.Type == "secret" && ok && val == "" {
			delete(patch, field.Key)
		}
	}
	maps.Copy(settings, patch)
	if err := validatePluginSettings(m, settings); err != nil {
		return err
	}
	if err := c.saveManagedSettings(m, settings); err != nil {
		return err
	}
	c.manifest = &m
	return nil
}

func (c *Channel) saveManagedSettings(m channelplugin.Manifest, settings map[string]any) error {
	secrets := make(map[string]bool, len(m.Fields))
	for _, field := range m.Fields {
		secrets[field.Key] = field.Type == "secret"
	}
	public, private := map[string]any{}, map[string]any{}
	for key, val := range settings {
		if secrets[key] {
			private[key] = val
		} else {
			public[key] = val
		}
	}
	return saveCredentials(c.credentialPath(), AccountConfig{AccountID: "local", Values: private}, func() error {
		return config.UpdateExtension(c.home, c.id, map[string]any{"settings": public})
	})
}

func saveCredentials(file string, account any, commit func() error) error {
	previous, err := os.ReadFile(file)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if err := writeJSON(file, account); err != nil {
		return err
	}
	if err := commit(); err != nil {
		if previous == nil {
			return errors.Join(err, os.Remove(file))
		}
		return errors.Join(err, fileio.WriteAtomic(file, previous))
	}
	return nil
}

func (c *Channel) httpBindingPath() string {
	return filepath.Join(c.home, "credentials", "http", c.id+".json")
}

func (c *Channel) HTTPBinding() (HTTPBinding, error) {
	var b HTTPBinding
	err := readRegularJSON(c.httpBindingPath(), &b, "无效 HTTP 渠道配置")
	return b, err
}

func (c *Channel) checkHTTPIdentity(b *HTTPBinding, expectedUsername string, info httpConnectResponse) error {
	if c.managed && info.ChannelID != c.id {
		return errors.New("渠道返回的 channel_id 与插件清单不一致")
	}
	if info.Username != expectedUsername {
		return errors.New("渠道返回的 username 与请求不一致")
	}
	if b.ChannelID != "" {
		if b.ChannelID != info.ChannelID || b.Username != info.Username || (b.AccountID != "" && b.AccountID != info.Me.ID) {
			return errors.New("消息服务或账号已变化，请单独添加新账号")
		}
		if b.AccountID == "" {
			b.AccountID = info.Me.ID
			return writeJSON(c.httpBindingPath(), *b)
		}
		return nil
	}
	c.mu.Lock()
	checkUnique := c.checkUnique
	c.mu.Unlock()
	if checkUnique != nil {
		if err := checkUnique(info.ChannelID, info.Username); err != nil {
			return err
		}
	}
	next := HTTPBinding{
		Endpoint:  b.Endpoint,
		Password:  b.Password,
		ChannelID: info.ChannelID,
		Username:  info.Username,
		AccountID: info.Me.ID,
		Source:    AccountSource(info.ChannelID, info.Username),
	}
	if err := writeJSON(c.httpBindingPath(), next); err != nil {
		return err
	}
	*b = next
	return nil
}

func (c *Channel) RegisterHTTP(ch config.HTTPChannel, connection HTTPHandshake) error {
	if connection.Source == "" {
		connection.Source = AccountSource(connection.ChannelID, connection.Username)
	}
	if err := saveCredentials(c.httpBindingPath(), connection.HTTPBinding, func() error { return config.SaveHTTPChannel(c.home, ch) }); err != nil {
		return err
	}
	c.updateHTTPDisplay(connection.Name, connection.Icon)
	return nil
}

func (c *Channel) RemoveHTTPConfig() error {
	if err := config.RemoveHTTPChannel(c.home, c.id); err != nil {
		return err
	}
	_ = os.Remove(c.httpIconPath())
	err := os.Remove(c.httpBindingPath())
	if os.IsNotExist(err) {
		return nil
	}
	return err
}
