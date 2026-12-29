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

func (c *Channel) Snapshot(pkg channelplugin.Status, cfg config.Config) State {
	ext := cfg.Extensions[c.Account.ExtensionID()]
	c.mu.Lock()
	s := c.state
	s.CanOpenWeb = c.connectedLocked() && c.httpSession.info.URL != ""
	c.mu.Unlock()
	if c.AccountID() != "" {
		s.TriggerDefaults = make(map[string]AccountRoomSettings, 2)
		for _, kind := range []string{"direct", "group"} {
			base := cfg.RoomDefaults.ForConversation(kind, pkg.Manifest.Room)
			overrides := ext.TriggerDefaults[kind]
			settings := overrides.Apply(base, cfg.Extensions)
			s.TriggerDefaults[kind] = AccountRoomSettings{
				RoomSettings: settings, AgentOverride: overrides.Agent != nil,
				ModelOverride: overrides.ModelAgent == settings.Agent && overrides.Model != nil,
			}
		}
	}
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
	values := ext.Values
	s.Configured = pkg.Installed && err == nil && c.validatePluginSettings(pkg.Manifest, mergedSettings(values, account)) == nil
	s.Validated = s.Configured
	for _, f := range pkg.Manifest.Fields {
		if v, _ := account.Values[f.Key].(string); f.Type == "secret" && v != "" {
			s.SavedSecrets = append(s.SavedSecrets, f.Key)
		}
	}
	return s
}

func (c *Channel) UpdateRoomDefaults(ctx context.Context, kind string, patch RoomPatch) error {
	if patch.Name != nil || (kind != "direct" && kind != "group") {
		return errors.New("无效的会话默认设置")
	}
	cfg, err := config.Load(c.home)
	if err != nil {
		return err
	}
	var template *config.RoomTemplate
	if c.managed {
		m, err := channelplugin.New(c.home).Manifest(c.Account.PluginID)
		if err != nil {
			return err
		}
		template = m.Room
	}
	base := cfg.RoomDefaults.ForConversation(kind, template)
	id := c.Account.ExtensionID()
	old := cfg.Extensions[id].TriggerDefaults[kind]
	room := roomSnapshot{cfg: cfg, defaults: base, settings: old.Apply(base, cfg.Extensions)}
	if patch.Model != nil && *patch.Model != "" {
		if err := c.runner.ValidateModel(ctx, patch.targetAgent(room), c.home, *patch.Model); err != nil {
			return err
		}
	}
	next, err := patch.merge(c.home, old, room)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return config.SetAccountRules(c.home, id, kind, next)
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
	if !known["direct_remark_pattern"] && known["group_remark_pattern"] {
		delete(settings, "direct_remark_pattern")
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
		settings, err = previous.settings()
		if err != nil {
			return nil, nil, err
		}
	}
	verify := previous == nil
	for _, f := range m.Fields {
		if value, ok := patch[f.Key].(string); f.Input == "url" && ok && value != settings[f.Key] {
			delete(settings, "password")
		}
		if f.Type == "secret" && patch[f.Key] == "" {
			delete(patch, f.Key)
		}
		if _, ok := patch[f.Key]; ok && (f.Type == "secret" || f.Input == "url" || f.Required) {
			verify = true
		}
	}
	maps.Copy(settings, patch)
	if err := c.validatePluginSettings(m, settings); err != nil {
		return nil, nil, err
	}
	if !verify {
		return settings, nil, nil
	}
	proc, req, err := c.startManaged(ctx, maps.Clone(settings))
	if err != nil {
		return nil, nil, err
	}
	defer proc.Close()
	req.Probe = m.SharedProcess
	client, err := newHTTPSourceClient(proc.Endpoint, proc.Token)
	if err != nil {
		return nil, nil, err
	}
	info, err := proc.connect(ctx, client, req)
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
	c.Account.Username = info.Username
	c.Account.AccountName, c.Account.OrganizationID = info.AccountName, info.OrganizationID
	return settings, nil, nil
}

func (c *Channel) SaveManaged(m channelplugin.Manifest, settings map[string]any) error {
	secrets := map[string]any{}
	for _, field := range m.Fields {
		if field.Type == "secret" {
			if v, ok := settings[field.Key]; ok {
				secrets[field.Key] = v
				delete(settings, field.Key)
			}
		}
	}
	save := func() error { return config.SaveChannel(c.home, c.Account, settings) }
	if len(secrets) == 0 {
		return save()
	}
	return saveCredentials(c.Account.CredentialPath(c.home), AccountConfig{Values: secrets}, save)
}

func (c *Channel) checkIdentity(info httpConnectResponse) error {
	if info.ChannelID != c.id || !config.ValidAccountID(info.AccountID) || info.AccountID != c.Account.AccountID {
		return errors.New("消息服务或账号已变化，请单独添加新账号")
	}
	db, err := openRoomDB(c.home)
	if err != nil {
		return err
	}
	if err = db.updateAccount(c.Account); err != nil {
		return err
	}
	c.mu.Lock()
	c.state.Username = info.Username
	c.state.AccountName, c.state.OrganizationID = info.AccountName, info.OrganizationID
	c.mu.Unlock()
	return nil
}

func (c *Channel) RegisterHTTP(conn HTTPHandshake, password string) error {
	err := saveCredentials(c.Account.CredentialPath(c.home), AccountConfig{Secret: password}, func() error {
		return config.SaveChannel(c.home, c.Account, nil)
	})
	if err != nil {
		return err
	}
	if db, err := openRoomDB(c.home); err == nil {
		_ = db.updateAccount(c.Account)
	}
	c.updateHTTPDisplay(conn.Name, conn.Icon)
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
