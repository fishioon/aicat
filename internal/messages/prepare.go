package messages

import (
	"github.com/fishioon/aicat/internal/channelplugin"
	"github.com/fishioon/aicat/internal/config"
)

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
	if c.native {
		manifest, err := channelplugin.New(c.home).Manifest(c.id)
		return err == nil && manifest.Capabilities.Send
	}
	return true
}
