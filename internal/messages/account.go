package messages

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/fishioon/aicat/internal/channelhost"
	"github.com/fishioon/aicat/internal/channelplugin"
	"github.com/fishioon/aicat/internal/config"
)

func (c *Channel) credentialPath() string { return filepath.Join(c.home, "credentials", c.id+".json") }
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

// Account changes end the previous diagnostic history, even across reconnects.
// The caller holds c.mu.
func (c *Channel) bindIdentity(source, self string) {
	if c.recordSource == source && c.recordSelf == self {
		return
	}
	c.recordSource, c.recordSelf = source, self
	c.records = nil
	c.recordsRevision.Add(1)
	c.state.AccountRevision++
}

func (c *Channel) accountSource(identity string) string {
	return "aicat-channel://" + c.id + "/" + digest([]byte(identity))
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
		s.Validated = pkg.Installed && err == nil && validateNativeSettings(pkg.Manifest, mergedSettings(cfg.Values, account), false) == nil
		s.Configured = s.Validated
		settings, _ := cfg.Values["settings"].(map[string]any)
		self, _ := settings[pkg.Manifest.SelfField].(string)
		if self != "" {
			s.AccountID = self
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
	account.AccountID = strings.TrimSpace(account.AccountID)
	account.Secret = strings.TrimSpace(account.Secret)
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
