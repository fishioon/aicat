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
	s.CanOpenWeb = c.connectedLocked() && c.httpSession.info.URL != ""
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
	_, err := channelplugin.New(c.home).Resolve(c.Account.PluginID)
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
	values, err := config.ReadExtension(c.home, c.Account.ExtensionID())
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
	if m.ChannelID != c.id || m.ID != c.Account.PluginID {
		return errors.New("插件与配置的消息平台不一致")
	}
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

func (c *Channel) SaveManaged(ctx context.Context, m channelplugin.Manifest, patch map[string]any, previous *Channel) error {
	settings := map[string]any{}
	if previous != nil && previous.managed {
		var err error
		settings, err = previous.settings()
		if err != nil {
			return err
		}
	}
	for _, f := range m.Fields {
		if value, ok := patch[f.Key].(string); f.Input == "url" && ok && value != settings[f.Key] {
			delete(settings, "password")
		}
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
	var info httpConnectResponse
	var hasAccounts bool
	if err = db.sql.QueryRow("SELECT EXISTS(SELECT 1 FROM channel_accounts WHERE channel_id=?)", c.id).Scan(&hasAccounts); err != nil {
		return err
	}
	if hasAccounts {
		proc, req, err := c.startManaged(ctx, maps.Clone(settings))
		if err != nil {
			return err
		}
		defer proc.Close()
		client, err := newHTTPSourceClient(proc.Endpoint, proc.Token)
		if err != nil {
			return err
		}
		info, err = client.Connect(ctx, req)
		if err != nil {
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
	return c.saveAccount(info, AccountConfig{Values: secrets}, settings, previous)
}

func (c *Channel) saveAccount(info httpConnectResponse, credentials AccountConfig, settings map[string]any, previous *Channel) error {
	var prior string
	if previous != nil {
		prior = previous.Account.ExtensionID()
		if bound := previous.BoundID(); bound != "" && bound != info.AccountID {
			return errors.New("消息服务或账号已变化，请单独添加新账号")
		}
	}
	err := saveCredentials(c.Account.CredentialPath(c.home), credentials, func() error {
		save := func() error { return config.SaveChannel(c.home, c.Account, settings, prior) }
		if info.AccountID == "" {
			return save()
		}
		return c.bind(info, previous, save)
	})
	if err == nil && prior != "" && prior != c.Account.ExtensionID() {
		_ = os.Remove(previous.Account.CredentialPath(c.home))
	}
	return err
}

func (c *Channel) checkIdentity(info httpConnectResponse) error { return c.bind(info, nil, nil) }

func (c *Channel) bind(info httpConnectResponse, previous *Channel, save func() error) error {
	if info.ChannelID != c.id || info.Username != c.Account.Username || info.AccountID == "" {
		return errors.New("渠道返回的账号与绑定不一致")
	}
	db, err := openRoomDB(c.home)
	if err != nil {
		return err
	}
	var rename string
	if previous != nil && previous.BoundID() == info.AccountID {
		rename = previous.Account.Username
	}
	if err = db.checkAccount(c.Account, info.AccountID, rename, save); err != nil {
		return err
	}
	c.mu.Lock()
	c.state.AccountID = info.AccountID
	c.mu.Unlock()
	return nil
}

func (c *Channel) RegisterHTTP(conn HTTPHandshake, password string, previous *Channel) error {
	if err := c.saveAccount(conn.httpConnectResponse, AccountConfig{Secret: password}, nil, previous); err != nil {
		return err
	}
	c.updateHTTPDisplay(conn.Name, conn.Icon)
	return nil
}

func (c *Channel) RemoveConfig() error {
	db, err := openRoomDB(c.home)
	if err != nil {
		return err
	}
	if err := config.RemoveChannel(c.home, c.Account.ExtensionID()); err != nil {
		return err
	}
	if _, err = db.sql.Exec("UPDATE channel_accounts SET username=NULL,plugin_id='' WHERE channel_id=? AND account_id=? AND plugin_id=? AND username=?", c.id, c.BoundID(), c.Account.PluginID, c.Account.Username); err != nil {
		return err
	}
	err = os.Remove(c.Account.CredentialPath(c.home))
	if err != nil && !os.IsNotExist(err) {
		return err
	}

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
