package messages

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strings"

	"github.com/fishioon/aicat/internal/channelplugin"
	"github.com/fishioon/aicat/internal/config"
	"github.com/fishioon/aicat/internal/fileio"
)

func (c *Channel) credentials() (AccountConfig, error) {
	var account AccountConfig
	err := readRegularJSON(c.Account.CredentialPath(c.home), &account, "无效渠道凭据")
	if os.IsNotExist(err) {
		return account, nil
	}
	return account, err
}

func (c *Channel) Snapshot(pkg channelplugin.Status, cfg config.Extension) State {
	c.mu.Lock()
	s := c.state
	c.mu.Unlock()
	if !c.managed {
		s.Configured = true
		s.Validated = true
		if s.ServiceName == "" {
			if client, err := newHTTPSourceClient(s.Endpoint, ""); err == nil {
				s.ServiceName = client.baseURL.Host + client.baseURL.EscapedPath()
			}
		}
		return s
	}
	if c.Account.Username == "" {
		return s
	}
	account, err := c.credentials()
	s.Configured = pkg.Installed && err == nil && c.validatePluginSettings(pkg.Manifest, mergedSettings(cfg.Values, account)) == nil
	s.Validated = s.Configured
	for _, f := range pkg.Manifest.Fields {
		if v, _ := account.Values[f.Key].(string); f.Type == "secret" && v != "" {
			s.SavedSecrets = append(s.SavedSecrets, f.Key)
		}
	}
	return s
}

func (c *Channel) Installed() bool {
	_, err := channelplugin.New(c.home).Resolve(c.id)
	return err == nil
}

func (c *Channel) CanSend() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.httpSession.has("send")
}

func mergedSettings(values map[string]any, account AccountConfig) map[string]any {
	settings, _ := values["settings"].(map[string]any)
	merged := map[string]any{}
	maps.Copy(merged, settings)
	maps.Copy(merged, account.Values)
	return merged
}

func (c *Channel) settings() (map[string]any, error) {
	values, err := config.ReadExtension(c.home, c.Account.Key())
	if err != nil {
		return nil, err
	}
	account, err := c.credentials()
	if err != nil {
		return nil, err
	}
	return mergedSettings(values, account), nil
}

func (c *Channel) validatePluginSettings(m channelplugin.Manifest, settings map[string]any) error {
	if m.Username != "" && c.Account.Username != m.Username {
		return errors.New("渠道 username 与已保存的账号不一致")
	}
	known := make(map[string]bool, len(m.Fields))
	for _, field := range m.Fields {
		if field.Key == "username" {
			continue
		}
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

func (c *Channel) SaveManaged(ctx context.Context, m channelplugin.Manifest, patch map[string]any, switching bool) error {
	settings := map[string]any{}
	if !switching {
		var err error
		settings, err = c.settings()
		if err != nil {
			return err
		}
	}
	for _, f := range m.Fields {
		if f.Type == "secret" && patch[f.Key] == "" {
			delete(patch, f.Key)
		}
	}
	maps.Copy(settings, patch)
	delete(settings, "username")
	if err := c.validatePluginSettings(m, settings); err != nil {
		return err
	}
	db, err := openRoomDB(c.home)
	if err != nil {
		return err
	}
	bound, err := db.accountID(c.Account)
	if err != nil {
		return err
	}
	if bound != "" {
		proc, req, err := c.startManaged(ctx, maps.Clone(settings))
		if err != nil {
			return err
		}
		defer proc.Close()
		client, err := newHTTPSourceClient(proc.Endpoint, proc.Token)
		if err != nil {
			return err
		}
		info, err := client.Connect(ctx, req)
		if err != nil {
			return err
		}
		if err = c.checkIdentity(info); err != nil {
			return err
		}
	}
	secrets := map[string]any{}
	for _, field := range m.Fields {
		if field.Type == "secret" {
			if v, ok := settings[field.Key]; ok {
				secrets[field.Key] = v
				delete(settings, field.Key)
			}
		}
	}
	return saveCredentials(c.Account.CredentialPath(c.home), AccountConfig{Values: secrets}, func() error { return config.SaveChannel(c.home, c.Account, settings) })
}

func (c *Channel) checkIdentity(info httpConnectResponse) error {
	if info.ChannelID != c.id || info.Username != c.Account.Username {
		return errors.New("渠道返回的 channel_id 或 username 与绑定不一致")
	}
	db, err := openRoomDB(c.home)
	if err != nil {
		return err
	}
	if err = db.checkAccount(c.id, info.Username, info.Me.ID); err != nil {
		return err
	}
	c.mu.Lock()
	c.state.AccountID = info.Me.ID
	c.mu.Unlock()
	return nil
}

func (c *Channel) RegisterHTTP(conn HTTPHandshake, password string) error {
	if err := c.checkIdentity(conn.httpConnectResponse); err != nil {
		return err
	}
	if err := saveCredentials(c.Account.CredentialPath(c.home), AccountConfig{Secret: password}, func() error { return config.SaveChannel(c.home, c.Account, nil) }); err != nil {
		return err
	}
	c.updateHTTPDisplay(conn.Name, conn.Icon)
	return nil
}

func (c *Channel) RemoveConfig() error {
	if err := config.RemoveChannel(c.home, c.Account.Key()); err != nil {
		return err
	}
	err := os.Remove(c.Account.CredentialPath(c.home))
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	_ = os.Remove(c.httpIconPath())
	return nil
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
