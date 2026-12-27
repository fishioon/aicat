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
	if c.Account.ID == "" {
		return s
	}
	account, err := c.credentials()
	values := cfg.ChannelValues(s.AccountID)
	s.Configured = pkg.Installed && (c.Account.AccountID != "" || !pkg.Manifest.RequiresLogin()) && err == nil && c.validatePluginSettings(pkg.Manifest, mergedSettings(values, account)) == nil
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

func (c *Channel) settings(selected string) (map[string]any, error) {
	values, err := config.ReadChannel(c.home, c.Account, selected)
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

func (c *Channel) PrepareManaged(ctx context.Context, m channelplugin.Manifest, patch map[string]any, previous *Channel) (map[string]any, *Progress, error) {
	settings := map[string]any{}
	if previous != nil && previous.managed {
		var err error
		settings, err = previous.settings(previous.AccountID())
		if err != nil {
			return nil, nil, err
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
		return nil, nil, err
	}
	if !m.RequiresLogin() {
		return settings, nil, nil
	}
	proc, req, err := c.startManaged(ctx, maps.Clone(settings))
	if err != nil {
		return nil, nil, err
	}
	defer proc.Close()
	client, err := newHTTPSourceClient(proc.Endpoint, proc.Token)
	if err != nil {
		return nil, nil, err
	}
	info, err := client.Connect(ctx, req)
	var failure *httpAPIError
	if errors.As(err, &failure) && failure.Status == 503 {
		return nil, httpLoginProgress(failure.Message, client.resolveURL(failure.URL)), nil
	}
	if err != nil {
		return nil, nil, err
	}
	if info.ChannelID != c.id {
		return nil, nil, errors.New("插件与配置的消息平台不一致")
	}
	c.Account.AccountID = info.AccountID
	return settings, nil, nil
}

func (c *Channel) SaveManaged(m channelplugin.Manifest, settings map[string]any, previous *Channel) error {
	selected := ""
	if previous != nil && c.Account.AccountID == "" {
		selected = previous.AccountID()
		c.state.AccountID = selected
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
	var prior *config.Channel
	if previous != nil {
		prior = &previous.Account
	}
	save := func() error { return config.SaveChannel(c.home, c.Account, settings, selected, prior) }
	if len(secrets) == 0 && c.Account.AccountID == "" {
		return save()
	}
	if err := saveCredentials(c.Account.CredentialPath(c.home), AccountConfig{Values: secrets}, save); err != nil {
		return err
	}
	if prior != nil && prior.ExtensionID() != c.Account.ExtensionID() {
		_ = os.Remove(prior.CredentialPath(c.home))
	}
	return nil
}

func (c *Channel) checkIdentity(info httpConnectResponse) error {
	if info.ChannelID != c.id || !config.ValidAccountID(info.AccountID) || c.Account.AccountID != "" && info.AccountID != c.Account.AccountID {
		return errors.New("无效的平台账号")
	}
	db, err := openRoomDB(c.home)
	if err != nil {
		return err
	}
	source := c.Account
	if c.managed && c.manifest != nil && !c.manifest.NeedsUsername() {
		source.Username = ""
	}
	if err = db.updateAccount(source, info.AccountID); err != nil {
		return err
	}
	c.mu.Lock()
	c.state.AccountID = info.AccountID
	c.state.Username = source.Username
	c.mu.Unlock()
	return nil
}

func (c *Channel) RegisterHTTP(conn HTTPHandshake, password string) error {
	err := saveCredentials(c.Account.CredentialPath(c.home), AccountConfig{Secret: password}, func() error {
		return config.SaveChannel(c.home, c.Account, nil, "", nil)
	})
	if err != nil {
		return err
	}
	if db, err := openRoomDB(c.home); err == nil {
		if _, active := db.active.Load([2]string{c.id, conn.AccountID}); !active {
			_ = db.updateAccount(c.Account, conn.AccountID)
		}
	}
	c.updateHTTPDisplay(conn.Name, conn.Icon)
	return nil
}

func (c *Channel) RemoveConfig() error {
	if err := config.RemoveChannel(c.home, c.Account.ExtensionID()); err != nil {
		return err
	}
	err := os.Remove(c.Account.CredentialPath(c.home))
	if os.IsNotExist(err) {
		return nil
	}
	return err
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
