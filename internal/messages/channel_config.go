package messages

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strings"

	"github.com/fishioon/aicat/internal/channelhost"
	"github.com/fishioon/aicat/internal/channelplugin"
	"github.com/fishioon/aicat/internal/config"
)

func (c *Channel) credentialPath() string { return filepath.Join(c.home, "credentials", c.id+".json") }

func (c *Channel) accountSource(identity string) string {
	return "aicat-channel://" + c.id + "/" + digest([]byte(identity))
}

func (c *Channel) attachmentDir(source string) string {
	return filepath.Join(c.home, "state", c.id, digest([]byte(c.id)), "attachments", digest([]byte(source)))
}

func (c *Channel) credentials() (AccountConfig, error) {
	var account AccountConfig
	b, err := os.ReadFile(c.credentialPath())
	if os.IsNotExist(err) && c.native {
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
	account, err := c.credentials()
	if err == nil {
		s.AccountID = account.AccountID
		s.Configured = account.AccountID != "" && account.Secret != ""
	}
	if pkg.Format == "aicat" {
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
	} else {
		s.Validated = pkg.Installed && c.validationMatches(pkg.InstalledVersion)
	}
	return s
}

func (c *Channel) Configure(ctx context.Context, account AccountConfig) error {
	plugin, err := channelplugin.New(c.home).Resolve(c.id)
	if err != nil || c.native != (plugin.Manifest != nil) {
		return errors.New("请先安装渠道插件")
	}
	c.mu.Lock()
	if c.account != nil || c.state.Phase == "connecting" {
		c.mu.Unlock()
		return errors.New("请先停用扩展再修改账号")
	}
	if c.native {
		err = c.configureNative(*plugin.Manifest, account.Values)
	} else {
		err = c.configureBot(account)
	}
	if err == nil {
		c.state.Error = ""
	}
	c.mu.Unlock()
	if err != nil || c.native {
		return err
	}
	return c.validateBot(ctx, plugin)
}

func (c *Channel) configureBot(account AccountConfig) error {
	account.AccountID, account.Secret = strings.TrimSpace(account.AccountID), strings.TrimSpace(account.Secret)
	if account.AccountID == "" || len(account.AccountID) > 256 || strings.ContainsAny(account.AccountID, "\r\n") || len(account.Secret) > 4096 {
		return errors.New("请填写有效的 Bot ID 和 Secret")
	}
	if account.Secret == "" {
		old, err := c.credentials()
		if err != nil || old.AccountID != account.AccountID {
			return errors.New("首次配置或更换 Bot ID 时需要填写 Secret")
		}
		account.Secret = old.Secret
	}
	if account.Secret == "" {
		return errors.New("请填写 Secret")
	}
	if err := writeJSON(c.credentialPath(), account); err != nil {
		return err
	}
	c.bindIdentity(c.accountSource(account.AccountID), "")
	return nil
}

func (c *Channel) Installed() bool {
	_, err := channelplugin.New(c.home).Resolve(c.id)
	return err == nil
}

func (c *Channel) validationKey(version string) string {
	raw, err := os.ReadFile(c.credentialPath())
	if err != nil {
		return ""
	}
	return digest(append(raw, []byte("\x00"+version+"\x00"+c.endpoint)...))
}

func (c *Channel) Validated() bool {
	plugin, err := channelplugin.New(c.home).Resolve(c.id)
	return err == nil && plugin.Manifest == nil && c.validationMatches(plugin.Version)
}

func (c *Channel) validationMatches(version string) bool {
	raw, err := os.ReadFile(c.credentialPath() + ".validated")
	return err == nil && len(raw) > 0 && string(raw) == c.validationKey(version)
}

func (c *Channel) validateBot(ctx context.Context, plugin channelplugin.Resolved) error {
	account, err := c.credentials()
	if err != nil {
		return err
	}
	key := c.validationKey(plugin.Version)
	if err = channelhost.Validate(ctx, c.home, plugin, account.AccountID, account.Secret, c.endpoint); err != nil {
		_ = os.Remove(c.credentialPath() + ".validated")
		c.mu.Lock()
		c.state.Error = err.Error()
		c.mu.Unlock()
		return err
	}
	if err = os.WriteFile(c.credentialPath()+".validated", []byte(key), 0600); err != nil {
		return err
	}
	c.mu.Lock()
	c.state.Error = ""
	c.mu.Unlock()
	return nil
}

func (c *Channel) BoundSource() (string, error) {
	credentials, err := c.credentials()
	if err != nil {
		return "", err
	}
	if !c.native {
		return c.accountSource(credentials.AccountID), nil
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
	if !c.native {
		return true
	}
	manifest, err := channelplugin.New(c.home).Manifest(c.id)
	return err == nil && manifest.Capabilities.Send
}

func (c *Channel) nativeContext() (map[string]string, error) {
	if !c.native {
		return nil, nil
	}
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
	return "aicat-channel://" + c.id + "/" + digest([]byte(strings.Join(identity, "\x00")))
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
	previous, previousErr := os.ReadFile(c.credentialPath())
	if previousErr != nil && !os.IsNotExist(previousErr) {
		return previousErr
	}
	if err := writeJSON(c.credentialPath(), AccountConfig{AccountID: "local", Values: private}); err != nil {
		return err
	}
	if err := config.UpdateExtension(c.home, c.id, map[string]any{"settings": public}); err != nil {
		if os.IsNotExist(previousErr) {
			return errors.Join(err, os.Remove(c.credentialPath()))
		}
		var restored AccountConfig
		if decodeErr := json.Unmarshal(previous, &restored); decodeErr != nil {
			return errors.Join(err, decodeErr)
		}
		return errors.Join(err, writeJSON(c.credentialPath(), restored))
	}
	return nil
}
