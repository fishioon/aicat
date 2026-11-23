package messages

import (
	"errors"

	"github.com/fishioon/aicat/internal/config"
)

func (c *Channel) ReadConfig() (map[string]any, error) {
	return config.ReadExtension(c.home, c.id)
}

func (c *Channel) UpdateConfig(map[string]any) error {
	return errors.New("渠道设置请通过渠道配置入口保存")
}
