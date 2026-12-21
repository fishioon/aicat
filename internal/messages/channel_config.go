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

func (c *Channel) accountSource(identity string) string {
	return AccountSource(c.id, identity)
}

func AccountSource(id, identity string) string {
	return "aicat-channel://" + id + "/" + digest([]byte(identity))
}

func (c *Channel) attachmentDir(source string) string {
	return filepath.Join(c.home, "state", c.id, digest([]byte(c.id)), "attachments", digest([]byte(source)))
}

func (c *Channel) credentials() (AccountConfig, error) {
	var account AccountConfig
	b, err := os.ReadFile(c.credentialPath())
	if os.IsNotExist(err) && !c.httpMode {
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
	if c.httpMode {
		binding, err := c.HTTPBinding()
		s.AccountID, s.Endpoint = binding.AccountID, binding.Endpoint
		s.Configured = err == nil && binding.Endpoint != ""
		s.Validated = s.Configured
		if s.ServiceName == "" && s.Configured {
			if client, err := newHTTPSourceClient(s.Endpoint, ""); err == nil {
				s.ServiceName = client.baseURL.Host + client.baseURL.EscapedPath()
			}
		}
		return s
	}
	account, err := c.credentials()
	settings := mergedSettings(cfg.Values, account)
	public, _ := cfg.Values["settings"].(map[string]any)
	s.AccountID, _ = public[pkg.Manifest.SelfField].(string)
	s.Configured = pkg.Installed && err == nil && validateNativeSettings(pkg.Manifest, settings, true) == nil
	s.Validated = s.Configured && validateNativeSettings(pkg.Manifest, settings, false) == nil
	for _, field := range pkg.Manifest.Fields {
		if value, _ := account.Values[field.Key].(string); !field.Prepared && field.Type == "secret" && value != "" {
			s.SavedSecrets = append(s.SavedSecrets, field.Key)
		}
	}
	return s
}

func (c *Channel) Configure(ctx context.Context, account AccountConfig) error {
	if c.httpMode {
		return errors.New("请通过 HTTP 渠道设置连接")
	}
	plugin, err := channelplugin.New(c.home).Resolve(c.id)
	if err != nil || plugin.Manifest == nil {
		return errors.New("请先安装渠道插件")
	}
	c.mu.Lock()
	if c.account != nil || c.state.Phase == "connecting" {
		c.mu.Unlock()
		return errors.New("请先停用扩展再修改账号")
	}
	err = c.configureNative(*plugin.Manifest, account.Values)
	if err == nil {
		c.state.Error = ""
	}
	c.mu.Unlock()
	return err
}

func (c *Channel) Installed() bool {
	if c.httpMode {
		return true
	}
	_, err := channelplugin.New(c.home).Resolve(c.id)
	return err == nil
}

func (c *Channel) Validated() bool {
	if c.httpMode {
		binding, err := c.HTTPBinding()
		return err == nil && binding.Endpoint != ""
	}
	return c.Installed()
}

func (c *Channel) BoundSource() (string, error) {
	if c.httpMode {
		binding, err := c.HTTPBinding()
		if err == nil && binding.Source == "" {
			err = errors.New("消息渠道尚未绑定账号")
		}
		return binding.Source, err
	}
	c.mu.Lock()
	m := c.manifest
	c.mu.Unlock()
	if m == nil || len(m.IdentityFields) == 0 {
		return "aicat-channel://" + c.id + "/local", nil
	}
	values, err := config.ReadExtension(c.home, c.id)
	if err != nil {
		return "", err
	}
	settings, _ := values["settings"].(map[string]any)
	return c.sourceForSettings(*m, settings), nil
}

func (c *Channel) CanSend() bool {
	if c.httpMode {
		c.mu.Lock()
		session := c.httpSession
		c.mu.Unlock()
		return session.has("send")
	}
	manifest, err := channelplugin.New(c.home).Manifest(c.id)
	return err == nil && manifest.Capabilities.Send
}

func (c *Channel) nativeContext() (map[string]string, error) {
	userHome, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	result := map[string]string{"userHome": userHome}
	addNativeTestContext(result)
	return result, nil
}

func (c *Channel) identity(account AccountConfig, m *channelplugin.Manifest, settings map[string]any) (string, string) {
	if m == nil {
		return c.accountSource(account.AccountID), ""
	}
	self, _ := settings[m.SelfField].(string)
	return c.sourceForSettings(*m, settings), self
}

func (c *Channel) sourceForSettings(m channelplugin.Manifest, settings map[string]any) string {
	if len(m.IdentityFields) == 0 {
		return "aicat-channel://" + c.id + "/local"
	}
	identity := make([]string, 0, len(m.IdentityFields))
	for _, key := range m.IdentityFields {
		val, _ := settings[key].(string)
		for _, field := range m.Fields {
			if field.Key == key && field.Type == "directory" {
				val = filepath.Clean(val)
			}
		}
		identity = append(identity, val)
	}
	return c.accountSource(strings.Join(identity, "\x00"))
}

func mergedSettings(values map[string]any, account AccountConfig) map[string]any {
	settings, _ := values["settings"].(map[string]any)
	merged := map[string]any{}
	maps.Copy(merged, settings)
	maps.Copy(merged, account.Values)
	return merged
}

func (c *Channel) prepareNative(m *channelplugin.Manifest, account AccountConfig) (map[string]any, error) {
	values, err := config.ReadExtension(c.home, c.id)
	if err != nil {
		return nil, err
	}
	settings := mergedSettings(values, account)
	if err := validateNativeSettings(*m, settings, true); err != nil {
		return nil, err
	}
	c.mu.Lock()
	c.manifest = m
	c.mu.Unlock()
	return settings, nil
}

func validateNativeSettings(m channelplugin.Manifest, settings map[string]any, deferPrepared bool) error {
	known := make(map[string]bool, len(m.Fields))
	for _, field := range m.Fields {
		known[field.Key] = true
		val, exists := settings[field.Key]
		required := field.Required && !(deferPrepared && field.Prepared)
		if !exists {
			if required {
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
			if !ok || len(text) > 4096 || strings.ContainsRune(text, 0) || (required && strings.TrimSpace(text) == "") {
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

func (c *Channel) bindOpenConfiguration(m channelplugin.Manifest, current, patch map[string]any, previousSource string) (string, error) {
	fields := make(map[string]bool, len(m.Fields))
	for _, field := range m.Fields {
		fields[field.Key] = field.Prepared
	}
	settings := maps.Clone(current)
	for key, val := range patch {
		if !fields[key] {
			return "", errors.New("渠道打开时返回了未声明的自动配置字段")
		}
		settings[key] = val
	}
	if err := validateNativeSettings(m, settings, false); err != nil {
		return "", err
	}
	source := c.sourceForSettings(m, settings)
	if previousSource != "" && source != previousSource {
		return "", errors.New("渠道账号已变化，请重新启用")
	}
	if !maps.Equal(settings, current) {
		if err := c.saveNativeSettings(m, settings); err != nil {
			return "", err
		}
	}
	maps.Copy(current, settings)
	return source, nil
}

func (c *Channel) configureNative(m channelplugin.Manifest, patch map[string]any) error {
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
		if _, ok := patch[field.Key]; field.Prepared && ok {
			return errors.New("该字段由插件自动获取：" + field.Label)
		}
		if val, ok := patch[field.Key].(string); field.Type == "secret" && ok && val == "" {
			delete(patch, field.Key)
		}
	}
	maps.Copy(settings, patch)
	if err := validateNativeSettings(m, settings, true); err != nil {
		return err
	}
	if err := c.saveNativeSettings(m, settings); err != nil {
		return err
	}
	c.manifest = &m
	c.bindIdentity(c.identity(account, &m, settings))
	return nil
}

func (c *Channel) saveNativeSettings(m channelplugin.Manifest, settings map[string]any) error {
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
	return c.saveCredentials(AccountConfig{AccountID: "local", Values: private}, func() error {
		return config.UpdateExtension(c.home, c.id, map[string]any{"settings": public})
	})
}

func (c *Channel) saveCredentials(account AccountConfig, commit func() error) error {
	return saveCredentials(c.credentialPath(), account, commit)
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
	if os.IsNotExist(err) {
		// The first HTTP prototype stored the endpoint in accountId.
		if old, e := c.credentials(); e == nil && strings.Contains(old.AccountID, "://") {
			return HTTPBinding{Endpoint: old.AccountID, Token: old.Secret}, nil
		}
	}
	return b, err
}

func (c *Channel) checkHTTPIdentity(b *HTTPBinding, info httpConnectResponse) error {
	if b.Service != "" {
		if b.Service != info.ID || b.AccountID != info.Me.ID {
			return errors.New("消息服务或账号已变化，请单独添加新账号")
		}
		return nil
	}
	// Preserve the source of existing URL-based Rooms once, before the first poll.
	source, err := c.LegacyHTTPSource(b.Endpoint, info.Me.ID)
	if err != nil {
		return err
	}
	next := HTTPBinding{Endpoint: b.Endpoint, Token: b.Token, Service: info.ID, AccountID: info.Me.ID, Source: source}
	if err := writeJSON(c.httpBindingPath(), next); err != nil {
		return err
	}
	*b = next
	return nil
}

func (c *Channel) LegacyHTTPSource(endpoint, account string) (string, error) {
	client, err := newHTTPSourceClient(endpoint, "")
	if err != nil {
		return "", err
	}
	source := c.accountSource(client.baseURL.String() + "\x00" + account)
	matched, used, err := RoomSourceExists(c.home, c.id, source)
	if err != nil {
		return "", err
	}
	if matched {
		return source, nil
	}
	if used {
		return "", errors.New("账号与已有 Room 不匹配，请单独添加新账号")
	}
	return c.accountSource(account), nil
}

func (c *Channel) RegisterHTTP(ch config.HTTPChannel, connection HTTPHandshake) error {
	if connection.Source == "" {
		connection.Source = c.accountSource(connection.AccountID)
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
	if old, err := c.credentials(); err == nil && strings.Contains(old.AccountID, "://") {
		_ = os.Remove(c.credentialPath())
	}
	err := os.Remove(c.httpBindingPath())
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

func (c *Channel) NativeIdentity(ext config.Extension) (account, source string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	m := c.manifest
	settings, _ := ext.Values["settings"].(map[string]any)
	if m == nil || m.SelfField == "" || len(m.IdentityFields) == 0 {
		return "", ""
	}
	account, _ = settings[m.SelfField].(string)
	return account, c.sourceForSettings(*m, settings)
}
